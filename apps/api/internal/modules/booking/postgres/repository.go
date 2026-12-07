// Package postgres traduce el núcleo booking hacia PostgreSQL, según
// nava-docs/agenda/03-desarrollo/estandar-backend-go.md. Repository es la única pieza
// que conoce pgx, database.DB y los nombres reales de tablas/constraints de
// database/migrations/20260827110000_create_appointment_core.sql.
package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"nava-agenda/internal/modules/booking"
	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/database"
	"nava-agenda/internal/platform/idempotency"
)

// Nombres de las restricciones de 20260827110000_create_appointment_core.sql
// que un exclusion_violation/foreign_key_violation/unique_violation puede
// reportar. Solo estos se traducen a un error tipado del dominio; cualquier
// otra violación se propaga sin traducir (defecto de forma que el dominio
// ya debió rechazar antes de llegar aquí).
const (
	appointmentProfessionalIntervalExclConstraint = "appointment_professional_interval_excl"
	appointmentCustomerFKConstraint               = "appointment_business_id_customer_id_fk"
	appointmentProfessionalFKConstraint           = "appointment_business_id_professional_id_fk"
	appointmentServiceFKConstraint                = "appointment_business_id_service_id_fk"
	customerShopPhoneUniqueIndex                  = "idx_customer_shop_phone"
	customerShopEmailUniqueIndex                  = "idx_customer_shop_email"
)

// createManualAppointmentOperation identifica, para el protocolo de
// idempotencia (RN-IDE-01, DEC-043), la operación de HU-061: una clave ya
// usada para crear un tramo, una excepción o cualquier otra operación no
// puede reutilizarse aquí (idempotency_begin responde
// OutcomeConflictOperation).
const createManualAppointmentOperation idempotency.Operation = "create_manual_appointment"

// createManualAppointmentIdempotencyTTL es la vigencia de una reclamación
// OutcomeProceed sin completar todavía, mismo valor que
// createWorkingHourIdempotencyTTL (schedule/postgres) y sin ninguna razón
// de negocio para diferir de ese precedente.
const createManualAppointmentIdempotencyTTL = 10 * time.Minute

// Repository implementa booking.Repository contra PostgreSQL real.
type Repository struct {
	db    *database.DB
	coord idempotency.Coordinator
	hook  SyncHook
	// notices encola el aviso al cliente en la transacción del cambio (HU-130).
	notices NoticeHook
}

// New construye el repositorio a partir del pool tenant-aware compartido y
// el coordinador de idempotencia real (mismo patrón que
// schedulepostgres.New/catalogpostgres.New).
func New(db *database.DB, coord idempotency.Coordinator) *Repository {
	return &Repository{db: db, coord: coord}
}

func isConstraintViolation(err error, code, constraint string) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == code && pgErr.ConstraintName == constraint
}

// isDeadlockDetected reconoce el SQLSTATE 40P01 (deadlock_detected) que
// PostgreSQL real puede reportar para la transacción perdedora de dos
// INSERT concurrentes que se disputan el mismo índice GiST de
// appointment_professional_interval_excl (ver el comentario en insertAppointment).
func isDeadlockDetected(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == "40P01"
}

// CreateInternal implementa booking.Repository.CreateInternal: crea o
// vincula el cliente que input.Customer ya decidió, inserta la cita
// `confirmed` y el evento appointment_created, todo dentro de UNA sola
// InTenantTx (§2.3 del prompt de HU-060). Un fallo en cualquier paso
// revierte los tres.
func (r *Repository) CreateInternal(
	ctx context.Context,
	businessID string,
	input booking.CreateInternalInput,
) (booking.CreateInternalResult, error) {
	shop, err := database.ValidBusinessID(businessID)
	if err != nil {
		return booking.CreateInternalResult{}, fmt.Errorf("booking/postgres: %w", err)
	}

	var result booking.CreateInternalResult

	err = r.db.InTenantTx(ctx, shop, func(ctx context.Context, q database.Queries) error {
		customer, err := resolveCustomer(ctx, q, businessID, input.Customer)
		if err != nil {
			return err
		}

		appointment, err := insertAppointment(ctx, q, businessID, customer.ID, input)
		if err != nil {
			return err
		}
		if err := r.appointmentChanged(ctx, q, businessID, appointment.ID); err != nil {
			return err
		}
		if err := r.reminderRequired(ctx, q, businessID, appointment.ID); err != nil {
			return err
		}

		if err := insertAppointmentCreatedHistory(ctx, q, businessID, appointment.ID, input.Actor); err != nil {
			return err
		}

		result = booking.CreateInternalResult{Appointment: appointment, Customer: customer}
		return nil
	})
	if err != nil {
		return booking.CreateInternalResult{}, err
	}
	return result, nil
}

// FindCustomerForReconciliation implementa
// booking.Repository.FindCustomerForReconciliation (DEC-071): por teléfono
// si phone no es nil (DEC-045), si no por correo si email no es nil
// (DEC-046). found=false cuando no hay coincidencia o cuando ambos llegan
// nil.
func (r *Repository) FindCustomerForReconciliation(
	ctx context.Context,
	businessID string,
	phone, email *string,
) (booking.Customer, bool, error) {
	shop, err := database.ValidBusinessID(businessID)
	if err != nil {
		return booking.Customer{}, false, fmt.Errorf("booking/postgres: %w", err)
	}

	var (
		customer booking.Customer
		found    bool
	)
	err = r.db.InTenantTx(ctx, shop, func(ctx context.Context, q database.Queries) error {
		c, ok, err := findCustomerForReconciliation(ctx, q, businessID, phone, email)
		if err != nil {
			return err
		}
		customer, found = c, ok
		return nil
	})
	if err != nil {
		return booking.Customer{}, false, err
	}
	return customer, found, nil
}

// findCustomerForReconciliation es la implementación compartida que tanto
// FindCustomerForReconciliation (fuera de transacción propia, la usa
// ManualBookingService ANTES de decidir CustomerInput) como CreateManual
// (dentro de su propia transacción, para acotar la carrera) reutilizan.
func findCustomerForReconciliation(
	ctx context.Context,
	q database.Queries,
	businessID string,
	phone, email *string,
) (booking.Customer, bool, error) {
	var (
		row  pgx.Row
		none = booking.Customer{}
	)
	switch {
	case phone != nil:
		row = q.QueryRow(ctx,
			`SELECT id, business_id, full_name, phone, email, created_at, updated_at
			   FROM customer
			  WHERE business_id = $1 AND phone = $2`,
			businessID, *phone)
	case email != nil:
		row = q.QueryRow(ctx,
			`SELECT id, business_id, full_name, phone, email, created_at, updated_at
			   FROM customer
			  WHERE business_id = $1 AND email = $2`,
			businessID, *email)
	default:
		return none, false, nil
	}

	var c booking.Customer
	err := row.Scan(&c.ID, &c.BusinessID, &c.FullName, &c.Phone, &c.Email, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return none, false, nil
		}
		return none, false, err
	}
	return c, true, nil
}

// CreateManual implementa booking.Repository.CreateManual (HU-061): Begin,
// la reconciliación de cliente de DEC-071 (repetida aquí solo cuando
// input.Customer.ExistingID llega nil, para acotar la carrera entre el
// Find previo de ManualBookingService y este INSERT), el INSERT de la cita
// `confirmed`, el INSERT del evento appointment_created y Complete, todo
// dentro de UNA sola InTenantTx (mismo patrón que
// schedulepostgres.Repository.Create).
func (r *Repository) CreateManual(
	ctx context.Context,
	businessID string,
	input booking.CreateInternalInput,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
) (booking.CreateManualResult, error) {
	shop, err := database.ValidBusinessID(businessID)
	if err != nil {
		return booking.CreateManualResult{}, fmt.Errorf("booking/postgres: %w", err)
	}

	var result booking.CreateManualResult

	err = r.db.InTenantTx(ctx, shop, func(ctx context.Context, q database.Queries) error {
		decision, err := r.coord.Begin(ctx, q, shop, key, createManualAppointmentOperation, fingerprint, createManualAppointmentIdempotencyTTL)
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

		customerInput := input.Customer
		if customerInput.ExistingID == nil && customerInput.New != nil {
			if reconciled, found, err := findCustomerForReconciliation(ctx, q, businessID, customerInput.New.Phone, customerInput.New.Email); err != nil {
				return err
			} else if found {
				id := reconciled.ID
				customerInput = booking.CustomerInput{ExistingID: &id}
			}
		}

		customer, err := resolveCustomer(ctx, q, businessID, customerInput)
		if err != nil {
			return err
		}

		effectiveInput := input
		effectiveInput.Customer = customerInput

		appointment, err := insertAppointment(ctx, q, businessID, customer.ID, effectiveInput)
		if err != nil {
			return err
		}
		if err := r.appointmentChanged(ctx, q, businessID, appointment.ID); err != nil {
			return err
		}
		if err := r.reminderRequired(ctx, q, businessID, appointment.ID); err != nil {
			return err
		}

		if err := insertAppointmentCreatedHistory(ctx, q, businessID, appointment.ID, input.Actor); err != nil {
			return err
		}

		body, err := json.Marshal(newManualAppointmentResponseWire(appointment))
		if err != nil {
			return fmt.Errorf("marshal created appointment: %w", err)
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

		result.Appointment = appointment
		result.Customer = customer
		result.Response = stored
		return nil
	})
	if err != nil {
		return booking.CreateManualResult{}, err
	}
	return result, nil
}

// manualAppointmentResponseWire es la forma exacta que CreateManual
// serializa como cuerpo almacenado de idempotencia (idempotency_record.
// response_body): debe coincidir campo a campo con
// httpapi.AppointmentResponse para que una repetición exacta reproduzca
// bytes idénticos a los de la respuesta original (mismo criterio que
// schedulepostgres.workingHourResponseWire).
type manualAppointmentResponseWire struct {
	ID              string  `json:"id"`
	ProfessionalID  string  `json:"professionalId"`
	ServiceID       string  `json:"serviceId"`
	CustomerID      string  `json:"customerId"`
	AttendeeName    string  `json:"attendeeName"`
	StartsAt        string  `json:"startsAt"`
	EndsAt          string  `json:"endsAt"`
	Status          string  `json:"status"`
	Origin          string  `json:"origin"`
	ServiceName     string  `json:"serviceName"`
	DurationMinutes int     `json:"durationMinutes"`
	PriceAmount     string  `json:"priceAmount"`
	Currency        string  `json:"currency"`
	CustomerNote    *string `json:"customerNote"`
	CreatedAt       string  `json:"createdAt"`
	UpdatedAt       string  `json:"updatedAt"`
}

func newManualAppointmentResponseWire(a booking.Appointment) manualAppointmentResponseWire {
	return manualAppointmentResponseWire{
		ID:              a.ID,
		ProfessionalID:  a.ProfessionalID,
		ServiceID:       a.ServiceID,
		CustomerID:      a.CustomerID,
		AttendeeName:    a.AttendeeName,
		StartsAt:        a.StartsAt.Format(time.RFC3339),
		EndsAt:          a.EndsAt.Format(time.RFC3339),
		Status:          string(a.Status),
		Origin:          string(a.Origin),
		ServiceName:     a.ServiceNameSnapshot,
		DurationMinutes: a.DurationMinutesSnapshot,
		PriceAmount:     formatPriceAmount(a.PriceAmountCentsSnapshot),
		Currency:        a.CurrencySnapshot,
		CustomerNote:    a.CustomerNote,
		CreatedAt:       a.CreatedAt.Format(time.RFC3339),
		UpdatedAt:       a.UpdatedAt.Format(time.RFC3339),
	}
}

// resolveCustomer aplica CustomerInput ya validado por booking.CreateInternalInput.validate:
// exactamente uno de ExistingID/New está presente.
func resolveCustomer(
	ctx context.Context,
	q database.Queries,
	businessID string,
	in booking.CustomerInput,
) (booking.Customer, error) {
	if in.ExistingID != nil {
		return loadExistingCustomer(ctx, q, businessID, *in.ExistingID)
	}
	return insertNewCustomer(ctx, q, businessID, *in.New)
}

func loadExistingCustomer(
	ctx context.Context,
	q database.Queries,
	businessID, customerID string,
) (booking.Customer, error) {
	var c booking.Customer
	err := q.QueryRow(ctx,
		`SELECT id, business_id, full_name, phone, email, created_at, updated_at
		   FROM customer
		  WHERE business_id = $1 AND id = $2`,
		businessID, customerID,
	).Scan(&c.ID, &c.BusinessID, &c.FullName, &c.Phone, &c.Email, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Cubre tanto un cliente inexistente como uno de otro negocio
			// (RN-TEN-01): la consulta filtra por businessID además de RLS,
			// sin distinguir la causa en el error.
			return booking.Customer{}, errCustomerNotFound()
		}
		return booking.Customer{}, err
	}
	return c, nil
}

func insertNewCustomer(
	ctx context.Context,
	q database.Queries,
	businessID string,
	in booking.NewCustomerInput,
) (booking.Customer, error) {
	var c booking.Customer
	err := q.QueryRow(ctx,
		`INSERT INTO customer (business_id, full_name, phone, email)
		 VALUES ($1, $2, $3, $4)
		 RETURNING id, business_id, full_name, phone, email, created_at, updated_at`,
		businessID, in.FullName, in.Phone, in.Email,
	).Scan(&c.ID, &c.BusinessID, &c.FullName, &c.Phone, &c.Email, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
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

// appointmentResponseFields es la lista de columnas que toda lectura de
// appointment de este paquete usa: mantiene la RETURNING del INSERT y el
// Scan del struct siempre alineados.
const appointmentResponseFields = `
	id, business_id, professional_id, service_id, customer_id, attendee_name,
	starts_at, ends_at, status, occupies_schedule, origin,
	service_name_snapshot, duration_minutes_snapshot, price_amount_snapshot, price_currency_snapshot,
	customer_note, created_at, updated_at`

func scanAppointment(row pgx.Row) (booking.Appointment, error) {
	var (
		a           booking.Appointment
		priceAmount string
		status      string
		origin      string
	)
	err := row.Scan(
		&a.ID, &a.BusinessID, &a.ProfessionalID, &a.ServiceID, &a.CustomerID, &a.AttendeeName,
		&a.StartsAt, &a.EndsAt, &status, &a.OccupiesSchedule, &origin,
		&a.ServiceNameSnapshot, &a.DurationMinutesSnapshot, &priceAmount, &a.CurrencySnapshot,
		&a.CustomerNote, &a.CreatedAt, &a.UpdatedAt,
	)
	if err != nil {
		return booking.Appointment{}, err
	}
	a.Status = booking.Status(status)
	a.Origin = booking.Origin(origin)
	cents, err := parsePriceAmount(priceAmount)
	if err != nil {
		return booking.Appointment{}, fmt.Errorf("booking/postgres: price_amount_snapshot ilegible: %w", err)
	}
	a.PriceAmountCentsSnapshot = cents
	return a, nil
}

func insertAppointment(
	ctx context.Context,
	q database.Queries,
	businessID, customerID string,
	input booking.CreateInternalInput,
) (booking.Appointment, error) {
	row := q.QueryRow(ctx, `
		INSERT INTO appointment (
			business_id, professional_id, service_id, customer_id, attendee_name,
			starts_at, ends_at, status, origin,
			service_name_snapshot, duration_minutes_snapshot, price_amount_snapshot, price_currency_snapshot,
			customer_note,
			is_home_service, service_address, service_latitude, service_longitude,
			notice_email, notice_phone
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7, 'confirmed', $8,
			$9, $10, $11, $12,
			$13,
			$14, $15, $16, $17,
			$18, $19
		)
		RETURNING`+appointmentResponseFields,
		businessID, input.ProfessionalID, input.ServiceID, customerID, input.AttendeeName,
		input.StartsAt, input.EndsAt, string(input.Origin),
		input.Service.Name, input.Service.DurationMinutes, formatPriceAmount(input.Service.PriceAmountCents), input.Service.Currency,
		input.CustomerNote,
		input.HomeService != nil, homeAddress(input.HomeService), homeLatitude(input.HomeService), homeLongitude(input.HomeService),
		input.NoticeEmail, input.NoticePhone,
	)

	appointment, err := scanAppointment(row)
	if err != nil {
		if isConstraintViolation(err, "23P01", appointmentProfessionalIntervalExclConstraint) {
			return booking.Appointment{}, scheduleConflictError(input.Origin)
		}
		if isDeadlockDetected(err) {
			// PostgreSQL resuelve algunas carreras de inserción concurrente
			// sobre el mismo índice GiST de appointment_professional_interval_excl
			// como "deadlock detected" (40P01) en vez de exclusion_violation
			// (23P01) para la transacción perdedora: la comprobación
			// especulativa del índice puede crear un ciclo de espera entre
			// dos INSERT simultáneos que se cruzan, y el detector de
			// interbloqueos de PostgreSQL aborta uno de los dos. Verificado
			// contra PostgreSQL 14 real con una carrera de dos conexiones
			// (TestCreateInternal_ConcurrentOverlap_ExactlyOneSucceeds): en
			// este método, la ÚNICA fuente posible de un interbloqueo es esa
			// contención de exclusión, así que se traduce igual que un
			// exclusion_violation limpio.
			return booking.Appointment{}, scheduleConflictError(input.Origin)
		}
		if isConstraintViolation(err, "23503", appointmentCustomerFKConstraint) {
			return booking.Appointment{}, errCustomerNotFound()
		}
		if isConstraintViolation(err, "23503", appointmentProfessionalFKConstraint) {
			return booking.Appointment{}, errProfessionalNotFound()
		}
		if isConstraintViolation(err, "23503", appointmentServiceFKConstraint) {
			return booking.Appointment{}, errServiceNotFound()
		}
		return booking.Appointment{}, err
	}
	return appointment, nil
}

// homeAddress, homeLatitude y homeLongitude desempaquetan el domicilio opcional
// para el INSERT: nil en los tres cuando el turno es en el local, que es lo que
// appointment_home_service_ck exige (DEC-131).
func homeAddress(h *booking.HomeService) *string {
	if h == nil {
		return nil
	}
	return &h.Address
}

func homeLatitude(h *booking.HomeService) *float64 {
	if h == nil {
		return nil
	}
	return &h.Latitude
}

func homeLongitude(h *booking.HomeService) *float64 {
	if h == nil {
		return nil
	}
	return &h.Longitude
}

func insertAppointmentCreatedHistory(
	ctx context.Context,
	q database.Queries,
	businessID, appointmentID string,
	actor booking.Actor,
) error {
	_, err := q.Exec(ctx, `
		INSERT INTO appointment_history (
			business_id, appointment_id, event_type, actor_type, actor_staff_user_id, actor_customer_id
		) VALUES ($1, $2, 'appointment_created', $3, $4, $5)`,
		businessID, appointmentID, string(actor.Type), actor.StaffUserID, actor.CustomerID,
	)
	return err
}

// formatPriceAmount convierte centavos (entero exacto, nunca coma
// flotante) al string decimal que price_amount_snapshot (numeric(12,2))
// espera, mismo criterio que catalog.FormatPriceCOP.
func formatPriceAmount(cents int64) string {
	whole := cents / 100
	frac := cents % 100
	return fmt.Sprintf("%d.%02d", whole, frac)
}

// parsePriceAmount invierte formatPriceAmount al leer de vuelta el valor
// que PostgreSQL devuelve para una columna numeric(12,2) (siempre con
// exactamente dos decimales, sin signo: price_amount_snapshot_ck exige
// >= 0).
func parsePriceAmount(raw string) (int64, error) {
	var whole, frac int64
	if _, err := fmt.Sscanf(raw, "%d.%d", &whole, &frac); err != nil {
		return 0, err
	}
	return whole*100 + frac, nil
}

func errScheduleConflict() error {
	return apperr.Conflict("el profesional ya tiene una cita en ese intervalo")
}

// errCorrectionScheduleConflict es el 409 de T8 cuando el turno volvería a
// ocupar un tramo que otro turno ya tomó (DEC-193: un `no_show` que pasa a
// `completed`, o un cancelado que pasa a `completed`/`no_show`). Mismo Kind
// que errScheduleConflict; solo cambia la explicación segura.
func errCorrectionScheduleConflict() error {
	return apperr.Conflict("otro turno ya ocupa parte de esta franja; corrige primero ese turno")
}

// noShowCut es el corte de un `no_show` (DEC-193, R1 y R5): el minuto de la
// marca, truncado, con el mismo instante con el que la guarda decidió que
// el turno ya empezó. La base lo acota a [starts_at, ends_at].
func noShowCut(now time.Time) time.Time {
	return now.UTC().Truncate(time.Minute)
}

// scheduleConflictError traduce una carrera perdida contra la restricción
// de exclusión de PostgreSQL (RN-CON-03) según el origen de la cita: la
// primitiva pública (HU-097) necesita un Kind distinguible
// (apperr.KindScheduleConflict, RN-CON-05/DEC-090) para que publicbooking
// calcule alternativas sin confundirlo con un conflicto de unicidad de
// `customer` (apperr.KindConflict), mientras que la manual (HU-061) sigue
// devolviendo el *apperr.Error genérico que ya traducía antes de HU-097.
func scheduleConflictError(origin booking.Origin) error {
	if origin == booking.OriginPublic || origin == booking.OriginNexos {
		return apperr.ScheduleConflict("la franja elegida ya no está disponible")
	}
	return errScheduleConflict()
}

func errCustomerNotFound() error {
	return apperr.NotFound("no existe un cliente con ese identificador")
}

func errProfessionalNotFound() error {
	return apperr.NotFound("no existe un profesional con ese identificador")
}

func errServiceNotFound() error {
	return apperr.NotFound("no existe un servicio con ese identificador")
}

// maxAppointmentDurationLookback acota, además de starts_at < rangeEnd, el
// extremo inferior del rango explorado por ListDailyAgenda a
// rangeStart - 24h: MaxDurationMinutesSnapshot (booking.domain.go) nunca
// deja una cita durar más de un día, así que ninguna cita que interseque
// [rangeStart, rangeEnd) puede empezar antes de ese límite. Sin esta cota,
// "starts_at < rangeEnd" por sí solo obligaría a recorrer TODO el historial
// de citas anteriores del profesional antes de aplicar el filtro ends_at >
// rangeStart; con ella, PostgreSQL usa idx_appointment_shop_professional_starts_at
// (business_id, professional_id, starts_at) como un rango acotado en ambos
// extremos (verificado con EXPLAIN (ANALYZE, BUFFERS), ver postgres/README
// o el reporte de HU-062).
const maxAppointmentDurationLookback = 24 * time.Hour

// ListDailyAgenda implementa booking.Repository.ListDailyAgenda (HU-062):
// lee, sin transacción explícita (una sola SELECT de solo lectura no
// necesita InTenantTx), las citas de professionalID cuyo intervalo interseca
// [rangeStart, rangeEnd) (DEC-075), tenant-aware por businessID además de
// RLS.
func (r *Repository) ListDailyAgenda(
	ctx context.Context,
	businessID, professionalID string,
	rangeStart, rangeEnd time.Time,
) ([]booking.DailyAgendaEntry, error) {
	shop, err := database.ValidBusinessID(businessID)
	if err != nil {
		return nil, fmt.Errorf("booking/postgres: %w", err)
	}

	var entries []booking.DailyAgendaEntry

	err = r.db.InTenantTx(ctx, shop, func(ctx context.Context, q database.Queries) error {
		rows, err := q.Query(ctx, `
			SELECT id, attendee_name, starts_at, ends_at,
			       CASE WHEN occupies_schedule THEN appointment_occupied_until(status, starts_at, ends_at, no_show_cut_at) END,
			       status, origin,
			       service_name_snapshot, duration_minutes_snapshot,
			       price_amount_snapshot, price_currency_snapshot,
			       is_home_service, service_address, service_latitude, service_longitude
			  FROM appointment
			 WHERE business_id = $1
			   AND professional_id = $2
			   AND starts_at >= $3
			   AND starts_at < $4
			   AND ends_at > $5
			 ORDER BY starts_at, id
			 LIMIT $6`,
			businessID, professionalID,
			rangeStart.Add(-maxAppointmentDurationLookback), rangeEnd, rangeStart,
			booking.DailyAgendaLimit,
		)
		if err != nil {
			return err
		}
		defer rows.Close()

		for rows.Next() {
			entry, err := scanDailyAgendaEntry(rows)
			if err != nil {
				return err
			}
			entries = append(entries, entry)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

// homeServiceColumns agrupa las cuatro columnas de domicilio de appointment
// para escanearlas juntas; appointment_home_service_ck garantiza que address,
// latitude y longitude solo son nulas cuando is es false.
type homeServiceColumns struct {
	is        bool
	address   *string
	latitude  *float64
	longitude *float64
}

func (c homeServiceColumns) value() *booking.HomeService {
	if !c.is || c.address == nil || c.latitude == nil || c.longitude == nil {
		return nil
	}
	return &booking.HomeService{Address: *c.address, Latitude: *c.latitude, Longitude: *c.longitude}
}

func scanDailyAgendaEntry(row pgx.Row) (booking.DailyAgendaEntry, error) {
	var (
		e           booking.DailyAgendaEntry
		priceAmount string
		status      string
		origin      string
	)
	var home homeServiceColumns
	err := row.Scan(
		&e.ID, &e.AttendeeName, &e.StartsAt, &e.EndsAt, &e.OccupiedUntil, &status, &origin,
		&e.ServiceNameSnapshot, &e.DurationMinutesSnapshot, &priceAmount, &e.CurrencySnapshot,
		&home.is, &home.address, &home.latitude, &home.longitude,
	)
	if err != nil {
		return booking.DailyAgendaEntry{}, err
	}
	e.HomeService = home.value()
	e.Status = booking.Status(status)
	e.Origin = booking.Origin(origin)
	cents, err := parsePriceAmount(priceAmount)
	if err != nil {
		return booking.DailyAgendaEntry{}, fmt.Errorf("booking/postgres: price_amount_snapshot ilegible: %w", err)
	}
	e.PriceAmountCentsSnapshot = cents
	return e, nil
}

func errCustomerPhoneTaken() error {
	return apperr.Conflict("ya existe un cliente con ese teléfono en este negocio")
}

func errCustomerEmailTaken() error {
	return apperr.Conflict("ya existe un cliente con ese correo en este negocio")
}

// ---------------------------------------------------------------------------
// HU-064: detalle e historial de un turno
// ---------------------------------------------------------------------------

// GetAppointmentDetail implementa booking.Repository.GetAppointmentDetail
// (CA-064-01 a CA-064-04): une `appointment` con `customer` (ambas tablas
// propias de booking, HU-060) dentro de businessID, tenant-aware además de
// RLS. found=false cubre appointmentID inexistente o de otro negocio.
func (r *Repository) GetAppointmentDetail(
	ctx context.Context,
	businessID, appointmentID string,
) (booking.AppointmentDetail, bool, error) {
	shop, err := database.ValidBusinessID(businessID)
	if err != nil {
		return booking.AppointmentDetail{}, false, fmt.Errorf("booking/postgres: %w", err)
	}

	var (
		detail booking.AppointmentDetail
		found  bool
	)
	err = r.db.InTenantTx(ctx, shop, func(ctx context.Context, q database.Queries) error {
		row := q.QueryRow(ctx, `
			SELECT a.id, a.professional_id, a.service_id, a.attendee_name,
			       c.full_name, coalesce(a.notice_phone, c.phone), coalesce(a.notice_email, c.email),
			       a.customer_note, a.starts_at, a.ends_at,
			       CASE WHEN a.occupies_schedule
			            THEN appointment_occupied_until(a.status, a.starts_at, a.ends_at, a.no_show_cut_at) END,
			       a.status, a.origin,
			       a.service_name_snapshot, a.duration_minutes_snapshot,
			       a.price_amount_snapshot, a.price_currency_snapshot,
			       a.is_home_service, a.service_address, a.service_latitude, a.service_longitude,
			       a.created_at, a.updated_at
			  FROM appointment a
			  JOIN customer c ON c.business_id = a.business_id AND c.id = a.customer_id
			 WHERE a.business_id = $1 AND a.id = $2`,
			businessID, appointmentID)

		d, ok, err := scanAppointmentDetail(row)
		if err != nil {
			return err
		}
		detail, found = d, ok
		return nil
	})
	if err != nil {
		return booking.AppointmentDetail{}, false, err
	}
	return detail, found, nil
}

func scanAppointmentDetail(row pgx.Row) (booking.AppointmentDetail, bool, error) {
	var (
		d           booking.AppointmentDetail
		priceAmount string
		status      string
		origin      string
		updatedAt   time.Time
		home        homeServiceColumns
	)
	err := row.Scan(
		&d.ID, &d.ProfessionalID, &d.ServiceID, &d.AttendeeName,
		&d.CustomerFullName, &d.CustomerPhone, &d.CustomerEmail,
		&d.CustomerNote, &d.StartsAt, &d.EndsAt, &d.OccupiedUntil, &status, &origin,
		&d.ServiceNameSnapshot, &d.DurationMinutesSnapshot,
		&priceAmount, &d.CurrencySnapshot,
		&home.is, &home.address, &home.latitude, &home.longitude,
		&d.CreatedAt, &updatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return booking.AppointmentDetail{}, false, nil
		}
		return booking.AppointmentDetail{}, false, err
	}
	d.HomeService = home.value()
	d.Status = booking.Status(status)
	d.Origin = booking.Origin(origin)
	cents, err := parsePriceAmount(priceAmount)
	if err != nil {
		return booking.AppointmentDetail{}, false, fmt.Errorf("booking/postgres: price_amount_snapshot ilegible: %w", err)
	}
	d.PriceAmountCentsSnapshot = cents
	d.VersionToken = booking.EncodeVersionToken(d.ID, updatedAt)
	return d, true, nil
}

// appointmentExists confirma, dentro de la misma InTenantTx que la consulta
// de historial, que appointmentID pertenece a businessID: sin este
// chequeo explícito, un appointmentID inexistente y uno sin ningún evento
// todavía serían indistinguibles (cero filas en ambos casos).
func appointmentExists(ctx context.Context, q database.Queries, businessID, appointmentID string) (bool, error) {
	var exists bool
	err := q.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM appointment WHERE business_id = $1 AND id = $2)`,
		businessID, appointmentID,
	).Scan(&exists)
	if err != nil {
		return false, err
	}
	return exists, nil
}

// ListAppointmentHistory implementa booking.Repository.ListAppointmentHistory
// (CA-064-05): pide LIMIT+1 filas para saber si hay página siguiente sin una
// segunda consulta COUNT, ordenadas por (occurred_at, id) — los dos últimos
// campos de idx_appointment_history_shop_appointment_occurred
// (business_id, appointment_id, occurred_at), verificado con
// EXPLAIN (ANALYZE, BUFFERS) como Index Scan (ver nava-docs/agenda/apps/api/README.md). Las
// filas de appointment_history_change de toda la página se leen en UNA
// segunda consulta con `history_id = ANY(...)`, nunca una por fila (trabajo
// requerido §2.3, "sin generar N+1").
func (r *Repository) ListAppointmentHistory(
	ctx context.Context,
	businessID, appointmentID string,
	cursor *booking.HistoryCursor,
	limit int,
) ([]booking.HistoryRow, *booking.HistoryCursor, bool, error) {
	shop, err := database.ValidBusinessID(businessID)
	if err != nil {
		return nil, nil, false, fmt.Errorf("booking/postgres: %w", err)
	}

	var (
		items []booking.HistoryRow
		next  *booking.HistoryCursor
		found bool
	)
	err = r.db.InTenantTx(ctx, shop, func(ctx context.Context, q database.Queries) error {
		exists, err := appointmentExists(ctx, q, businessID, appointmentID)
		if err != nil {
			return err
		}
		if !exists {
			return nil
		}
		found = true

		var afterOccurredAt any
		var afterID any
		if cursor != nil {
			afterOccurredAt = cursor.OccurredAt
			afterID = cursor.ID
		}

		rows, err := q.Query(ctx, `
			SELECT id, event_type, actor_type, actor_staff_user_id, actor_customer_id,
			       reason, occurred_at
			  FROM appointment_history
			 WHERE business_id = $1 AND appointment_id = $2
			   AND ($3::timestamptz IS NULL OR (occurred_at, id) > ($3::timestamptz, $4::uuid))
			 ORDER BY occurred_at, id
			 LIMIT $5`,
			businessID, appointmentID, afterOccurredAt, afterID, limit+1,
		)
		if err != nil {
			return err
		}
		fetched, err := scanHistoryRows(rows)
		if err != nil {
			return err
		}

		hasMore := len(fetched) > limit
		if hasMore {
			fetched = fetched[:limit]
		}
		if len(fetched) > 0 && hasMore {
			last := fetched[len(fetched)-1]
			next = &booking.HistoryCursor{OccurredAt: last.OccurredAt, ID: last.ID}
		}

		changesByHistoryID, err := loadHistoryChanges(ctx, q, businessID, historyIDs(fetched))
		if err != nil {
			return err
		}
		for i := range fetched {
			fetched[i].Changes = changesByHistoryID[fetched[i].ID]
		}

		items = fetched
		return nil
	})
	if err != nil {
		return nil, nil, false, err
	}
	return items, next, found, nil
}

func scanHistoryRows(rows pgx.Rows) ([]booking.HistoryRow, error) {
	defer rows.Close()
	var out []booking.HistoryRow
	for rows.Next() {
		var (
			row       booking.HistoryRow
			eventType string
			actorType string
		)
		if err := rows.Scan(
			&row.ID, &eventType, &actorType, &row.ActorStaffUserID, &row.ActorCustomerID,
			&row.Reason, &row.OccurredAt,
		); err != nil {
			return nil, err
		}
		row.EventType = booking.EventType(eventType)
		row.ActorType = booking.ActorType(actorType)
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func historyIDs(rows []booking.HistoryRow) []string {
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids
}

// loadHistoryChanges lee, en una sola consulta, los campos modificados de
// TODAS las entradas de historial ids ya cargadas (trabajo requerido §2.3):
// orden estable (history_id, field_name) para que la representación no
// dependa del orden físico de inserción.
func loadHistoryChanges(
	ctx context.Context,
	q database.Queries,
	businessID string,
	ids []string,
) (map[string][]booking.HistoryChange, error) {
	byHistory := make(map[string][]booking.HistoryChange)
	if len(ids) == 0 {
		return byHistory, nil
	}

	rows, err := q.Query(ctx, `
		SELECT history_id, field_name, previous_value, new_value
		  FROM appointment_history_change
		 WHERE business_id = $1 AND history_id = ANY($2)
		 ORDER BY history_id, field_name`,
		businessID, ids,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			historyID string
			change    booking.HistoryChange
		)
		if err := rows.Scan(&historyID, &change.FieldName, &change.PreviousValue, &change.NewValue); err != nil {
			return nil, err
		}
		byHistory[historyID] = append(byHistory[historyID], change)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return byHistory, nil
}

// CustomerNames implementa booking.Repository.CustomerNames (HU-064): una
// sola consulta por lote con `= ANY($2)`, tenant-aware por business_id
// además de RLS. Un id sin coincidencia simplemente está ausente del mapa
// devuelto.
func (r *Repository) CustomerNames(ctx context.Context, businessID string, customerIDs []string) (map[string]string, error) {
	names := make(map[string]string, len(customerIDs))
	if len(customerIDs) == 0 {
		return names, nil
	}

	shop, err := database.ValidBusinessID(businessID)
	if err != nil {
		return nil, fmt.Errorf("booking/postgres: %w", err)
	}

	err = r.db.InTenantTx(ctx, shop, func(ctx context.Context, q database.Queries) error {
		rows, err := q.Query(ctx,
			`SELECT id, full_name FROM customer WHERE business_id = $1 AND id = ANY($2)`,
			businessID, customerIDs)
		if err != nil {
			return err
		}
		defer rows.Close()

		for rows.Next() {
			var id, name string
			if err := rows.Scan(&id, &name); err != nil {
				return err
			}
			names[id] = name
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return names, nil
}

// ---------------------------------------------------------------------------
// HU-065: reprogramación auditada (T2)
// ---------------------------------------------------------------------------

// rescheduleAppointmentOperation identifica, para el protocolo de
// idempotencia (RN-IDE-01, DEC-043), la operación de HU-065: una clave ya
// usada para crear un turno o para cualquier otra operación no puede
// reutilizarse aquí (idempotency_begin responde OutcomeConflictOperation).
const rescheduleAppointmentOperation idempotency.Operation = "reschedule_appointment"

// rescheduleAppointmentIdempotencyTTL es la vigencia de una reclamación
// OutcomeProceed sin completar todavía, mismo valor que
// createManualAppointmentIdempotencyTTL: sin ninguna razón de negocio para
// diferir de ese precedente.
const rescheduleAppointmentIdempotencyTTL = 10 * time.Minute

// currentAppointmentForReschedule es la fila que lockAppointmentForReschedule
// lee con `FOR UPDATE`: exactamente los campos que Reschedule necesita para
// verificar la precondición y reconstruir la representación final, sin
// columnas de control innecesarias (occupies_schedule, business_id).
type currentAppointmentForReschedule struct {
	id                      string
	professionalID          string
	serviceID               string
	customerID              string
	attendeeName            string
	startsAt                time.Time
	endsAt                  time.Time
	status                  string
	origin                  string
	serviceNameSnapshot     string
	durationMinutesSnapshot int
	priceAmountSnapshot     string
	currencySnapshot        string
	customerNote            *string
	createdAt               time.Time
	updatedAt               time.Time
}

// lockAppointmentForReschedule bloquea la fila (`FOR UPDATE`) dentro de la
// transacción vigente: ninguna otra transacción puede leer-modificar la
// misma fila hasta que esta transacción termine (COMMIT o ROLLBACK), lo que
// hace segura la verificación de versión/estado que Reschedule ejecuta a
// continuación frente a una segunda solicitud concurrente sobre la misma
// cita. found=false cubre appointmentID inexistente o de otro negocio.
func lockAppointmentForReschedule(
	ctx context.Context,
	q database.Queries,
	businessID, appointmentID string,
) (currentAppointmentForReschedule, bool, error) {
	var row currentAppointmentForReschedule
	err := q.QueryRow(ctx, `
		SELECT id, professional_id, service_id, customer_id, attendee_name,
		       starts_at, ends_at, status, origin,
		       service_name_snapshot, duration_minutes_snapshot, price_amount_snapshot, price_currency_snapshot,
		       customer_note, created_at, updated_at
		  FROM appointment
		 WHERE business_id = $1 AND id = $2
		 FOR UPDATE`,
		businessID, appointmentID,
	).Scan(
		&row.id, &row.professionalID, &row.serviceID, &row.customerID, &row.attendeeName,
		&row.startsAt, &row.endsAt, &row.status, &row.origin,
		&row.serviceNameSnapshot, &row.durationMinutesSnapshot, &row.priceAmountSnapshot, &row.currencySnapshot,
		&row.customerNote, &row.createdAt, &row.updatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return currentAppointmentForReschedule{}, false, nil
		}
		return currentAppointmentForReschedule{}, false, err
	}
	return row, true, nil
}

// updateAppointmentInterval aplica el nuevo intervalo sobre la fila YA
// bloqueada por lockAppointmentForReschedule, dentro de la misma
// transacción: el disparador appointment_set_updated_at recalcula
// updated_at, y la misma restricción de exclusión GiST que protege un
// INSERT (appointment_professional_interval_excl) se evalúa igual sobre este
// UPDATE, excluyendo automáticamente la propia fila del chequeo.
func updateAppointmentInterval(
	ctx context.Context,
	q database.Queries,
	businessID, appointmentID string,
	newStartsAt, newEndsAt time.Time,
) (time.Time, error) {
	var updatedAt time.Time
	err := q.QueryRow(ctx, `
		UPDATE appointment
		   SET starts_at = $3, ends_at = $4
		 WHERE business_id = $1 AND id = $2
		RETURNING updated_at`,
		businessID, appointmentID, newStartsAt, newEndsAt,
	).Scan(&updatedAt)
	if err != nil {
		if isConstraintViolation(err, "23P01", appointmentProfessionalIntervalExclConstraint) {
			return time.Time{}, errScheduleConflict()
		}
		if isDeadlockDetected(err) {
			// Mismo criterio que insertAppointment: PostgreSQL puede
			// reportar 40P01 en vez de 23P01 para la transacción perdedora
			// de dos escrituras concurrentes que se disputan el mismo
			// índice GiST.
			return time.Time{}, errScheduleConflict()
		}
		return time.Time{}, err
	}
	return updatedAt, nil
}

// insertAppointmentRescheduledHistory inserta, dentro de la misma
// transacción, el evento appointment_rescheduled y sus dos cambios
// anterior/nuevo (starts_at, ends_at), como instantes RFC 3339 en UTC: un
// valor determinista y sin ambigüedad de zona, apto para
// appointment_history_change.previous_value/new_value (texto, hasta 1000
// caracteres).
func insertAppointmentRescheduledHistory(
	ctx context.Context,
	q database.Queries,
	businessID, appointmentID string,
	actor booking.Actor,
	prevStartsAt, prevEndsAt, newStartsAt, newEndsAt time.Time,
) error {
	var historyID string
	err := q.QueryRow(ctx, `
		INSERT INTO appointment_history (
			business_id, appointment_id, event_type, actor_type, actor_staff_user_id, actor_customer_id
		) VALUES ($1, $2, 'appointment_rescheduled', $3, $4, $5)
		RETURNING id`,
		businessID, appointmentID, string(actor.Type), actor.StaffUserID, actor.CustomerID,
	).Scan(&historyID)
	if err != nil {
		return err
	}

	_, err = q.Exec(ctx, `
		INSERT INTO appointment_history_change (business_id, history_id, field_name, previous_value, new_value)
		VALUES
			($1, $2, 'starts_at', $3, $4),
			($1, $2, 'ends_at', $5, $6)`,
		businessID, historyID,
		prevStartsAt.UTC().Format(time.RFC3339), newStartsAt.UTC().Format(time.RFC3339),
		prevEndsAt.UTC().Format(time.RFC3339), newEndsAt.UTC().Format(time.RFC3339),
	)
	return err
}

func newRescheduleAppointment(row currentAppointmentForReschedule) (booking.RescheduleAppointment, error) {
	cents, err := parsePriceAmount(row.priceAmountSnapshot)
	if err != nil {
		return booking.RescheduleAppointment{}, fmt.Errorf("booking/postgres: price_amount_snapshot ilegible: %w", err)
	}
	return booking.RescheduleAppointment{
		ID:                       row.id,
		ProfessionalID:           row.professionalID,
		ServiceID:                row.serviceID,
		CustomerID:               row.customerID,
		AttendeeName:             row.attendeeName,
		StartsAt:                 row.startsAt,
		EndsAt:                   row.endsAt,
		Status:                   booking.Status(row.status),
		Origin:                   booking.Origin(row.origin),
		ServiceNameSnapshot:      row.serviceNameSnapshot,
		DurationMinutesSnapshot:  row.durationMinutesSnapshot,
		PriceAmountCentsSnapshot: cents,
		CurrencySnapshot:         row.currencySnapshot,
		CustomerNote:             row.customerNote,
		VersionToken:             booking.EncodeVersionToken(row.id, row.updatedAt),
		CreatedAt:                row.createdAt,
	}, nil
}

// rescheduleAppointmentResponseWire es la forma exacta que Reschedule
// serializa como cuerpo almacenado de idempotencia: debe coincidir campo a
// campo con httpapi.AppointmentRescheduledResponse para que una repetición
// exacta reproduzca bytes idénticos a los de la respuesta original (mismo
// criterio que manualAppointmentResponseWire).
type rescheduleAppointmentResponseWire struct {
	ID              string  `json:"id"`
	ProfessionalID  string  `json:"professionalId"`
	ServiceID       string  `json:"serviceId"`
	CustomerID      string  `json:"customerId"`
	AttendeeName    string  `json:"attendeeName"`
	StartsAt        string  `json:"startsAt"`
	EndsAt          string  `json:"endsAt"`
	Status          string  `json:"status"`
	Origin          string  `json:"origin"`
	ServiceName     string  `json:"serviceName"`
	DurationMinutes int     `json:"durationMinutes"`
	PriceAmount     string  `json:"priceAmount"`
	Currency        string  `json:"currency"`
	CustomerNote    *string `json:"customerNote"`
	VersionToken    string  `json:"versionToken"`
	CreatedAt       string  `json:"createdAt"`
}

func newRescheduleAppointmentResponseWire(a booking.RescheduleAppointment) rescheduleAppointmentResponseWire {
	return rescheduleAppointmentResponseWire{
		ID:              a.ID,
		ProfessionalID:  a.ProfessionalID,
		ServiceID:       a.ServiceID,
		CustomerID:      a.CustomerID,
		AttendeeName:    a.AttendeeName,
		StartsAt:        a.StartsAt.Format(time.RFC3339),
		EndsAt:          a.EndsAt.Format(time.RFC3339),
		Status:          string(a.Status),
		Origin:          string(a.Origin),
		ServiceName:     a.ServiceNameSnapshot,
		DurationMinutes: a.DurationMinutesSnapshot,
		PriceAmount:     formatPriceAmount(a.PriceAmountCentsSnapshot),
		Currency:        a.CurrencySnapshot,
		CustomerNote:    a.CustomerNote,
		VersionToken:    a.VersionToken,
		CreatedAt:       a.CreatedAt.Format(time.RFC3339),
	}
}

func errAppointmentNotFound() error {
	return apperr.NotFound("no existe una cita con ese identificador")
}

// errVersionConflict cubre HU-065: el token opaco de versión que el cliente
// envió (cabecera If-Match) ya no coincide con la representación vigente,
// verificado con la fila ya bloqueada dentro de la transacción.
func errVersionConflict() error {
	return apperr.VersionConflict("el turno cambió desde que se leyó; recarga antes de reintentar")
}

// errAppointmentNotConfirmed cubre HU-065: T2 solo aplica sobre una cita
// `confirmed`, verificado con la fila ya bloqueada dentro de la transacción
// (nunca confía en el estado que RescheduleService leyó antes de abrir
// esta transacción).
func errAppointmentNotConfirmed() error {
	return apperr.InvalidState("el turno ya no está confirmado; recarga para ver su estado actual")
}

// errAppointmentNotStarted cubre HU-067 (CA-067-03): T4 manual/T7 solo
// aplican sobre una cita `confirmed` cuyo starts_at ya pasó, verificado con
// la fila ya bloqueada dentro de la transacción contra el instante que el
// dominio resolvió (input.Now). apperr.Validation (422), nunca un estado
// de conflicto: la operación es inválida, no está en disputa con otra
// escritura.
func errAppointmentNotStarted() error {
	return apperr.Validation("el turno todavía no comienza; espera hasta su hora de inicio")
}

// errAppointmentAlreadyClosed cubre HU-067 (CA-067-05): el turno, con la
// fila ya bloqueada, tiene un resultado terminal distinto del que el
// comando intenta aplicar (el resultado contrario, o cualquier estado
// cancelado). Repetir el MISMO resultado nunca llega aquí: se resuelve como
// no-op antes de esta rama.
func errAppointmentAlreadyClosed() error {
	return apperr.InvalidState("el turno ya tiene un resultado terminal registrado; una futura corrección (T8) permitirá cambiarlo")
}

// errAppointmentNotTerminal cubre HU-068 (T8): el turno, con la fila ya
// bloqueada, todavía está `confirmed` — no tiene ningún resultado terminal
// que corregir. Mismo mensaje que booking.errAppointmentNotTerminal
// (duplicado local, mismo criterio que errAppointmentNotFound frente a
// booking.errAppointmentNotFound: postgres no importa símbolos no
// exportados de booking, CA-002-06).
func errAppointmentNotTerminal() error {
	return apperr.InvalidState("el turno todavía no tiene un resultado terminal para corregir")
}

// Reschedule implementa booking.Repository.Reschedule (HU-065, T2): Begin,
// bloquear la fila, verificar versión/estado con la fila ya bloqueada,
// aplicar el nuevo intervalo (o detectar el no-op del mismo intervalo),
// insertar el evento appointment_rescheduled y Complete, todo dentro de UNA
// sola InTenantTx.
func (r *Repository) Reschedule(
	ctx context.Context,
	businessID string,
	input booking.RescheduleInput,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
) (booking.RescheduleResult, error) {
	shop, err := database.ValidBusinessID(businessID)
	if err != nil {
		return booking.RescheduleResult{}, fmt.Errorf("booking/postgres: %w", err)
	}

	var result booking.RescheduleResult

	err = r.db.InTenantTx(ctx, shop, func(ctx context.Context, q database.Queries) error {
		decision, err := r.coord.Begin(ctx, q, shop, key, rescheduleAppointmentOperation, fingerprint, rescheduleAppointmentIdempotencyTTL)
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

		current, found, err := lockAppointmentForReschedule(ctx, q, businessID, input.AppointmentID)
		if err != nil {
			return err
		}
		if !found {
			return errAppointmentNotFound()
		}

		if booking.EncodeVersionToken(current.id, current.updatedAt) != input.ExpectedVersionToken {
			return errVersionConflict()
		}
		if current.status != string(booking.StatusConfirmed) {
			return errAppointmentNotConfirmed()
		}

		if !current.startsAt.Equal(input.NewStartsAt) || !current.endsAt.Equal(input.NewEndsAt) {
			updatedAt, err := updateAppointmentInterval(ctx, q, businessID, current.id, input.NewStartsAt, input.NewEndsAt)
			if err != nil {
				return err
			}
			if err := r.appointmentChanged(ctx, q, businessID, current.id); err != nil {
				return err
			}
			if err := r.noticeRequired(ctx, q, businessID, current.id, NoticeRescheduled); err != nil {
				return err
			}
			if err := r.reminderRequired(ctx, q, businessID, current.id); err != nil {
				return err
			}
			if err := insertAppointmentRescheduledHistory(
				ctx, q, businessID, current.id, input.Actor,
				current.startsAt, current.endsAt, input.NewStartsAt, input.NewEndsAt,
			); err != nil {
				return err
			}
			current.startsAt = input.NewStartsAt
			current.endsAt = input.NewEndsAt
			current.updatedAt = updatedAt
		}
		// El intervalo idéntico es un no-op exitoso (trabajo requerido
		// §2.6): ni UPDATE ni historial, la fila conserva su updated_at
		// vigente.

		final, err := newRescheduleAppointment(current)
		if err != nil {
			return err
		}

		body, err := json.Marshal(newRescheduleAppointmentResponseWire(final))
		if err != nil {
			return fmt.Errorf("marshal rescheduled appointment: %w", err)
		}
		stored := idempotency.StoredResponse{
			Status:      200,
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

		result.Appointment = final
		result.Response = stored
		return nil
	})
	if err != nil {
		return booking.RescheduleResult{}, err
	}
	return result, nil
}

// ---------------------------------------------------------------------------
// HU-066: cancelación auditada por el profesional (T6)
// ---------------------------------------------------------------------------

// cancelAppointmentByProfessionalOperation identifica, para el protocolo de
// idempotencia (RN-IDE-01, DEC-043), la operación de HU-066: una clave ya
// usada para crear o reprogramar un turno no puede reutilizarse aquí
// (idempotency_begin responde OutcomeConflictOperation).
const cancelAppointmentByProfessionalOperation idempotency.Operation = "cancel_appointment_by_professional"

// cancelAppointmentByProfessionalIdempotencyTTL es la vigencia de una reclamación
// OutcomeProceed sin completar todavía, mismo valor que
// rescheduleAppointmentIdempotencyTTL: sin ninguna razón de negocio para
// diferir de ese precedente.
const cancelAppointmentByProfessionalIdempotencyTTL = 10 * time.Minute

// updateAppointmentStatusCancelledByProfessional aplica el estado terminal sobre
// la fila YA bloqueada por lockAppointmentForReschedule, dentro de la misma
// transacción. appointment_resolved_at_ck exige resolved_at NOT NULL (y
// >= created_at) para cualquier estado distinto de `confirmed`: por eso
// status y resolved_at se fijan en la MISMA sentencia, nunca en dos pasos
// que dejarían una fila transitoriamente inconsistente con el CHECK.
// Cancelar nunca puede violar appointment_professional_interval_excl (mover un
// turno FUERA de occupies_schedule solo puede liberar la exclusión, nunca
// competir por ella), así que este UPDATE no necesita traducir 23P01.
func updateAppointmentStatusCancelledByProfessional(
	ctx context.Context,
	q database.Queries,
	businessID, appointmentID string,
) (time.Time, error) {
	var updatedAt time.Time
	err := q.QueryRow(ctx, `
		UPDATE appointment
		   SET status = 'cancelled_by_professional', resolved_at = now()
		 WHERE business_id = $1 AND id = $2
		RETURNING updated_at`,
		businessID, appointmentID,
	).Scan(&updatedAt)
	if err != nil {
		return time.Time{}, err
	}
	return updatedAt, nil
}

// insertAppointmentCancelledByProfessionalHistory inserta, dentro de la misma
// transacción, el evento appointment_cancelled_by_professional y su único cambio
// (status: confirmed -> cancelled_by_professional), mismo criterio de dos INSERT
// que insertAppointmentRescheduledHistory.
func insertAppointmentCancelledByProfessionalHistory(
	ctx context.Context,
	q database.Queries,
	businessID, appointmentID string,
	actor booking.Actor,
) error {
	var historyID string
	err := q.QueryRow(ctx, `
		INSERT INTO appointment_history (
			business_id, appointment_id, event_type, actor_type, actor_staff_user_id, actor_customer_id
		) VALUES ($1, $2, 'appointment_cancelled_by_professional', $3, $4, $5)
		RETURNING id`,
		businessID, appointmentID, string(actor.Type), actor.StaffUserID, actor.CustomerID,
	).Scan(&historyID)
	if err != nil {
		return err
	}

	_, err = q.Exec(ctx, `
		INSERT INTO appointment_history_change (business_id, history_id, field_name, previous_value, new_value)
		VALUES ($1, $2, 'status', 'confirmed', 'cancelled_by_professional')`,
		businessID, historyID,
	)
	return err
}

func newCancelledAppointment(row currentAppointmentForReschedule) (booking.CancelledAppointment, error) {
	cents, err := parsePriceAmount(row.priceAmountSnapshot)
	if err != nil {
		return booking.CancelledAppointment{}, fmt.Errorf("booking/postgres: price_amount_snapshot ilegible: %w", err)
	}
	return booking.CancelledAppointment{
		ID:                       row.id,
		ProfessionalID:           row.professionalID,
		ServiceID:                row.serviceID,
		CustomerID:               row.customerID,
		AttendeeName:             row.attendeeName,
		StartsAt:                 row.startsAt,
		EndsAt:                   row.endsAt,
		Status:                   booking.Status(row.status),
		Origin:                   booking.Origin(row.origin),
		ServiceNameSnapshot:      row.serviceNameSnapshot,
		DurationMinutesSnapshot:  row.durationMinutesSnapshot,
		PriceAmountCentsSnapshot: cents,
		CurrencySnapshot:         row.currencySnapshot,
		CustomerNote:             row.customerNote,
		VersionToken:             booking.EncodeVersionToken(row.id, row.updatedAt),
		CreatedAt:                row.createdAt,
	}, nil
}

// cancelAppointmentByProfessionalResponseWire es la forma exacta que CancelByProfessional
// serializa como cuerpo almacenado de idempotencia: debe coincidir campo a
// campo con httpapi.CancelAppointmentByProfessionalResponse para que una
// repetición exacta reproduzca bytes idénticos a los de la respuesta
// original (mismo criterio que rescheduleAppointmentResponseWire).
type cancelAppointmentByProfessionalResponseWire struct {
	ID              string  `json:"id"`
	ProfessionalID  string  `json:"professionalId"`
	ServiceID       string  `json:"serviceId"`
	CustomerID      string  `json:"customerId"`
	AttendeeName    string  `json:"attendeeName"`
	StartsAt        string  `json:"startsAt"`
	EndsAt          string  `json:"endsAt"`
	Status          string  `json:"status"`
	Origin          string  `json:"origin"`
	ServiceName     string  `json:"serviceName"`
	DurationMinutes int     `json:"durationMinutes"`
	PriceAmount     string  `json:"priceAmount"`
	Currency        string  `json:"currency"`
	CustomerNote    *string `json:"customerNote"`
	VersionToken    string  `json:"versionToken"`
	CreatedAt       string  `json:"createdAt"`
}

func newCancelAppointmentByProfessionalResponseWire(a booking.CancelledAppointment) cancelAppointmentByProfessionalResponseWire {
	return cancelAppointmentByProfessionalResponseWire{
		ID:              a.ID,
		ProfessionalID:  a.ProfessionalID,
		ServiceID:       a.ServiceID,
		CustomerID:      a.CustomerID,
		AttendeeName:    a.AttendeeName,
		StartsAt:        a.StartsAt.Format(time.RFC3339),
		EndsAt:          a.EndsAt.Format(time.RFC3339),
		Status:          string(a.Status),
		Origin:          string(a.Origin),
		ServiceName:     a.ServiceNameSnapshot,
		DurationMinutes: a.DurationMinutesSnapshot,
		PriceAmount:     formatPriceAmount(a.PriceAmountCentsSnapshot),
		Currency:        a.CurrencySnapshot,
		CustomerNote:    a.CustomerNote,
		VersionToken:    a.VersionToken,
		CreatedAt:       a.CreatedAt.Format(time.RFC3339),
	}
}

// CancelByProfessional implementa booking.Repository.CancelByProfessional (HU-066, T6):
// Begin, bloquear la fila, verificar de nuevo con la fila ya bloqueada
// (no-op si ya está cancelled_by_professional, InvalidState si es cualquier otro
// estado terminal, VersionConflict si el token no coincide mientras sigue
// confirmed), aplicar el estado terminal + insertar
// appointment_cancelled_by_professional, y Complete, todo dentro de UNA sola
// InTenantTx. Reutiliza lockAppointmentForReschedule/
// currentAppointmentForReschedule (HU-065): misma fila, mismas columnas,
// ningún motivo para duplicar el SELECT ... FOR UPDATE.
func (r *Repository) CancelByProfessional(
	ctx context.Context,
	businessID string,
	input booking.CancelAppointmentByProfessionalInput,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
) (booking.CancelAppointmentByProfessionalResult, error) {
	shop, err := database.ValidBusinessID(businessID)
	if err != nil {
		return booking.CancelAppointmentByProfessionalResult{}, fmt.Errorf("booking/postgres: %w", err)
	}

	var result booking.CancelAppointmentByProfessionalResult

	err = r.db.InTenantTx(ctx, shop, func(ctx context.Context, q database.Queries) error {
		decision, err := r.coord.Begin(ctx, q, shop, key, cancelAppointmentByProfessionalOperation, fingerprint, cancelAppointmentByProfessionalIdempotencyTTL)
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

		current, found, err := lockAppointmentForReschedule(ctx, q, businessID, input.AppointmentID)
		if err != nil {
			return err
		}
		if !found {
			return errAppointmentNotFound()
		}

		switch {
		case current.status == string(booking.StatusCancelledByProfessional):
			// CA-066-04: una cancelación repetida por CUALQUIER profesional de
			// el negocio siempre tiene éxito, sin comparar versionToken
			// (el que el cliente conserva ya quedó obsoleto tras la
			// primera cancelación) y sin duplicar el evento de historial.
		case current.status != string(booking.StatusConfirmed):
			return errAppointmentNotConfirmed()
		default:
			if booking.EncodeVersionToken(current.id, current.updatedAt) != input.ExpectedVersionToken {
				return errVersionConflict()
			}
			updatedAt, err := updateAppointmentStatusCancelledByProfessional(ctx, q, businessID, current.id)
			if err != nil {
				return err
			}
			if err := r.appointmentChanged(ctx, q, businessID, current.id); err != nil {
				return err
			}
			if err := r.noticeRequired(ctx, q, businessID, current.id, NoticeCancelledByProfessional); err != nil {
				return err
			}
			if err := insertAppointmentCancelledByProfessionalHistory(ctx, q, businessID, current.id, input.Actor); err != nil {
				return err
			}
			current.status = string(booking.StatusCancelledByProfessional)
			current.updatedAt = updatedAt
		}

		final, err := newCancelledAppointment(current)
		if err != nil {
			return err
		}

		body, err := json.Marshal(newCancelAppointmentByProfessionalResponseWire(final))
		if err != nil {
			return fmt.Errorf("marshal cancelled appointment: %w", err)
		}
		stored := idempotency.StoredResponse{
			Status:      200,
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

		result.Appointment = final
		result.Response = stored
		return nil
	})
	if err != nil {
		return booking.CancelAppointmentByProfessionalResult{}, err
	}
	return result, nil
}

// ---------------------------------------------------------------------------
// HU-099: cancelación por el cliente con el enlace de su turno (T5)
// ---------------------------------------------------------------------------

// cancelAppointmentByCustomerOperation identifica la operación de HU-099 para
// el protocolo de idempotencia (RN-IDE-01, DEC-043), igual que
// cancelAppointmentByProfessionalOperation: una clave usada para otra operación no
// puede reutilizarse aquí.
const cancelAppointmentByCustomerOperation idempotency.Operation = "cancel_appointment_by_customer"

// cancelAppointmentByCustomerIdempotencyTTL: mismo valor que las demás
// operaciones de escritura de booking.
const cancelAppointmentByCustomerIdempotencyTTL = 10 * time.Minute

// customerCancellationResponseWire es el cuerpo almacenado de idempotencia de
// T5 y también el 200 de la API: deliberadamente solo el estado final, sin
// identificadores internos ni datos del turno (el cliente ya los tiene).
type customerCancellationResponseWire struct {
	Status string `json:"status"`
}

var _ booking.CustomerCancellationRepository = (*Repository)(nil)

// readCancellationPolicy lee la política vigente DENTRO de la transacción que
// ya tiene la fila de la cita bloqueada, para que un cambio de configuración
// concurrente no pueda quedar a medio camino (RN-CAN-02: aplica desde que se
// confirma el cambio).
//
// customerID es el dueño de la cita: el tope de cancelaciones propias (DEC-197) se cuenta por
// cliente. Cuentan las del propio cliente (estado `cancelled_by_customer`), a tiempo o tardías,
// resueltas en los últimos CustomerCancellationWindowDays días; las del profesional no. La
// cancelación que se evalúa todavía no se ha escrito, así que no se cuenta a sí misma.
func readCancellationPolicy(ctx context.Context, q database.Queries, businessID, customerID string) (booking.CustomerCancellationPolicy, error) {
	var (
		p       booking.CustomerCancellationPolicy
		allowed bool
	)
	err := q.QueryRow(ctx, `
		SELECT b.cancellation_deadline_minutes, b.late_cancellation_client_allowed, b.late_cancellation_reason_required,
		       b.client_cancellation_allowed, b.client_cancellation_limit,
		       (SELECT count(*)
		          FROM appointment c
		         WHERE c.business_id = b.id
		           AND c.customer_id = $2
		           AND c.status = 'cancelled_by_customer'
		           AND c.resolved_at > now() - make_interval(days => $3))
		  FROM business b
		 WHERE b.id = $1`,
		businessID, customerID, booking.CustomerCancellationWindowDays,
	).Scan(&p.DeadlineMinutes, &p.LateClientAllowed, &p.LateReasonRequired, &allowed, &p.ClientLimit, &p.RecentByCustomer)
	p.SelfCancelDisabled = !allowed
	return p, err
}

// updateAppointmentStatusCancelledByCustomer aplica el estado terminal, el
// motivo y resolved_at en UNA sola sentencia (appointment_resolved_at_ck y
// appointment_cancellation_reason_ck exigen coherencia entre las tres
// columnas). reason vacío se guarda como NULL: no se inventa un motivo.
func updateAppointmentStatusCancelledByCustomer(
	ctx context.Context,
	q database.Queries,
	businessID, appointmentID, reason string,
) error {
	_, err := q.Exec(ctx, `
		UPDATE appointment
		   SET status = 'cancelled_by_customer', resolved_at = now(), cancellation_reason = NULLIF($3, '')
		 WHERE business_id = $1 AND id = $2`,
		businessID, appointmentID, reason,
	)
	return err
}

// insertAppointmentCancelledByCustomerHistory inserta el evento con actor
// cliente (la persona dueña de la cita, RN-HIS-01) y su único cambio de
// estado, en la misma transacción que el UPDATE.
func insertAppointmentCancelledByCustomerHistory(
	ctx context.Context,
	q database.Queries,
	businessID, appointmentID, customerID, reason string,
) error {
	var historyID string
	err := q.QueryRow(ctx, `
		INSERT INTO appointment_history (
			business_id, appointment_id, event_type, actor_type, actor_customer_id, reason
		) VALUES ($1, $2, 'appointment_cancelled_by_customer', 'customer', $3, NULLIF($4, ''))
		RETURNING id`,
		businessID, appointmentID, customerID, reason,
	).Scan(&historyID)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `
		INSERT INTO appointment_history_change (business_id, history_id, field_name, previous_value, new_value)
		VALUES ($1, $2, 'status', 'confirmed', 'cancelled_by_customer')`,
		businessID, historyID,
	)
	return err
}

// CancelByCustomer implementa booking.CustomerCancellationRepository (HU-099,
// T5), con la misma estructura transaccional que CancelByProfessional: Begin,
// bloquear la fila, verificar con la fila bloqueada, aplicar estado + motivo +
// historial, Complete. El enlace NO se revoca (DEC-136): sigue mostrando el
// turno como cancelado. Un rechazo (versión, estado o
// política) devuelve el error y revierte la transacción completa, incluida la
// reclamación de idempotencia: no deja ninguna escritura ni consume la clave.
func (r *Repository) CancelByCustomer(
	ctx context.Context,
	businessID string,
	input booking.CancelAppointmentByCustomerInput,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
) (booking.CancelAppointmentByCustomerResult, error) {
	shop, err := database.ValidBusinessID(businessID)
	if err != nil {
		return booking.CancelAppointmentByCustomerResult{}, fmt.Errorf("booking/postgres: %w", err)
	}

	var result booking.CancelAppointmentByCustomerResult

	err = r.db.InTenantTx(ctx, shop, func(ctx context.Context, q database.Queries) error {
		decision, err := r.coord.Begin(ctx, q, shop, key, cancelAppointmentByCustomerOperation, fingerprint, cancelAppointmentByCustomerIdempotencyTTL)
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

		current, found, err := lockAppointmentForReschedule(ctx, q, businessID, input.AppointmentID)
		if err != nil {
			return err
		}
		if !found {
			return errAppointmentNotFound()
		}

		switch {
		case current.status == string(booking.StatusCancelledByCustomer):
			// Ya cancelada por el cliente (p. ej. una segunda llamada con otra
			// clave que llegó antes de ver la primera respuesta): éxito sin tocar nada
			// y sin duplicar el evento de historial (CA-099-05).
		case current.status != string(booking.StatusConfirmed):
			return errAppointmentNotConfirmed()
		default:
			if booking.EncodeVersionToken(current.id, current.updatedAt) != input.ExpectedVersionToken {
				return errVersionConflict()
			}
			policy, err := readCancellationPolicy(ctx, q, businessID, current.customerID)
			if err != nil {
				return fmt.Errorf("read cancellation policy: %w", err)
			}
			if err := policy.Evaluate(current.startsAt, input.Now, input.Reason); err != nil {
				return err
			}
			if err := updateAppointmentStatusCancelledByCustomer(ctx, q, businessID, current.id, input.Reason); err != nil {
				return err
			}
			if err := r.appointmentChanged(ctx, q, businessID, current.id); err != nil {
				return err
			}
			if err := insertAppointmentCancelledByCustomerHistory(ctx, q, businessID, current.id, current.customerID, input.Reason); err != nil {
				return err
			}
			if err := r.professionalEventRequired(ctx, q, businessID, current.id, ProfessionalNoticeCancelled); err != nil {
				return err
			}
		}

		body, err := json.Marshal(customerCancellationResponseWire{Status: string(booking.StatusCancelledByCustomer)})
		if err != nil {
			return fmt.Errorf("marshal customer cancellation: %w", err)
		}
		stored := idempotency.StoredResponse{Status: 200, ContentType: "application/json", Body: string(body)}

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
		return booking.CancelAppointmentByCustomerResult{}, err
	}
	return result, nil
}

// completeAppointmentOperation identifica, para el protocolo de
// idempotencia (RN-IDE-01, DEC-043), el comando T4 manual de HU-067 frente
// a cualquier otra operación de booking, mismo criterio que
// cancelAppointmentByProfessionalOperation.
const completeAppointmentOperation idempotency.Operation = "complete_appointment"

// completeAppointmentIdempotencyTTL es la vigencia de una reclamación de
// idempotencia de T4 manual, mismo criterio que las demás operaciones de
// escritura de booking.
const completeAppointmentIdempotencyTTL = 10 * time.Minute

// markAppointmentNoShowOperation identifica el comando T7 de HU-067.
const markAppointmentNoShowOperation idempotency.Operation = "mark_appointment_no_show"

// markAppointmentNoShowIdempotencyTTL es la vigencia de una reclamación de
// idempotencia de T7.
const markAppointmentNoShowIdempotencyTTL = 10 * time.Minute

// updateAppointmentStatusCompleted aplica `completed` sobre la fila YA
// bloqueada por lockAppointmentForReschedule, dentro de la misma
// transacción: mismo criterio que updateAppointmentStatusCancelledByProfessional.
// `completed` sigue ocupando agenda (occupies_schedule ya lo incluye desde
// HU-060), así que este UPDATE tampoco puede violar
// appointment_professional_interval_excl (mismo intervalo, mismo profesional, nunca
// compite por la exclusión).
func updateAppointmentStatusCompleted(
	ctx context.Context,
	q database.Queries,
	businessID, appointmentID string,
) (time.Time, error) {
	var updatedAt time.Time
	err := q.QueryRow(ctx, `
		UPDATE appointment
		   SET status = 'completed', resolved_at = now()
		 WHERE business_id = $1 AND id = $2
		RETURNING updated_at`,
		businessID, appointmentID,
	).Scan(&updatedAt)
	if err != nil {
		return time.Time{}, err
	}
	return updatedAt, nil
}

// updateAppointmentStatusNoShow aplica `no_show` sobre la fila YA bloqueada,
// mismo criterio que updateAppointmentStatusCompleted, y guarda el corte
// (DEC-193): desde ese minuto el resto de la franja queda libre. Solo puede
// liberar agenda, nunca ocuparla, así que no viola la exclusión.
func updateAppointmentStatusNoShow(
	ctx context.Context,
	q database.Queries,
	businessID, appointmentID string,
	cut time.Time,
) (time.Time, error) {
	var updatedAt time.Time
	err := q.QueryRow(ctx, `
		UPDATE appointment
		   SET status = 'no_show', resolved_at = now(), no_show_cut_at = $3
		 WHERE business_id = $1 AND id = $2
		RETURNING updated_at`,
		businessID, appointmentID, cut,
	).Scan(&updatedAt)
	if err != nil {
		return time.Time{}, err
	}
	return updatedAt, nil
}

// insertAppointmentCompletedHistory inserta, dentro de la misma
// transacción, el evento appointment_completed y su único cambio (status:
// confirmed -> completed), mismo criterio de dos INSERT que
// insertAppointmentCancelledByProfessionalHistory.
func insertAppointmentCompletedHistory(
	ctx context.Context,
	q database.Queries,
	businessID, appointmentID string,
	actor booking.Actor,
) error {
	var historyID string
	err := q.QueryRow(ctx, `
		INSERT INTO appointment_history (
			business_id, appointment_id, event_type, actor_type, actor_staff_user_id, actor_customer_id
		) VALUES ($1, $2, 'appointment_completed', $3, $4, $5)
		RETURNING id`,
		businessID, appointmentID, string(actor.Type), actor.StaffUserID, actor.CustomerID,
	).Scan(&historyID)
	if err != nil {
		return err
	}

	_, err = q.Exec(ctx, `
		INSERT INTO appointment_history_change (business_id, history_id, field_name, previous_value, new_value)
		VALUES ($1, $2, 'status', 'confirmed', 'completed')`,
		businessID, historyID,
	)
	return err
}

// insertAppointmentNoShowHistory inserta el evento appointment_no_show,
// mismo criterio que insertAppointmentCompletedHistory.
func insertAppointmentNoShowHistory(
	ctx context.Context,
	q database.Queries,
	businessID, appointmentID string,
	actor booking.Actor,
) error {
	var historyID string
	err := q.QueryRow(ctx, `
		INSERT INTO appointment_history (
			business_id, appointment_id, event_type, actor_type, actor_staff_user_id, actor_customer_id
		) VALUES ($1, $2, 'appointment_no_show', $3, $4, $5)
		RETURNING id`,
		businessID, appointmentID, string(actor.Type), actor.StaffUserID, actor.CustomerID,
	).Scan(&historyID)
	if err != nil {
		return err
	}

	_, err = q.Exec(ctx, `
		INSERT INTO appointment_history_change (business_id, history_id, field_name, previous_value, new_value)
		VALUES ($1, $2, 'status', 'confirmed', 'no_show')`,
		businessID, historyID,
	)
	return err
}

func newClosedAppointment(row currentAppointmentForReschedule) (booking.ClosedAppointment, error) {
	cents, err := parsePriceAmount(row.priceAmountSnapshot)
	if err != nil {
		return booking.ClosedAppointment{}, fmt.Errorf("booking/postgres: price_amount_snapshot ilegible: %w", err)
	}
	return booking.ClosedAppointment{
		ID:                       row.id,
		ProfessionalID:           row.professionalID,
		ServiceID:                row.serviceID,
		CustomerID:               row.customerID,
		AttendeeName:             row.attendeeName,
		StartsAt:                 row.startsAt,
		EndsAt:                   row.endsAt,
		Status:                   booking.Status(row.status),
		Origin:                   booking.Origin(row.origin),
		ServiceNameSnapshot:      row.serviceNameSnapshot,
		DurationMinutesSnapshot:  row.durationMinutesSnapshot,
		PriceAmountCentsSnapshot: cents,
		CurrencySnapshot:         row.currencySnapshot,
		CustomerNote:             row.customerNote,
		VersionToken:             booking.EncodeVersionToken(row.id, row.updatedAt),
		CreatedAt:                row.createdAt,
	}, nil
}

// closedAppointmentResponseWire es la forma exacta que CompleteAppointment y
// MarkNoShow serializan como cuerpo almacenado de idempotencia: debe
// coincidir campo a campo con httpapi.AppointmentClosedResponse (ambas
// rutas comparten la misma forma de respuesta, solo status difiere) para
// que una repetición exacta reproduzca bytes idénticos a los de la
// respuesta original, mismo criterio que cancelAppointmentByProfessionalResponseWire.
type closedAppointmentResponseWire struct {
	ID              string  `json:"id"`
	ProfessionalID  string  `json:"professionalId"`
	ServiceID       string  `json:"serviceId"`
	CustomerID      string  `json:"customerId"`
	AttendeeName    string  `json:"attendeeName"`
	StartsAt        string  `json:"startsAt"`
	EndsAt          string  `json:"endsAt"`
	Status          string  `json:"status"`
	Origin          string  `json:"origin"`
	ServiceName     string  `json:"serviceName"`
	DurationMinutes int     `json:"durationMinutes"`
	PriceAmount     string  `json:"priceAmount"`
	Currency        string  `json:"currency"`
	CustomerNote    *string `json:"customerNote"`
	VersionToken    string  `json:"versionToken"`
	CreatedAt       string  `json:"createdAt"`
}

func newClosedAppointmentResponseWire(a booking.ClosedAppointment) closedAppointmentResponseWire {
	return closedAppointmentResponseWire{
		ID:              a.ID,
		ProfessionalID:  a.ProfessionalID,
		ServiceID:       a.ServiceID,
		CustomerID:      a.CustomerID,
		AttendeeName:    a.AttendeeName,
		StartsAt:        a.StartsAt.Format(time.RFC3339),
		EndsAt:          a.EndsAt.Format(time.RFC3339),
		Status:          string(a.Status),
		Origin:          string(a.Origin),
		ServiceName:     a.ServiceNameSnapshot,
		DurationMinutes: a.DurationMinutesSnapshot,
		PriceAmount:     formatPriceAmount(a.PriceAmountCentsSnapshot),
		Currency:        a.CurrencySnapshot,
		CustomerNote:    a.CustomerNote,
		VersionToken:    a.VersionToken,
		CreatedAt:       a.CreatedAt.Format(time.RFC3339),
	}
}

// CompleteAppointment implementa booking.Repository.CompleteAppointment
// (HU-067, T4 manual): Begin, bloquear la fila, verificar de nuevo con la
// fila ya bloqueada (no-op si ya está `completed`, Validation 422 si sigue
// `confirmed` pero starts_at > input.Now, InvalidState si es cualquier otro
// estado terminal, VersionConflict si el token no coincide mientras sigue
// `confirmed` y ya puede cerrarse), aplicar `completed` + insertar
// `appointment_completed`, y Complete, todo dentro de UNA sola InTenantTx.
// Reutiliza lockAppointmentForReschedule/currentAppointmentForReschedule
// (HU-065/HU-066): misma fila, mismas columnas, ningún motivo para duplicar
// el SELECT ... FOR UPDATE.
func (r *Repository) CompleteAppointment(
	ctx context.Context,
	businessID string,
	input booking.CloseAppointmentInput,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
) (booking.CompleteAppointmentResult, error) {
	shop, err := database.ValidBusinessID(businessID)
	if err != nil {
		return booking.CompleteAppointmentResult{}, fmt.Errorf("booking/postgres: %w", err)
	}

	var result booking.CompleteAppointmentResult

	err = r.db.InTenantTx(ctx, shop, func(ctx context.Context, q database.Queries) error {
		decision, err := r.coord.Begin(ctx, q, shop, key, completeAppointmentOperation, fingerprint, completeAppointmentIdempotencyTTL)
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

		current, found, err := lockAppointmentForReschedule(ctx, q, businessID, input.AppointmentID)
		if err != nil {
			return err
		}
		if !found {
			return errAppointmentNotFound()
		}

		switch {
		case current.status == string(booking.StatusCompleted):
			// CA-067-05: repetir el mismo resultado siempre tiene éxito,
			// sin comparar versionToken y sin duplicar el evento.
		case current.status != string(booking.StatusConfirmed):
			return errAppointmentAlreadyClosed()
		case current.startsAt.After(input.Now):
			// CA-067-03: antes de starts_at la operación es inválida; no
			// se toca la fila ni el historial.
			return errAppointmentNotStarted()
		default:
			if booking.EncodeVersionToken(current.id, current.updatedAt) != input.ExpectedVersionToken {
				return errVersionConflict()
			}
			updatedAt, err := updateAppointmentStatusCompleted(ctx, q, businessID, current.id)
			if err != nil {
				return err
			}
			if err := r.appointmentChanged(ctx, q, businessID, current.id); err != nil {
				return err
			}
			if err := insertAppointmentCompletedHistory(ctx, q, businessID, current.id, input.Actor); err != nil {
				return err
			}
			current.status = string(booking.StatusCompleted)
			current.updatedAt = updatedAt
		}

		final, err := newClosedAppointment(current)
		if err != nil {
			return err
		}

		body, err := json.Marshal(newClosedAppointmentResponseWire(final))
		if err != nil {
			return fmt.Errorf("marshal completed appointment: %w", err)
		}
		stored := idempotency.StoredResponse{
			Status:      200,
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

		result.Appointment = final
		result.Response = stored
		return nil
	})
	if err != nil {
		return booking.CompleteAppointmentResult{}, err
	}
	return result, nil
}

// MarkNoShow implementa booking.Repository.MarkNoShow (HU-067, T7): mismo
// criterio exacto que CompleteAppointment, con `no_show` +
// `appointment_no_show` en vez de `completed` + `appointment_completed`.
func (r *Repository) MarkNoShow(
	ctx context.Context,
	businessID string,
	input booking.CloseAppointmentInput,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
) (booking.MarkNoShowResult, error) {
	shop, err := database.ValidBusinessID(businessID)
	if err != nil {
		return booking.MarkNoShowResult{}, fmt.Errorf("booking/postgres: %w", err)
	}

	var result booking.MarkNoShowResult

	err = r.db.InTenantTx(ctx, shop, func(ctx context.Context, q database.Queries) error {
		decision, err := r.coord.Begin(ctx, q, shop, key, markAppointmentNoShowOperation, fingerprint, markAppointmentNoShowIdempotencyTTL)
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

		current, found, err := lockAppointmentForReschedule(ctx, q, businessID, input.AppointmentID)
		if err != nil {
			return err
		}
		if !found {
			return errAppointmentNotFound()
		}

		switch {
		case current.status == string(booking.StatusNoShow):
			// CA-067-05: repetir el mismo resultado siempre tiene éxito,
			// sin comparar versionToken y sin duplicar el evento.
		case current.status != string(booking.StatusConfirmed):
			return errAppointmentAlreadyClosed()
		case current.startsAt.After(input.Now):
			// CA-067-03: antes de starts_at la operación es inválida; no
			// se toca la fila ni el historial.
			return errAppointmentNotStarted()
		default:
			if booking.EncodeVersionToken(current.id, current.updatedAt) != input.ExpectedVersionToken {
				return errVersionConflict()
			}
			updatedAt, err := updateAppointmentStatusNoShow(ctx, q, businessID, current.id, noShowCut(input.Now))
			if err != nil {
				return err
			}
			if err := r.appointmentChanged(ctx, q, businessID, current.id); err != nil {
				return err
			}
			if err := insertAppointmentNoShowHistory(ctx, q, businessID, current.id, input.Actor); err != nil {
				return err
			}
			current.status = string(booking.StatusNoShow)
			current.updatedAt = updatedAt
		}

		final, err := newClosedAppointment(current)
		if err != nil {
			return err
		}

		body, err := json.Marshal(newClosedAppointmentResponseWire(final))
		if err != nil {
			return fmt.Errorf("marshal no-show appointment: %w", err)
		}
		stored := idempotency.StoredResponse{
			Status:      200,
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

		result.Appointment = final
		result.Response = stored
		return nil
	})
	if err != nil {
		return booking.MarkNoShowResult{}, err
	}
	return result, nil
}

// correctAppointmentStatusOperation identifica, para el protocolo de
// idempotencia (RN-IDE-01, DEC-043), el comando T8 de HU-068 frente a
// cualquier otra operación de booking.
const correctAppointmentStatusOperation idempotency.Operation = "correct_appointment_status"

// correctAppointmentStatusIdempotencyTTL es la vigencia de una reclamación
// de idempotencia de T8, mismo criterio que las demás operaciones de
// escritura de booking.
const correctAppointmentStatusIdempotencyTTL = 10 * time.Minute

// updateAppointmentStatusCorrected aplica el nuevo estado terminal sobre la
// fila YA bloqueada por lockAppointmentForReschedule, dentro de la misma
// transacción (T8, HU-068): a diferencia de updateAppointmentStatusCompleted/
// NoShow/CancelledByProfessional, aquí el estado destino SÍ puede pasar de "no
// ocupa" a "ocupa" agenda (de un terminal cancelado hacia completed/
// no_show), así que la misma restricción de exclusión GiST que protege
// reprogramar (appointment_professional_interval_excl) puede violarse igual que
// en updateAppointmentInterval, con la misma traducción 23P01/40P01 ->
// errScheduleConflict (CA-068-04).
//
// DEC-193: entrar en `no_show` guarda el corte (el minuto de la corrección);
// salir de `no_show` lo borra, así que un `no_show` que pasa a `completed`
// vuelve a ocupar su franja entera. Si otro turno ya tomó el tramo liberado,
// la exclusión lo rechaza con errCorrectionScheduleConflict.
func updateAppointmentStatusCorrected(
	ctx context.Context,
	q database.Queries,
	businessID, appointmentID, newStatus string,
	cut time.Time,
) (time.Time, error) {
	var updatedAt time.Time
	err := q.QueryRow(ctx, `
		UPDATE appointment
		   SET status = $3, resolved_at = now(),
		       no_show_cut_at = CASE WHEN $3 = 'no_show' THEN $4::timestamptz END
		 WHERE business_id = $1 AND id = $2
		RETURNING updated_at`,
		businessID, appointmentID, newStatus, cut,
	).Scan(&updatedAt)
	if err != nil {
		if isConstraintViolation(err, "23P01", appointmentProfessionalIntervalExclConstraint) {
			return time.Time{}, errCorrectionScheduleConflict()
		}
		if isDeadlockDetected(err) {
			// Mismo criterio que updateAppointmentInterval: PostgreSQL puede
			// reportar 40P01 en vez de 23P01 para la transacción perdedora
			// de dos escrituras concurrentes que se disputan el mismo
			// índice GiST.
			return time.Time{}, errCorrectionScheduleConflict()
		}
		return time.Time{}, err
	}
	return updatedAt, nil
}

// insertAppointmentStatusCorrectedHistory inserta, dentro de la misma
// transacción, el evento appointment_status_corrected y su único cambio de
// status (anterior -> nuevo), con el motivo obligatorio en la propia fila
// del evento (columna reason, ya protegida por
// appointment_history_reason_ck) -- mismo patrón de dos INSERT que
// insertAppointmentCompletedHistory, con reason añadido al primero.
func insertAppointmentStatusCorrectedHistory(
	ctx context.Context,
	q database.Queries,
	businessID, appointmentID string,
	actor booking.Actor,
	reason, previousStatus, newStatus string,
) error {
	var historyID string
	err := q.QueryRow(ctx, `
		INSERT INTO appointment_history (
			business_id, appointment_id, event_type, actor_type, actor_staff_user_id, actor_customer_id, reason
		) VALUES ($1, $2, 'appointment_status_corrected', $3, $4, $5, $6)
		RETURNING id`,
		businessID, appointmentID, string(actor.Type), actor.StaffUserID, actor.CustomerID, reason,
	).Scan(&historyID)
	if err != nil {
		return err
	}

	_, err = q.Exec(ctx, `
		INSERT INTO appointment_history_change (business_id, history_id, field_name, previous_value, new_value)
		VALUES ($1, $2, 'status', $3, $4)`,
		businessID, historyID, previousStatus, newStatus,
	)
	return err
}

// newCorrectedAppointment adapta la fila ya bloqueada/actualizada al shape
// de dominio de T8, mismo criterio que newClosedAppointment.
func newCorrectedAppointment(row currentAppointmentForReschedule) (booking.CorrectedAppointment, error) {
	cents, err := parsePriceAmount(row.priceAmountSnapshot)
	if err != nil {
		return booking.CorrectedAppointment{}, fmt.Errorf("booking/postgres: price_amount_snapshot ilegible: %w", err)
	}
	return booking.CorrectedAppointment{
		ID:                       row.id,
		ProfessionalID:           row.professionalID,
		ServiceID:                row.serviceID,
		CustomerID:               row.customerID,
		AttendeeName:             row.attendeeName,
		StartsAt:                 row.startsAt,
		EndsAt:                   row.endsAt,
		Status:                   booking.Status(row.status),
		Origin:                   booking.Origin(row.origin),
		ServiceNameSnapshot:      row.serviceNameSnapshot,
		DurationMinutesSnapshot:  row.durationMinutesSnapshot,
		PriceAmountCentsSnapshot: cents,
		CurrencySnapshot:         row.currencySnapshot,
		CustomerNote:             row.customerNote,
		VersionToken:             booking.EncodeVersionToken(row.id, row.updatedAt),
		CreatedAt:                row.createdAt,
	}, nil
}

// correctedAppointmentResponseWire es la forma exacta que
// CorrectAppointmentStatus serializa como cuerpo almacenado de idempotencia:
// debe coincidir campo a campo con httpapi.AppointmentStatusCorrectedResponse
// para que una repetición exacta reproduzca bytes idénticos a los de la
// respuesta original, mismo criterio que closedAppointmentResponseWire. Sin
// `reason`: el motivo queda en el evento de historial, no en la
// representación vigente de la cita.
type correctedAppointmentResponseWire struct {
	ID              string  `json:"id"`
	ProfessionalID  string  `json:"professionalId"`
	ServiceID       string  `json:"serviceId"`
	CustomerID      string  `json:"customerId"`
	AttendeeName    string  `json:"attendeeName"`
	StartsAt        string  `json:"startsAt"`
	EndsAt          string  `json:"endsAt"`
	Status          string  `json:"status"`
	Origin          string  `json:"origin"`
	ServiceName     string  `json:"serviceName"`
	DurationMinutes int     `json:"durationMinutes"`
	PriceAmount     string  `json:"priceAmount"`
	Currency        string  `json:"currency"`
	CustomerNote    *string `json:"customerNote"`
	VersionToken    string  `json:"versionToken"`
	CreatedAt       string  `json:"createdAt"`
}

func newCorrectedAppointmentResponseWire(a booking.CorrectedAppointment) correctedAppointmentResponseWire {
	return correctedAppointmentResponseWire{
		ID:              a.ID,
		ProfessionalID:  a.ProfessionalID,
		ServiceID:       a.ServiceID,
		CustomerID:      a.CustomerID,
		AttendeeName:    a.AttendeeName,
		StartsAt:        a.StartsAt.Format(time.RFC3339),
		EndsAt:          a.EndsAt.Format(time.RFC3339),
		Status:          string(a.Status),
		Origin:          string(a.Origin),
		ServiceName:     a.ServiceNameSnapshot,
		DurationMinutes: a.DurationMinutesSnapshot,
		PriceAmount:     formatPriceAmount(a.PriceAmountCentsSnapshot),
		Currency:        a.CurrencySnapshot,
		CustomerNote:    a.CustomerNote,
		VersionToken:    a.VersionToken,
		CreatedAt:       a.CreatedAt.Format(time.RFC3339),
	}
}

// CorrectAppointmentStatus implementa booking.Repository.CorrectAppointmentStatus
// (HU-068, T8): Begin, bloquear la fila, verificar de nuevo con la fila ya
// bloqueada (InvalidState si sigue `confirmed`, no-op si ya está en el
// estado destino, Validation/422 vía errAppointmentNotStarted si el destino
// ocupa agenda y starts_at todavía no pasó, VersionConflict si el token no
// coincide en cualquier otro caso), aplicar el nuevo estado terminal +
// insertar `appointment_status_corrected` con el motivo, y Complete, todo
// dentro de UNA sola InTenantTx. Reutiliza lockAppointmentForReschedule
// (HU-065/066/067): misma fila, mismas columnas, ningún motivo para
// duplicar el SELECT ... FOR UPDATE.
func (r *Repository) CorrectAppointmentStatus(
	ctx context.Context,
	businessID string,
	input booking.CorrectAppointmentStatusInput,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
) (booking.CorrectAppointmentStatusResult, error) {
	shop, err := database.ValidBusinessID(businessID)
	if err != nil {
		return booking.CorrectAppointmentStatusResult{}, fmt.Errorf("booking/postgres: %w", err)
	}

	var result booking.CorrectAppointmentStatusResult

	err = r.db.InTenantTx(ctx, shop, func(ctx context.Context, q database.Queries) error {
		decision, err := r.coord.Begin(ctx, q, shop, key, correctAppointmentStatusOperation, fingerprint, correctAppointmentStatusIdempotencyTTL)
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

		current, found, err := lockAppointmentForReschedule(ctx, q, businessID, input.AppointmentID)
		if err != nil {
			return err
		}
		if !found {
			return errAppointmentNotFound()
		}

		destination := string(input.DestinationStatus)
		previousStatus := current.status

		switch {
		case current.status == string(booking.StatusConfirmed):
			// CA-068-01: T8 solo corrige un resultado YA terminal; un turno
			// que sigue `confirmed` no tiene nada que corregir todavía.
			return errAppointmentNotTerminal()
		case current.status == destination:
			// CA-068-02: repetir la corrección hacia el MISMO estado
			// vigente siempre tiene éxito, sin comparar versionToken y sin
			// duplicar el evento.
		case !booking.Status(current.status).OccupiesSchedule() &&
			input.DestinationStatus.OccupiesSchedule() &&
			current.startsAt.After(input.Now):
			// CA-068-04: de un estado cancelado hacia completed/no_show,
			// starts_at ya debe haber pasado -- misma frontera que T4/T7.
			return errAppointmentNotStarted()
		default:
			if booking.EncodeVersionToken(current.id, current.updatedAt) != input.ExpectedVersionToken {
				return errVersionConflict()
			}
			updatedAt, err := updateAppointmentStatusCorrected(ctx, q, businessID, current.id, destination, noShowCut(input.Now))
			if err != nil {
				return err
			}
			if err := r.appointmentChanged(ctx, q, businessID, current.id); err != nil {
				return err
			}
			if err := insertAppointmentStatusCorrectedHistory(
				ctx, q, businessID, current.id, input.Actor, input.Reason, previousStatus, destination,
			); err != nil {
				return err
			}
			current.status = destination
			current.updatedAt = updatedAt
		}

		final, err := newCorrectedAppointment(current)
		if err != nil {
			return err
		}

		body, err := json.Marshal(newCorrectedAppointmentResponseWire(final))
		if err != nil {
			return fmt.Errorf("marshal corrected appointment: %w", err)
		}
		stored := idempotency.StoredResponse{
			Status:      200,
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

		result.Appointment = final
		result.Response = stored
		return nil
	})
	if err != nil {
		return booking.CorrectAppointmentStatusResult{}, err
	}
	return result, nil
}
