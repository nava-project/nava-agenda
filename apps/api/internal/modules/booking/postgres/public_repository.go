package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"nava-agenda/internal/modules/booking"
	"nava-agenda/internal/platform/database"
	"nava-agenda/internal/platform/idempotency"
)

// createPublicAppointmentOperation identifica, para el protocolo de
// idempotencia (RN-IDE-01, DEC-043), la operación de HU-097: una clave ya
// usada para cualquier otra operación (incluida create_manual_appointment)
// no puede reutilizarse aquí (idempotency_begin responde
// OutcomeConflictOperation).
const createPublicAppointmentOperation idempotency.Operation = "create_public_appointment"

// createPublicAppointmentIdempotencyTTL es la vigencia de una reclamación
// OutcomeProceed sin completar todavía, mismo valor que
// createManualAppointmentIdempotencyTTL: HU-097 no documenta una razón de
// negocio para diferir de ese precedente.
const createPublicAppointmentIdempotencyTTL = 10 * time.Minute

// createNexosAppointmentOperation es la operación de idempotencia de las citas
// que crea Nava Nexos: una clave de Nexos nunca se confunde con una reserva
// pública ni con una manual (OutcomeConflictOperation).
const createNexosAppointmentOperation idempotency.Operation = "create_nexos_appointment"

// createNexosAppointmentIdempotencyTTL es cuánto se recuerda una clave de Nexos:
// 24 h, el máximo que idempotency_begin admite (p_ttl_seconds ≤ 86400). Un
// reintento de Nexos tras un timeout, aunque llegue horas después, repite la
// cita original en vez de crear otra.
const createNexosAppointmentIdempotencyTTL = 24 * time.Hour

// CreatePublic implementa booking.Repository.CreatePublic (HU-097): Begin,
// resuelve/crea `customer` según la decisión ya tomada por el llamador
// (DEC-085, sin repetir el Find dentro de la transacción -ver el
// comentario de la interfaz en booking/ports.go-), inserta la cita
// `confirmed` de origen `public`, el evento appointment_created con actor
// `customer` y el token de acceso (DEC-089), y Complete, todo dentro de UNA
// sola InTenantTx (mismo patrón que CreateManual).
func (r *Repository) CreatePublic(
	ctx context.Context,
	businessID string,
	input booking.CreatePublicInput,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
) (booking.CreatePublicResult, error) {
	shop, err := database.ValidBusinessID(businessID)
	if err != nil {
		return booking.CreatePublicResult{}, fmt.Errorf("booking/postgres: %w", err)
	}

	var result booking.CreatePublicResult

	origin, operation, ttl := booking.OriginPublic, createPublicAppointmentOperation, createPublicAppointmentIdempotencyTTL
	if input.Nexos != nil {
		origin, operation, ttl = booking.OriginNexos, createNexosAppointmentOperation, createNexosAppointmentIdempotencyTTL
	}

	err = r.db.InTenantTx(ctx, shop, func(ctx context.Context, q database.Queries) error {
		decision, err := r.coord.Begin(ctx, q, shop, key, operation, fingerprint, ttl)
		if err != nil {
			return fmt.Errorf("idempotency begin: %w", err)
		}
		result.Decision = decision

		if decision.Outcome != idempotency.OutcomeProceed {
			if decision.Outcome == idempotency.OutcomeReplay {
				result.Response = decision.Response
			}
			return nil
		}

		customer, err := resolvePublicCustomer(ctx, q, businessID, input.Customer, input.CustomerUpdatePhone, input.CustomerUpdateEmail)
		if err != nil {
			return err
		}

		internalInput := booking.CreateInternalInput{
			ProfessionalID: input.ProfessionalID,
			ServiceID:      input.ServiceID,
			AttendeeName:   input.AttendeeName,
			StartsAt:       input.StartsAt,
			EndsAt:         input.EndsAt,
			Origin:         origin,
			Service:        input.Service,
			CustomerNote:   input.CustomerNote,
			HomeService:    input.HomeService,
		}

		appointment, err := insertAppointment(ctx, q, businessID, customer.ID, internalInput)
		if err != nil {
			return err
		}
		if err := r.appointmentChanged(ctx, q, businessID, appointment.ID); err != nil {
			return err
		}
		if err := r.reminderRequired(ctx, q, businessID, appointment.ID); err != nil {
			return err
		}
		if err := r.professionalEventRequired(ctx, q, businessID, appointment.ID, ProfessionalNoticeNew); err != nil {
			return err
		}

		customerID := customer.ID
		actor := booking.Actor{Type: booking.ActorTypeCustomer, CustomerID: &customerID}
		if err := insertAppointmentCreatedHistory(ctx, q, businessID, appointment.ID, actor); err != nil {
			return err
		}

		if err := insertAppointmentAccessToken(ctx, q, businessID, appointment.ID, input.TokenHash, input.TokenIssuedAt, input.TokenExpiresAt); err != nil {
			return err
		}

		var wire any = newPublicAppointmentResponseWire(appointment, input)
		if input.Nexos != nil {
			wire = newNexosAppointmentResponseWire(appointment, input)
		}
		body, err := json.Marshal(wire)
		if err != nil {
			return fmt.Errorf("marshal confirmed appointment: %w", err)
		}
		stored := idempotency.StoredResponse{
			Status:      201,
			ContentType: "application/json",
			Body:        string(body),
		}

		ok, err := r.coord.Complete(ctx, q, shop, key, stored)
		if err != nil {
			return fmt.Errorf("idempotency complete: %w", err)
		}
		if !ok {
			return fmt.Errorf("idempotency complete: la reclamación ya no estaba in_progress")
		}

		result.Response = stored
		return nil
	})
	if err != nil {
		return booking.CreatePublicResult{}, err
	}
	return result, nil
}

// errReplayProbeRollback revierte la transacción de ReplayPublic cuando la
// clave estaba libre: Begin la reclamó dentro de esa transacción y el
// ROLLBACK la libera, de modo que consultar no deja ninguna reclamación.
var errReplayProbeRollback = errors.New("booking/postgres: sondeo de repetición sin efectos")

// ReplayPublic implementa booking.Repository.ReplayPublic.
func (r *Repository) ReplayPublic(
	ctx context.Context,
	businessID string,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
) (booking.CreatePublicResult, error) {
	return r.replay(ctx, businessID, key, fingerprint, createPublicAppointmentOperation, createPublicAppointmentIdempotencyTTL)
}

// ReplayNexos es ReplayPublic para las citas de Nava Nexos: misma consulta sin
// efectos, con su propia operación y su vigencia de 24 h.
func (r *Repository) ReplayNexos(
	ctx context.Context,
	businessID string,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
) (booking.CreatePublicResult, error) {
	return r.replay(ctx, businessID, key, fingerprint, createNexosAppointmentOperation, createNexosAppointmentIdempotencyTTL)
}

func (r *Repository) replay(
	ctx context.Context,
	businessID string,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
	operation idempotency.Operation,
	ttl time.Duration,
) (booking.CreatePublicResult, error) {
	shop, err := database.ValidBusinessID(businessID)
	if err != nil {
		return booking.CreatePublicResult{}, fmt.Errorf("booking/postgres: %w", err)
	}

	var result booking.CreatePublicResult
	err = r.db.InTenantTx(ctx, shop, func(ctx context.Context, q database.Queries) error {
		decision, err := r.coord.Begin(ctx, q, shop, key, operation, fingerprint, ttl)
		if err != nil {
			return fmt.Errorf("idempotency begin: %w", err)
		}
		result.Decision = decision
		if decision.Outcome == idempotency.OutcomeReplay {
			result.Response = decision.Response
		}
		if decision.Outcome == idempotency.OutcomeProceed {
			return errReplayProbeRollback
		}
		return nil
	})
	if err != nil && !errors.Is(err, errReplayProbeRollback) {
		return booking.CreatePublicResult{}, err
	}
	return result, nil
}

// publicAppointmentResponseWire es la forma exacta que CreatePublic
// serializa como cuerpo almacenado de idempotencia (idempotency_record.
// response_body): debe coincidir campo a campo con
// publicbookinghttpapi.ConfirmedPublicAppointmentResponse para que una
// repetición exacta reproduzca bytes idénticos a los de la respuesta
// original (mismo criterio que manualAppointmentResponseWire). accessToken
// viaja EN CLARO: es la única vez que existe fuera de esta transacción
// (DEC-089); idempotency_record hereda la misma vigencia corta
// (createPublicAppointmentIdempotencyTTL) que cualquier otra reclamación en
// curso, y una vez `completed` su retención sigue el mismo criterio que el
// resto de operaciones críticas del proyecto.
type publicAppointmentResponseWire struct {
	AttendeeName    string  `json:"attendeeName"`
	BusinessName    string  `json:"businessName"`
	ServiceName     string  `json:"serviceName"`
	DurationMinutes int     `json:"durationMinutes"`
	PriceAmount     string  `json:"priceAmount"`
	Currency        string  `json:"currency"`
	StartsAt        string  `json:"startsAt"`
	EndsAt          string  `json:"endsAt"`
	Timezone        string  `json:"timezone"`
	AccessToken     string  `json:"accessToken"`
	CustomerNote    *string `json:"customerNote"`
}

// nexosAppointmentResponseWire es el cuerpo almacenado de una cita de Nexos:
// debe coincidir con nexoshttpapi.CreatedAppointmentResponse salvo `notified`,
// que no se guarda porque el correo sale después de confirmar (ver el handler).
type nexosAppointmentResponseWire struct {
	AppointmentRef   string `json:"appointmentRef"`
	StartsAt         string `json:"startsAt"`
	ServiceName      string `json:"serviceName"`
	ProfessionalName string `json:"professionalName"`
	ManageURL        string `json:"manageUrl,omitempty"`
}

func newNexosAppointmentResponseWire(a booking.Appointment, input booking.CreatePublicInput) nexosAppointmentResponseWire {
	manage := ""
	if input.Nexos.ManageURL != "" {
		manage = input.Nexos.ManageURL
	}
	return nexosAppointmentResponseWire{
		AppointmentRef:   a.ID,
		StartsAt:         a.StartsAt.Format(time.RFC3339),
		ServiceName:      a.ServiceNameSnapshot,
		ProfessionalName: input.Nexos.ProfessionalName,
		ManageURL:        manage,
	}
}

func newPublicAppointmentResponseWire(a booking.Appointment, input booking.CreatePublicInput) publicAppointmentResponseWire {
	return publicAppointmentResponseWire{
		AttendeeName:    a.AttendeeName,
		BusinessName:    input.BusinessName,
		ServiceName:     a.ServiceNameSnapshot,
		DurationMinutes: a.DurationMinutesSnapshot,
		PriceAmount:     formatPriceAmount(a.PriceAmountCentsSnapshot),
		Currency:        a.CurrencySnapshot,
		StartsAt:        a.StartsAt.Format(time.RFC3339),
		EndsAt:          a.EndsAt.Format(time.RFC3339),
		Timezone:        input.Timezone,
		AccessToken:     input.TokenPlain,
		CustomerNote:    a.CustomerNote,
	}
}

// resolvePublicCustomer aplica la decisión de reconciliación de DEC-085 ya
// tomada por publicbooking.ReconcilePublicCustomer: reutiliza
// input.ExistingID (sobrescribiendo updatePhone/updateEmail cuando no son
// nil, el campo que NO participó en la coincidencia) o crea un cliente
// nuevo con input.New.
func resolvePublicCustomer(
	ctx context.Context,
	q database.Queries,
	businessID string,
	in booking.CustomerInput,
	updatePhone, updateEmail *string,
) (booking.Customer, error) {
	if in.ExistingID != nil {
		if updatePhone != nil || updateEmail != nil {
			return updateExistingCustomerContact(ctx, q, businessID, *in.ExistingID, updatePhone, updateEmail)
		}
		return loadExistingCustomer(ctx, q, businessID, *in.ExistingID)
	}
	return insertNewCustomer(ctx, q, businessID, *in.New)
}

// updateExistingCustomerContact aplica DEC-085 ("sobrescribir con el valor
// nuevo el campo que no participó en la coincidencia"): COALESCE dentro del
// UPDATE deja intacto el campo cuyo puntero llega nil.
func updateExistingCustomerContact(
	ctx context.Context,
	q database.Queries,
	businessID, customerID string,
	updatePhone, updateEmail *string,
) (booking.Customer, error) {
	var c booking.Customer
	err := q.QueryRow(ctx, `
		UPDATE customer
		   SET phone = COALESCE($3, phone),
		       email = COALESCE($4, email)
		 WHERE business_id = $1 AND id = $2
		RETURNING id, business_id, full_name, phone, email, created_at, updated_at`,
		businessID, customerID, updatePhone, updateEmail,
	).Scan(&c.ID, &c.BusinessID, &c.FullName, &c.Phone, &c.Email, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return booking.Customer{}, errCustomerNotFound()
		}
		if isConstraintViolation(err, "23505", customerShopPhoneUniqueIndex) {
			return booking.Customer{}, errCustomerPhoneTaken()
		}
		if isConstraintViolation(err, "23505", customerShopEmailUniqueIndex) {
			return booking.Customer{}, errCustomerEmailTaken()
		}
		return booking.Customer{}, err
	}
	return c, nil
}

// insertAppointmentAccessToken persiste el token de acceso emitido dentro
// de la misma transacción de confirmación (DEC-089): solo el hash llega a
// PostgreSQL, nunca el valor en claro.
func insertAppointmentAccessToken(
	ctx context.Context,
	q database.Queries,
	businessID, appointmentID, tokenHash string,
	issuedAt, expiresAt time.Time,
) error {
	_, err := q.Exec(ctx, `
		INSERT INTO appointment_access_token (business_id, appointment_id, token_hash, issued_at, expires_at)
		VALUES ($1, $2, $3, $4, $5)`,
		businessID, appointmentID, tokenHash, issuedAt, expiresAt,
	)
	return err
}
