package publicbooking

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/clock"
	"nava-agenda/internal/platform/idempotency"
)

// MaxAlternatives acota las franjas alternativas que RN-CON-05/DEC-090
// devuelven cuando el cliente pierde la carrera de confirmación: "hasta 3",
// aplicado literalmente, sin reinterpretar.
const MaxAlternatives = 3

// accessTokenBytes es la entropía cruda del token de acceso al turno antes
// de codificar: 32 bytes (256 bits, DEC-089), mismo criterio que
// auth.CryptoTokenGenerator (token opaco de sesión).
const accessTokenBytes = 32

// accessTokenValidity es la vigencia fija del token de acceso desde su
// emisión (DEC-089, resuelve DP-PUB-05): 90 días, sin rotación.
const accessTokenValidity = 90 * 24 * time.Hour

// ConfirmPublicAppointmentInput es la entrada cruda (ya decodificada del
// JSON, todavía sin normalizar) del caso de uso de HU-097: slug/serviceId/
// professionalId llegan de la ruta -no confiados, revalidados de nuevo aquí
// exactamente como HU-094/HU-096 ya exigían-, startsAtRaw es el instante
// absoluto ISO 8601 que el cliente eligió de entre los `slots` de HU-094
// (nunca una hora civil: a diferencia de la creación manual, el público
// siempre parte de un inicio ya resuelto), e Identity son los datos de
// HU-096 sin normalizar todavía (CustomerIdentityInput, identity.go).
type ConfirmPublicAppointmentInput struct {
	Slug           string
	ServiceID      string
	ProfessionalID string
	StartsAtRaw    string
	Identity       CustomerIdentityInput
	// HomeService es nil para un turno en el local (DEC-131, HU-103); con valor,
	// la dirección elegida con el autocompletado. Se revalida contra el
	// interruptor del negocio en el momento de confirmar (CA-103-05).
	HomeService *HomeServiceInput
	// Nexos es nil para la reserva pública; con valor, la cita la crea Nava Nexos
	// en nombre del cliente (contacto con al menos un dato, origen nexos, clave 24 h).
	Nexos *NexosRequest
}

// NexosRequest son los datos propios de una cita creada por Nava Nexos.
type NexosRequest struct {
	// NotifyEmail pide el correo de confirmación. Sin correo del cliente es un 422.
	NotifyEmail bool
	// PhoneVerified dice que el canal comprobó que el teléfono es de quien escribe
	// (el remitente de WhatsApp). Solo entonces la cita se une a la ficha de ese
	// teléfono (DEC-206). Sin teléfono es un 422.
	PhoneVerified bool
	// Home es nil para un turno en el local (#915).
	Home *NexosHomeRequest
}

// errNexosVerifiedWithoutPhone es el 422 de declarar verificado un teléfono que no llegó.
func errNexosVerifiedWithoutPhone() error {
	return apperr.Validation("customer.phoneVerified necesita customer.phone")
}

// errNexosEmailNotifyWithoutEmail es el 422 de pedir aviso por correo sin dar el correo.
func errNexosEmailNotifyWithoutEmail() error {
	return apperr.Validation("notify.email pide un correo y el cliente no dio ninguno")
}

// BookingWindowError es el 422 de política: la hora pedida cae fuera de lo que el
// negocio admite reservar. Code es estable para que Nexos decida qué decirle al
// cliente sin leer texto: PolicyAdvance (antelación mínima) o PolicyOther.
type BookingWindowError struct {
	Cause error
	Code  string
}

const (
	PolicyAdvance = "antelacion"
	PolicyOther   = "otro"
)

func (e *BookingWindowError) Error() string { return e.Cause.Error() }
func (e *BookingWindowError) Unwrap() error { return e.Cause }

// ConfirmResult es el desenlace de un intento de confirmación pública
// idempotente (RN-IDE-01, DEC-043), mismo criterio que
// booking.CreateManualResult: Decision.Outcome distingue Proceed/Replay/
// cualquier otro desenlace que Decision.AsError() ya traduce. Response ya
// trae, byte a byte, el cuerpo público completo -incluido el token de
// acceso en claro (DEC-089)- que httpapi reenvía sin volver a construirlo.
type ConfirmResult struct {
	Decision idempotency.Decision
	Response idempotency.StoredResponse
	// ManageURL es el enlace de gestión del turno recién creado (solo Nexos). Va únicamente
	// en la primera respuesta y no se persiste: lleva el token en claro. En un replay queda
	// vacío; el cliente ya lo tiene en el correo de confirmación.
	ManageURL string
}

// AlternativeSlot es una franja alternativa ya calculada (RN-CON-05,
// DEC-090): el mismo instante absoluto que AvailabilitySlot, expuesto como
// tipo propio para que ScheduleConflictError no dependa de un tipo pensado
// para HU-094.
type AlternativeSlot struct {
	StartsAt time.Time
}

// ScheduleConflictError es el desenlace de RN-CON-05/DEC-090: la franja
// elegida ya no está disponible (perdió la carrera de exclusión de
// PostgreSQL, o la revalidación de servidor la descartó antes de intentar
// persistir, CA-097-02) y el servidor ya calculó hasta MaxAlternatives
// franjas cronológicamente cercanas con el mismo profesional y servicio. Cause
// es el *apperr.Error (Kind apperr.KindScheduleConflict) que
// httpserver.Translate ya sabe traducir a la parte segura y común del
// Problem 409; httpapi extiende esa respuesta con Alternatives (RFC 9457,
// extensión abierta) al escribirla.
type ScheduleConflictError struct {
	Cause        error
	Alternatives []AlternativeSlot
}

func (e *ScheduleConflictError) Error() string { return e.Cause.Error() }
func (e *ScheduleConflictError) Unwrap() error { return e.Cause }

func errScheduleConflict() error {
	return apperr.ScheduleConflict("la franja elegida ya no está disponible")
}

// errAppointmentResourceNotAvailable cubre CA-097-02: negocio no publicable
// (mismo criterio que errBusinessNotPublic), o serviceId/professionalId sin
// forma de UUID, ajeno, inexistente, inactivo o sin asignación vigente. Se
// unifica en un único 404 uniforme, sin distinguir la causa, exactamente
// como CA-090-02/CA-092-03: a diferencia de la disponibilidad de solo
// lectura (donde esa misma causa produce una lista vacía), una operación de
// escritura no tiene un "vacío" que devolver, así que el 404 uniforme es la
// respuesta equivalente.
func errAppointmentResourceNotAvailable() error {
	return apperr.NotFound("no existe un servicio activo asignado a ese profesional en ese negocio público")
}

func errStartsAtInvalid() error {
	return apperr.Invalid("startsAt debe ser un instante absoluto ISO 8601 válido")
}

// ConfirmationService implementa T1 pública (HU-097, prompt
// PROMPT-HU-097-v1): revalida todo contra PostgreSQL real -negocio,
// servicio/asignación, jornada, bloqueo, política de reserva y franja-,
// decide la reconciliación de cliente de DEC-085, emite el token de acceso
// de DEC-089 y persiste todo en una sola transacción atómica a través de
// PublicAppointmentPort. Colabora con booking exclusivamente mediante ese
// puerto pequeño (CA-002-06): nunca importa booking.
type ConfirmationService struct {
	profiles         Repository
	availabilityRepo AvailabilityRepository
	availability     *AvailabilityService
	assignments      ServiceAssignmentPort
	customers        CustomerRepository
	appointments     PublicAppointmentPort
	email            ConfirmationEmailPort
	clock            clock.Clock
	webBaseURL       string
	nexos            NexosAppointmentPort
	addressTokens    *AddressTokens
}

// WithNexos habilita el canal de Nava Nexos con su puerto de persistencia. Sin él,
// ConfirmAppointment rechaza una solicitud de Nexos (nunca cae a la reserva pública).
func (s *ConfirmationService) WithNexos(port NexosAppointmentPort) *ConfirmationService {
	s.nexos = port
	return s
}

// WithAddressTokens permite abrir el addressToken de un domicilio de Nexos (#915).
func (s *ConfirmationService) WithAddressTokens(tokens *AddressTokens) *ConfirmationService {
	s.addressTokens = tokens
	return s
}

// NewConfirmationService construye el caso de uso. profiles resuelve el
// perfil público por slug (mismo Repository que Service, HU-090: necesario
// aquí solo para BusinessProfile.Name, el resumen/correo de confirmación
// lo necesita); availabilityRepo resuelve el identificador interno del
// negocio (mismo AvailabilityRepository que AvailabilityService, HU-094).
// webBaseURL es el origen del frontend público (config.Config.
// PublicWebBaseURL, DEC-089/DEC-091); una cadena vacía es válida (el
// correo se envía sin enlace clicable, nunca bloquea la confirmación).
func NewConfirmationService(
	profiles Repository,
	availabilityRepo AvailabilityRepository,
	availability *AvailabilityService,
	assignments ServiceAssignmentPort,
	customers CustomerRepository,
	appointments PublicAppointmentPort,
	email ConfirmationEmailPort,
	clk clock.Clock,
	webBaseURL string,
) *ConfirmationService {
	return &ConfirmationService{
		profiles:         profiles,
		availabilityRepo: availabilityRepo,
		availability:     availability,
		assignments:      assignments,
		customers:        customers,
		appointments:     appointments,
		email:            email,
		clock:            clk,
		webBaseURL:       strings.TrimRight(webBaseURL, "/"),
	}
}

// ConfirmAppointment ejecuta el caso de uso completo. Un error de envío del
// correo de confirmación (DEC-091) NUNCA revierte ni oculta un
// ConfirmResult ya exitoso: se devuelve junto al resultado para que
// httpapi lo registre sin destinatario, código ni token (RN-DAT-02), mismo
// criterio que auth.RecoveryService.Request frente a RecoveryCodeSender.
func (s *ConfirmationService) ConfirmAppointment(
	ctx context.Context,
	in ConfirmPublicAppointmentInput,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
) (result ConfirmResult, emailErr error, err error) {
	if err := ctx.Err(); err != nil {
		return ConfirmResult{}, nil, apperr.Internal(fmt.Errorf("publicbooking: contexto cancelado antes de confirmar: %w", err))
	}

	slug := strings.TrimSpace(in.Slug)
	if slug == "" || len(slug) > MaxSlugLength {
		return ConfirmResult{}, nil, errBusinessNotPublic()
	}
	if !LooksLikePublicServiceID(in.ServiceID) || !LooksLikePublicProfessionalID(in.ProfessionalID) {
		return ConfirmResult{}, nil, errAppointmentResourceNotAvailable()
	}

	profile, found, err := s.profiles.ResolveBySlug(ctx, slug)
	if err != nil {
		return ConfirmResult{}, nil, apperr.Internal(fmt.Errorf("publicbooking: resolver perfil de negocio para confirmar: %w", err))
	}
	if !found {
		return ConfirmResult{}, nil, errBusinessNotPublic()
	}

	businessID, found, err := s.availabilityRepo.ResolveBusinessID(ctx, slug)
	if err != nil {
		return ConfirmResult{}, nil, apperr.Internal(fmt.Errorf("publicbooking: resolver negocio para confirmar: %w", err))
	}
	if !found {
		return ConfirmResult{}, nil, errBusinessNotPublic()
	}

	serviceName, durationMinutes, priceCents, currency, assigned, err := s.assignments.ActiveAssignedService(ctx, businessID, in.ProfessionalID, in.ServiceID)
	if err != nil {
		return ConfirmResult{}, nil, apperr.Internal(fmt.Errorf("publicbooking: verificar asignación para confirmar: %w", err))
	}
	if !assigned || durationMinutes <= 0 {
		return ConfirmResult{}, nil, errAppointmentResourceNotAvailable()
	}

	startsAt, err := time.Parse(time.RFC3339, strings.TrimSpace(in.StartsAtRaw))
	if err != nil {
		return ConfirmResult{}, nil, errStartsAtInvalid()
	}
	startsAt = startsAt.UTC()
	endsAt := startsAt.Add(time.Duration(durationMinutes) * time.Minute)

	var identity CustomerIdentity
	if in.Nexos != nil {
		if s.nexos == nil {
			return ConfirmResult{}, nil, apperr.Internal(fmt.Errorf("publicbooking: el canal de Nexos no está configurado"))
		}
		identity, err = NormalizeNexosCustomerIdentity(in.Identity)
		if err == nil && in.Nexos.PhoneVerified && identity.Phone == "" {
			err = errNexosVerifiedWithoutPhone()
		}
		if err == nil && in.Nexos.NotifyEmail && identity.Email == "" {
			err = errNexosEmailNotifyWithoutEmail()
		}
	} else {
		identity, err = NormalizeAndValidateCustomerIdentity(in.Identity)
	}
	if err != nil {
		return ConfirmResult{}, nil, err
	}

	// CA-103-05: se revalida contra el estado actual del negocio, no contra lo
	// que el cliente vio al elegir; si lo apagaron entre ambos momentos, 422 sin
	// crear el turno.
	var home *HomeService
	if in.HomeService != nil {
		if !profile.OffersHomeService {
			return ConfirmResult{}, nil, errHomeServiceNotOffered()
		}
		normalized, err := NormalizeHomeService(*in.HomeService)
		if err != nil {
			return ConfirmResult{}, nil, err
		}
		home = &normalized
	}
	if in.Nexos != nil && in.Nexos.Home != nil {
		var resolved HomeService
		homeErr := errNexosHomeNotOffered()
		if profile.OffersHomeService {
			resolved, homeErr = s.resolveNexosHome(businessID, in.Nexos)
		}
		if homeErr != nil {
			// Un reintento de una cita ya creada responde con ella aunque el token
			// haya vencido o el negocio haya apagado el domicilio desde entonces.
			replay, stored, replayErr := s.replay(ctx, in, businessID, key, fingerprint)
			if replayErr == nil && replay.Outcome == idempotency.OutcomeReplay {
				return ConfirmResult{Decision: replay, Response: stored}, nil, nil
			}
			return ConfirmResult{}, nil, homeErr
		}
		home = &resolved
	}

	starts, timezone, _, err := s.availability.computeAvailableStarts(ctx, businessID, in.ProfessionalID, durationMinutes)
	if err != nil {
		return ConfirmResult{}, nil, err
	}
	loc, locErr := time.LoadLocation(timezone)
	if locErr != nil {
		return ConfirmResult{}, nil, apperr.Internal(fmt.Errorf("publicbooking: zona horaria irresoluble para confirmar: %w", locErr))
	}

	if in.Nexos != nil {
		if windowErr := s.availability.bookingWindowViolation(ctx, businessID, in.ProfessionalID, startsAt); windowErr != nil {
			// Una clave que ya completó esta cita responde con la original aunque la
			// hora ya no esté dentro de la ventana (reintento tras un éxito perdido).
			replay, stored, replayErr := s.replay(ctx, in, businessID, key, fingerprint)
			if replayErr == nil && replay.Outcome == idempotency.OutcomeReplay {
				return ConfirmResult{Decision: replay, Response: stored}, nil, nil
			}
			return ConfirmResult{}, nil, windowErr
		}
	}

	if !containsInstant(starts, startsAt) {
		// Tras un éxito cuya respuesta se perdió, la franja ya es de esta misma
		// solicitud y deja de figurar disponible: antes de declarar el conflicto
		// se consulta la idempotencia para reproducir el resultado original
		// (RN-IDE-01, CA-097-04). Solo ocurre en el camino del conflicto, así que
		// la reserva normal no paga la consulta.
		replay, stored, replayErr := s.replay(ctx, in, businessID, key, fingerprint)
		if replayErr != nil {
			return ConfirmResult{}, nil, replayErr
		}
		switch replay.Outcome {
		case idempotency.OutcomeReplay:
			return ConfirmResult{Decision: replay, Response: stored}, nil, nil
		case idempotency.OutcomeProceed:
			// Clave libre: el conflicto de franja es real.
		default:
			return ConfirmResult{}, nil, replay.AsError()
		}
		return ConfirmResult{}, nil, &ScheduleConflictError{
			Cause:        errScheduleConflict(),
			Alternatives: computeAlternatives(starts, startsAt, loc),
		}
	}

	reconciliation, err := s.reconcileCustomer(ctx, businessID, in.Nexos, identity)
	if err != nil {
		return ConfirmResult{}, nil, apperr.Internal(fmt.Errorf("publicbooking: buscar coincidencias de cliente para confirmar: %w", err))
	}

	tokenPlain, tokenHash, err := generateAccessToken()
	if err != nil {
		return ConfirmResult{}, nil, apperr.Internal(fmt.Errorf("publicbooking: generar token de acceso: %w", err))
	}
	issuedAt := s.clock.Now()
	expiresAt := issuedAt.Add(accessTokenValidity)

	var customerNote *string
	if identity.Note != nil {
		note := *identity.Note
		customerNote = &note
	}

	var (
		decision idempotency.Decision
		stored   idempotency.StoredResponse
	)
	if in.Nexos != nil {
		professionalName := s.professionalName(ctx, slug, in.ServiceID, in.ProfessionalID)
		decision, stored, err = s.nexos.CreateNexosAppointment(
			ctx,
			businessID, profile.Name, timezone,
			in.ProfessionalID, in.ServiceID,
			startsAt, endsAt,
			identity.AttendeeName,
			serviceName, durationMinutes, priceCents, currency,
			customerNote,
			homeAddressOf(home), homeLatitudeOf(home), homeLongitudeOf(home),
			reconciliation.ReuseCustomerID,
			identity.FullName, identity.Phone, identity.Email,
			in.Nexos.PhoneVerified,
			tokenPlain, tokenHash,
			issuedAt, expiresAt,
			professionalName,
			key, fingerprint,
		)
	} else {
		decision, stored, err = s.appointments.CreatePublicAppointment(
			ctx,
			businessID, profile.Name, timezone,
			in.ProfessionalID, in.ServiceID,
			startsAt, endsAt,
			identity.AttendeeName,
			serviceName, durationMinutes, priceCents, currency,
			customerNote,
			homeAddressOf(home), homeLatitudeOf(home), homeLongitudeOf(home),
			reconciliation.ReuseCustomerID,
			identity.FullName, identity.Phone, identity.Email,
			tokenPlain, tokenHash,
			issuedAt, expiresAt,
			key, fingerprint,
		)
	}
	if err != nil {
		if appErr, ok := apperr.As(err); ok && appErr.Kind == apperr.KindScheduleConflict {
			// La revalidación de arriba pasó, pero la restricción de
			// exclusión de PostgreSQL (RN-CON-03) rechazó la franja: otra
			// confirmación ganó la carrera en el instante exacto entre esa
			// lectura y este INSERT. Recalcula alternativas con una lectura
			// fresca -la anterior ya está obsoleta- antes de responder
			// (RN-CON-05, DEC-090).
			freshStarts, freshTimezone, _, freshErr := s.availability.computeAvailableStarts(ctx, businessID, in.ProfessionalID, durationMinutes)
			if freshErr != nil {
				return ConfirmResult{}, nil, freshErr
			}
			freshLoc, freshLocErr := time.LoadLocation(freshTimezone)
			if freshLocErr != nil {
				return ConfirmResult{}, nil, apperr.Internal(fmt.Errorf("publicbooking: zona horaria irresoluble tras conflicto: %w", freshLocErr))
			}
			return ConfirmResult{}, nil, &ScheduleConflictError{
				Cause:        err,
				Alternatives: computeAlternatives(freshStarts, startsAt, freshLoc),
			}
		}
		return ConfirmResult{}, nil, err
	}

	result = ConfirmResult{Decision: decision, Response: stored}
	if in.Nexos != nil && decision.Outcome == idempotency.OutcomeProceed {
		result.ManageURL = s.manageLink(tokenPlain)
	}

	// En Nexos el correo solo sale si se pidió (notify.email) y hay a dónde enviarlo.
	sendEmail := in.Nexos == nil || (in.Nexos.NotifyEmail && identity.Email != "")
	if decision.Outcome == idempotency.OutcomeProceed && sendEmail {
		emailErr = s.sendConfirmationEmail(ctx, slug, in, identity, profile, serviceName, durationMinutes, home, startsAt, loc, tokenPlain)
	}
	return result, emailErr, nil
}

// reconcileCustomer decide qué ficha usa la cita. La reserva pública busca por
// teléfono o correo (DEC-085). Nexos solo busca por un teléfono verificado: un dato
// tecleado en un chat no puede colgar una cita en la ficha de otra persona (DEC-206).
func (s *ConfirmationService) reconcileCustomer(
	ctx context.Context,
	businessID string,
	nexos *NexosRequest,
	identity CustomerIdentity,
) (CustomerReconciliation, error) {
	phone, email := identity.Phone, identity.Email
	if nexos != nil {
		if !nexos.PhoneVerified {
			return CustomerReconciliation{}, nil
		}
		email = ""
	}
	phoneMatchID, emailMatchID, err := s.customers.FindCustomerMatches(ctx, businessID, phone, email)
	if err != nil {
		return CustomerReconciliation{}, err
	}
	return ReconcilePublicCustomer(phoneMatchID, emailMatchID), nil
}

// replay consulta, sin efectos, si key ya completó esta cita, por el canal que
// corresponda (reserva pública o Nexos).
func (s *ConfirmationService) replay(
	ctx context.Context,
	in ConfirmPublicAppointmentInput,
	businessID string,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
) (idempotency.Decision, idempotency.StoredResponse, error) {
	if in.Nexos != nil {
		return s.nexos.ReplayNexosAppointment(ctx, businessID, key, fingerprint)
	}
	return s.appointments.ReplayPublicAppointment(ctx, businessID, key, fingerprint)
}

// manageLink es el enlace con el que el cliente cancela o cambia su turno (el mismo
// acceso por token que el correo de confirmación); vacío si no se conoce la web.
func (s *ConfirmationService) manageLink(tokenPlain string) string {
	if s.webBaseURL == "" {
		return ""
	}
	return s.webBaseURL + "/mi-turno/" + tokenPlain
}

func containsInstant(starts []time.Time, target time.Time) bool {
	for _, t := range starts {
		if t.Equal(target) {
			return true
		}
	}
	return false
}

// computeAlternatives aplica DEC-090 literalmente: hasta MaxAlternatives
// franjas del MISMO día civil (en loc) más cercanas cronológicamente a
// target (antes o después); si ese día ya no tiene ninguna, salta al primer
// inicio del siguiente día civil con franjas.
func computeAlternatives(starts []time.Time, target time.Time, loc *time.Location) []AlternativeSlot {
	targetDay := target.In(loc).Format("2006-01-02")

	var sameDay []time.Time
	for _, t := range starts {
		if t.Equal(target) {
			continue
		}
		if t.In(loc).Format("2006-01-02") == targetDay {
			sameDay = append(sameDay, t)
		}
	}

	if len(sameDay) > 0 {
		sort.Slice(sameDay, func(i, j int) bool {
			di, dj := durationAbs(sameDay[i].Sub(target)), durationAbs(sameDay[j].Sub(target))
			if di != dj {
				return di < dj
			}
			return sameDay[i].Before(sameDay[j])
		})
		if len(sameDay) > MaxAlternatives {
			sameDay = sameDay[:MaxAlternatives]
		}
		alternatives := make([]AlternativeSlot, 0, len(sameDay))
		for _, t := range sameDay {
			alternatives = append(alternatives, AlternativeSlot{StartsAt: t})
		}
		return alternatives
	}

	var next time.Time
	found := false
	for _, t := range starts {
		day := t.In(loc).Format("2006-01-02")
		if day <= targetDay {
			continue
		}
		if !found || t.Before(next) {
			next = t
			found = true
		}
	}
	if !found {
		return nil
	}
	return []AlternativeSlot{{StartsAt: next}}
}

func durationAbs(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// generateAccessToken produce el par (valor en claro, hash) del token de
// acceso al turno (DEC-089): 32 bytes de crypto/rand codificados en
// base64.RawURLEncoding (apto para viajar como segmento de URL, mismo
// criterio que auth.CryptoTokenGenerator) y SHA-256 hexadecimal minúsculo
// del valor en claro, exactamente la forma que
// appointment_access_token_token_hash_ck exige.
func generateAccessToken() (plain, hash string, err error) {
	buf := make([]byte, accessTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("generar entropía del token: %w", err)
	}
	plain = base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(plain))
	hash = hex.EncodeToString(sum[:])
	return plain, hash, nil
}

// sendConfirmationEmail construye el enlace de acceso (cadena vacía cuando
// webBaseURL no está configurado, DEC-091) y delega en ConfirmationEmailPort.
// Nunca se llama para OutcomeReplay: el correo original ya se envió (o falló
// y quedó registrado) la primera vez; reenviarlo en cada repetición
// idempotente violaría "un único intento" (DEC-091).
//
// El lugar es el domicilio del cliente cuando el turno es a domicilio y, si no,
// la dirección del local cuando el negocio la muestra (DEC-130).
func (s *ConfirmationService) sendConfirmationEmail(
	ctx context.Context,
	slug string,
	in ConfirmPublicAppointmentInput,
	identity CustomerIdentity,
	profile BusinessProfile,
	serviceName string,
	durationMinutes int,
	home *HomeService,
	startsAt time.Time,
	loc *time.Location,
	tokenPlain string,
) error {
	link := s.manageLink(tokenPlain)
	address, atHome := "", false
	switch {
	case home != nil:
		address, atHome = home.Address, true
	case profile.Location != nil:
		address = profile.Location.Address
	}
	// El logo del correo (DEC-195): su ruta pública versionada; la absoluta la arma el adaptador.
	logoPath := ""
	if profile.LogoUpdatedAt != nil {
		logoPath = "/api/v1/public/businesses/" + slug + "/logo?v=" + url.QueryEscape(profile.LogoUpdatedAt.UTC().Format(time.RFC3339Nano))
	}
	return s.email.SendConfirmation(ctx, identity.Email, profile.Name, profile.BrandAccent, logoPath, serviceName,
		s.professionalName(ctx, slug, in.ServiceID, in.ProfessionalID), identity.AttendeeName,
		startsAt.In(loc), durationMinutes, address, atHome, link)
}

// professionalName lee el nombre de quien atiende con la misma lista pública que
// ya mostró la reserva. El turno ya quedó guardado: si la lectura falla, el
// correo sale sin esa fila en lugar de no salir.
func (s *ConfirmationService) professionalName(ctx context.Context, slug, serviceID, professionalID string) string {
	list, found, err := s.profiles.ListPublicProfessionals(ctx, slug, serviceID)
	if err != nil || !found {
		return ""
	}
	for _, p := range list.Items {
		if p.ID == professionalID {
			return p.FullName
		}
	}
	return ""
}

func homeAddressOf(h *HomeService) *string {
	if h == nil {
		return nil
	}
	return &h.Address
}

func homeLatitudeOf(h *HomeService) *float64 {
	if h == nil {
		return nil
	}
	return &h.Latitude
}

func homeLongitudeOf(h *HomeService) *float64 {
	if h == nil {
		return nil
	}
	return &h.Longitude
}

// ProfessionalDisplayName es el nombre de quien atiende, para armar las alternativas
// de un conflicto de franja de Nexos; vacío si no se pudo leer.
func (s *ConfirmationService) ProfessionalDisplayName(ctx context.Context, slug, serviceID, professionalID string) string {
	return s.professionalName(ctx, slug, serviceID, professionalID)
}
