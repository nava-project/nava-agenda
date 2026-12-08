// Pruebas del caso de uso EN AISLAMIENTO, sin PostgreSQL real: cubren
// revalidación de recursos, membresía de la franja elegida contra el
// cálculo compartido de HU-094, la traducción a ScheduleConflictError con
// alternativas (RN-CON-05/DEC-090), la generación del token y el
// comportamiento no bloqueante del correo de confirmación (DEC-091). La
// persistencia atómica real (customer/appointment/appointment_history/
// appointment_access_token, la carrera de exclusión de PostgreSQL) se
// prueba contra PostgreSQL real en
// internal/modules/booking/postgres/public_repository_test.go.
package publicbooking_test

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"nava-agenda/internal/modules/publicbooking"
	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/idempotency"
)

type fakeCustomerRepository struct {
	phoneMatchID, emailMatchID   *string
	err                          error
	searchedPhone, searchedEmail string
}

func (f *fakeCustomerRepository) FindCustomerMatches(_ context.Context, _, phone, email string) (*string, *string, error) {
	f.searchedPhone, f.searchedEmail = phone, email
	return f.phoneMatchID, f.emailMatchID, f.err
}

type capturedAppointmentCall struct {
	businessID, businessName, timezone             string
	professionalID, serviceID                      string
	startsAt, endsAt                               time.Time
	attendeeName, serviceName                      string
	durationMinutes                                int
	priceAmountCents                               int64
	currency                                       string
	customerNote                                   *string
	homeAddress                                    *string
	homeLatitude, homeLongitude                    *float64
	customerExistingID                             *string
	customerFullName, customerPhone, customerEmail string
	tokenPlain, tokenHash                          string
	tokenIssuedAt, tokenExpiresAt                  time.Time
}

type fakePublicAppointmentPort struct {
	decision idempotency.Decision
	stored   idempotency.StoredResponse
	err      error
	captured *capturedAppointmentCall
	// replay y replayStored responden al sondeo de idempotencia previo al
	// conflicto de franja; el valor cero es OutcomeProceed (clave libre).
	replay       idempotency.Decision
	replayStored idempotency.StoredResponse
	replayCalls  int
}

func (f *fakePublicAppointmentPort) ReplayPublicAppointment(
	context.Context, string, idempotency.Key, idempotency.Fingerprint,
) (idempotency.Decision, idempotency.StoredResponse, error) {
	f.replayCalls++
	return f.replay, f.replayStored, nil
}

func (f *fakePublicAppointmentPort) CreatePublicAppointment(
	_ context.Context,
	businessID, businessName, timezone string,
	professionalID, serviceID string,
	startsAt, endsAt time.Time,
	attendeeName string,
	serviceName string,
	durationMinutes int,
	priceAmountCents int64,
	currency string,
	customerNote *string,
	homeAddress *string, homeLatitude, homeLongitude *float64,
	customerExistingID *string,
	customerFullName, customerPhone, customerEmail string,
	tokenPlain, tokenHash string,
	tokenIssuedAt, tokenExpiresAt time.Time,
	_ idempotency.Key,
	_ idempotency.Fingerprint,
) (idempotency.Decision, idempotency.StoredResponse, error) {
	if f.captured != nil {
		*f.captured = capturedAppointmentCall{
			businessID: businessID, businessName: businessName, timezone: timezone,
			professionalID: professionalID, serviceID: serviceID,
			startsAt: startsAt, endsAt: endsAt,
			attendeeName: attendeeName, serviceName: serviceName,
			durationMinutes: durationMinutes, priceAmountCents: priceAmountCents, currency: currency,
			customerNote: customerNote,
			homeAddress:  homeAddress, homeLatitude: homeLatitude, homeLongitude: homeLongitude,
			customerExistingID: customerExistingID,
			customerFullName:   customerFullName, customerPhone: customerPhone, customerEmail: customerEmail,
			tokenPlain: tokenPlain, tokenHash: tokenHash,
			tokenIssuedAt: tokenIssuedAt, tokenExpiresAt: tokenExpiresAt,
		}
	}
	if f.err != nil {
		return idempotency.Decision{}, idempotency.StoredResponse{}, f.err
	}
	return f.decision, f.stored, nil
}

type confirmationEmailCall struct {
	email, businessName, serviceName, professionalName, attendeeName string
	startsAt                                                         time.Time
	durationMinutes                                                  int
	address                                                          string
	atHome                                                           bool
	accessLink                                                       string
}

type fakeConfirmationEmailPort struct {
	err   error
	calls []confirmationEmailCall
}

func (f *fakeConfirmationEmailPort) SendConfirmation(
	_ context.Context,
	email, businessName, _, _, serviceName, professionalName, attendeeName string,
	startsAt time.Time, durationMinutes int,
	address string, atHome bool,
	accessLink string,
) error {
	f.calls = append(f.calls, confirmationEmailCall{email, businessName, serviceName, professionalName, attendeeName,
		startsAt, durationMinutes, address, atHome, accessLink})
	return f.err
}

const (
	confirmSlug           = "barberia-confirmacion"
	confirmServiceID      = "33333333-3333-3333-3333-333333333333"
	confirmProfessionalID = "44444444-4444-4444-4444-444444444444"
)

// newConfirmationFixture arma un ConfirmationService con todos los dobles
// razonables por defecto: negocio resuelto, servicio de 30 min asignado,
// jornada 9:00-18:00 hoy en America/Bogota, sin ocupaciones, sin
// coincidencia de cliente, puerto de persistencia que siempre Proceed.
func newConfirmationFixture(now time.Time) (
	*publicbooking.ConfirmationService,
	*fakeRepository,
	*fakeCustomerRepository,
	*fakePublicAppointmentPort,
	*fakeConfirmationEmailPort,
) {
	profiles := &fakeRepository{found: true, profile: publicbooking.BusinessProfile{Name: "Barbería Confirmación", Timezone: "America/Bogota"}}
	availRepo, effectiveDay, blocks, policy, assignments, timezones := newAvailabilityFixture(now)
	availability := publicbooking.NewAvailabilityService(availRepo, effectiveDay, blocks, policy, assignments, timezones, fixedAvailabilityClock{now: now})
	customers := &fakeCustomerRepository{}
	appointments := &fakePublicAppointmentPort{decision: idempotency.Decision{Outcome: idempotency.OutcomeProceed}, stored: idempotency.StoredResponse{Status: 201, ContentType: "application/json", Body: "{}"}}
	email := &fakeConfirmationEmailPort{}

	svc := publicbooking.NewConfirmationService(
		profiles, availRepo, availability, assignments, customers, appointments, email,
		fixedAvailabilityClock{now: now}, "https://reservas.ejemplo.test",
	)
	return svc, profiles, customers, appointments, email
}

func validConfirmInput(startsAt time.Time) publicbooking.ConfirmPublicAppointmentInput {
	return publicbooking.ConfirmPublicAppointmentInput{
		Slug:           confirmSlug,
		ServiceID:      confirmServiceID,
		ProfessionalID: confirmProfessionalID,
		StartsAtRaw:    startsAt.Format(time.RFC3339),
		Identity: publicbooking.CustomerIdentityInput{
			FullName: "Carlos Restrepo",
			Phone:    "+573001234567",
			Email:    "carlos@example.com",
		},
	}
}

func TestConfirmAppointment_ValidSlotAndIdentity_ProceedsAndSendsEmail(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	startsAt := time.Date(2026, time.September, 14, 9, 0, 0, 0, loc)

	svc, _, _, _, email := newConfirmationFixture(now)
	result, emailErr, err := svc.ConfirmAppointment(context.Background(), validConfirmInput(startsAt), idempotency.Key("k-1"), idempotency.Fingerprint("f-1"))
	if err != nil {
		t.Fatalf("ConfirmAppointment: %v", err)
	}
	if emailErr != nil {
		t.Fatalf("emailErr = %v, want nil", emailErr)
	}
	if result.Decision.Outcome != idempotency.OutcomeProceed {
		t.Fatalf("Outcome = %v, want OutcomeProceed", result.Decision.Outcome)
	}
	if len(email.calls) != 1 {
		t.Fatalf("expected exactly one confirmation email sent, got %d", len(email.calls))
	}
	if email.calls[0].accessLink == "" {
		t.Fatal("expected a non-empty access link when webBaseURL is configured")
	}
}

// La ficha no se modifica (DEC-205), pero la confirmación va al correo de esta reserva.
func TestConfirmAppointment_ExistingCustomer_ConfirmationGoesToTheEmailOfThisBooking(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	startsAt := time.Date(2026, time.September, 14, 9, 0, 0, 0, loc)

	svc, _, customers, _, email := newConfirmationFixture(now)
	id := "55555555-5555-5555-5555-555555555555"
	customers.phoneMatchID = &id
	if _, _, err := svc.ConfirmAppointment(context.Background(), validConfirmInput(startsAt), idempotency.Key("k-1"), idempotency.Fingerprint("f-1")); err != nil {
		t.Fatalf("ConfirmAppointment: %v", err)
	}
	if len(email.calls) != 1 || email.calls[0].email != "carlos@example.com" {
		t.Fatalf("la confirmación debe ir al correo de esta reserva: %+v", email.calls)
	}
}

// #755: la tarjeta del correo lleva quién atiende, la duración, el lugar y la
// hora en la zona del negocio.
func TestConfirmAppointment_EmailCarriesProfessionalDurationPlaceAndLocalTime(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	startsAt := time.Date(2026, time.September, 14, 9, 0, 0, 0, loc)

	svc, profiles, _, _, email := newConfirmationFixture(now)
	profiles.profile.Location = &publicbooking.Location{Address: "Calle 10 # 4-21"}
	profiles.professionalsFound = true
	profiles.professionalsResult = publicbooking.PublicProfessionalListResult{Items: []publicbooking.PublicProfessional{
		{ID: "55555555-5555-5555-5555-555555555555", FullName: "Otro Profesional"},
		{ID: confirmProfessionalID, FullName: "Laura Prueba"},
	}}
	if _, _, err := svc.ConfirmAppointment(context.Background(), validConfirmInput(startsAt), idempotency.Key("k-755"), idempotency.Fingerprint("f-755")); err != nil {
		t.Fatalf("ConfirmAppointment: %v", err)
	}
	if len(email.calls) != 1 {
		t.Fatalf("expected one email, got %d", len(email.calls))
	}
	got := email.calls[0]
	if got.professionalName != "Laura Prueba" || got.durationMinutes != 30 || got.address != "Calle 10 # 4-21" || got.atHome {
		t.Fatalf("correo = %+v", got)
	}
	if got.startsAt.Location().String() != "America/Bogota" || !got.startsAt.Equal(startsAt) {
		t.Fatalf("la hora viaja en la zona del negocio: %v", got.startsAt)
	}
}

// Si la lista de profesionales no se puede leer, el turno ya está guardado: el
// correo sale igual, sin esa fila.
func TestConfirmAppointment_ProfessionalLookupFails_EmailStillGoesWithoutIt(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	startsAt := time.Date(2026, time.September, 14, 9, 0, 0, 0, loc)

	svc, profiles, _, _, email := newConfirmationFixture(now)
	profiles.professionalsErr = errors.New("lectura fallida")
	if _, emailErr, err := svc.ConfirmAppointment(context.Background(), validConfirmInput(startsAt), idempotency.Key("k-755b"), idempotency.Fingerprint("f-755b")); err != nil || emailErr != nil {
		t.Fatalf("err=%v emailErr=%v", err, emailErr)
	}
	if len(email.calls) != 1 || email.calls[0].professionalName != "" || email.calls[0].address != "" {
		t.Fatalf("el correo sale sin profesional ni lugar: %+v", email.calls)
	}
}

func TestConfirmAppointment_UnknownSlug_ReturnsUniformNotFound(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	startsAt := time.Date(2026, time.September, 14, 9, 0, 0, 0, loc)

	svc, profiles, _, _, _ := newConfirmationFixture(now)
	profiles.found = false
	in := validConfirmInput(startsAt)

	_, _, err := svc.ConfirmAppointment(context.Background(), in, idempotency.Key("k-1"), idempotency.Fingerprint("f-1"))
	appErr, ok := apperr.As(err)
	if !ok || appErr.Kind != apperr.KindNotFound {
		t.Fatalf("expected apperr.KindNotFound, got %v", err)
	}
}

func TestConfirmAppointment_SlotNoLongerAvailable_ReturnsScheduleConflictWithAlternatives(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	// Fuera de la jornada 9:00-18:00 del fixture: nunca es un inicio válido.
	startsAt := time.Date(2026, time.September, 14, 20, 0, 0, 0, loc)

	svc, _, _, _, _ := newConfirmationFixture(now)
	_, _, err := svc.ConfirmAppointment(context.Background(), validConfirmInput(startsAt), idempotency.Key("k-1"), idempotency.Fingerprint("f-1"))

	var conflict *publicbooking.ScheduleConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("expected *ScheduleConflictError, got %v (%T)", err, err)
	}
	appErr, ok := apperr.As(conflict)
	if !ok || appErr.Kind != apperr.KindScheduleConflict {
		t.Fatalf("expected apperr.KindScheduleConflict via Unwrap, got %v", conflict)
	}
	if len(conflict.Alternatives) == 0 {
		t.Fatal("expected at least one alternative when the same day still has free slots")
	}
	if len(conflict.Alternatives) > publicbooking.MaxAlternatives {
		t.Fatalf("expected at most %d alternatives, got %d", publicbooking.MaxAlternatives, len(conflict.Alternatives))
	}
}

// RN-IDE-01 / CA-097-04: tras un éxito cuya respuesta se perdió, la franja ya es
// del propio cliente y no figura disponible; el reintento con la misma clave
// reproduce el 201 original en lugar de responder un conflicto de franja.
func TestConfirmAppointment_SlotTakenBySameRequest_ReplaysOriginalResult(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	// Fuera de la jornada del fixture: la franja ya no figura disponible.
	startsAt := time.Date(2026, time.September, 14, 20, 0, 0, 0, loc)

	svc, _, _, appointments, email := newConfirmationFixture(now)
	appointments.replay = idempotency.Decision{Outcome: idempotency.OutcomeReplay}
	appointments.replayStored = idempotency.StoredResponse{Status: 201, ContentType: "application/json", Body: `{"ok":true}`}

	result, emailErr, err := svc.ConfirmAppointment(context.Background(), validConfirmInput(startsAt), idempotency.Key("k-1"), idempotency.Fingerprint("f-1"))
	if err != nil || emailErr != nil {
		t.Fatalf("expected the original result to be replayed, got err=%v emailErr=%v", err, emailErr)
	}
	if result.Decision.Outcome != idempotency.OutcomeReplay || result.Response.Body != `{"ok":true}` {
		t.Fatalf("unexpected result %+v", result)
	}
	if appointments.replayCalls != 1 || appointments.captured != nil {
		t.Fatalf("expected one replay probe and no new appointment, got %+v", appointments)
	}
	if len(email.calls) != 0 {
		t.Fatalf("a replay must not resend the confirmation email, got %d", len(email.calls))
	}
}

// Misma clave con contenido distinto sigue siendo conflicto de idempotencia,
// no un conflicto de franja (CA-097-04, DEC-043).
func TestConfirmAppointment_SlotTakenAndKeyReusedWithOtherContent_ReturnsIdempotencyConflict(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	startsAt := time.Date(2026, time.September, 14, 20, 0, 0, 0, loc)

	svc, _, _, appointments, _ := newConfirmationFixture(now)
	appointments.replay = idempotency.Decision{Outcome: idempotency.OutcomeConflictFingerprint}

	_, _, err := svc.ConfirmAppointment(context.Background(), validConfirmInput(startsAt), idempotency.Key("k-1"), idempotency.Fingerprint("f-1"))
	appErr, ok := apperr.As(err)
	if !ok || appErr.Kind != apperr.KindIdempotencyConflict {
		t.Fatalf("expected an idempotency conflict, got %v", err)
	}
}

func TestConfirmAppointment_RepositoryReportsScheduleConflict_RecomputesFreshAlternatives(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	startsAt := time.Date(2026, time.September, 14, 9, 0, 0, 0, loc)

	svc, _, _, appointments, email := newConfirmationFixture(now)
	appointments.err = apperr.ScheduleConflict("la franja elegida ya no está disponible")

	_, _, err := svc.ConfirmAppointment(context.Background(), validConfirmInput(startsAt), idempotency.Key("k-1"), idempotency.Fingerprint("f-1"))

	var conflict *publicbooking.ScheduleConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("expected *ScheduleConflictError, got %v (%T)", err, err)
	}
	if len(email.calls) != 0 {
		t.Fatal("a lost race must never send a confirmation email")
	}
}

func TestConfirmAppointment_InvalidIdentity_RejectsWithoutPersisting(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	startsAt := time.Date(2026, time.September, 14, 9, 0, 0, 0, loc)

	svc, _, _, appointments, _ := newConfirmationFixture(now)
	in := validConfirmInput(startsAt)
	in.Identity.Email = "correo-invalido"

	_, _, err := svc.ConfirmAppointment(context.Background(), in, idempotency.Key("k-1"), idempotency.Fingerprint("f-1"))
	appErr, ok := apperr.As(err)
	if !ok || appErr.Kind != apperr.KindValidation {
		t.Fatalf("expected apperr.KindValidation, got %v", err)
	}
	if appointments.captured != nil {
		t.Fatal("invalid identity must never reach the persistence port")
	}
}

func TestConfirmAppointment_ReplayOutcome_NeverResendsEmail(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	startsAt := time.Date(2026, time.September, 14, 9, 0, 0, 0, loc)

	svc, _, _, appointments, email := newConfirmationFixture(now)
	appointments.decision = idempotency.Decision{Outcome: idempotency.OutcomeReplay}

	_, emailErr, err := svc.ConfirmAppointment(context.Background(), validConfirmInput(startsAt), idempotency.Key("k-1"), idempotency.Fingerprint("f-1"))
	if err != nil {
		t.Fatalf("ConfirmAppointment: %v", err)
	}
	if emailErr != nil {
		t.Fatalf("emailErr = %v, want nil", emailErr)
	}
	if len(email.calls) != 0 {
		t.Fatalf("a replay must never resend the confirmation email, got %d calls", len(email.calls))
	}
}

func TestConfirmAppointment_EmailDeliveryFails_StillReturnsSuccessfulResult(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	startsAt := time.Date(2026, time.September, 14, 9, 0, 0, 0, loc)

	svc, _, _, _, email := newConfirmationFixture(now)
	email.err = errors.New("resend: 500")

	result, emailErr, err := svc.ConfirmAppointment(context.Background(), validConfirmInput(startsAt), idempotency.Key("k-1"), idempotency.Fingerprint("f-1"))
	if err != nil {
		t.Fatalf("ConfirmAppointment: %v", err)
	}
	if emailErr == nil {
		t.Fatal("expected emailErr to surface the delivery failure")
	}
	if result.Decision.Outcome != idempotency.OutcomeProceed {
		t.Fatalf("a failed email must never turn a successful booking into an error result, got %+v", result)
	}
}

func TestConfirmAppointment_NoWebBaseURL_SendsEmailWithoutLink(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	startsAt := time.Date(2026, time.September, 14, 9, 0, 0, 0, loc)

	profiles := &fakeRepository{found: true, profile: publicbooking.BusinessProfile{Name: "Barbería Confirmación", Timezone: "America/Bogota"}}
	availRepo, effectiveDay, blocks, policy, assignments, timezones := newAvailabilityFixture(now)
	availability := publicbooking.NewAvailabilityService(availRepo, effectiveDay, blocks, policy, assignments, timezones, fixedAvailabilityClock{now: now})
	appointments := &fakePublicAppointmentPort{decision: idempotency.Decision{Outcome: idempotency.OutcomeProceed}, stored: idempotency.StoredResponse{Status: 201, ContentType: "application/json", Body: "{}"}}
	email := &fakeConfirmationEmailPort{}

	svc := publicbooking.NewConfirmationService(
		profiles, availRepo, availability, assignments, &fakeCustomerRepository{}, appointments, email,
		fixedAvailabilityClock{now: now}, "",
	)

	_, emailErr, err := svc.ConfirmAppointment(context.Background(), validConfirmInput(startsAt), idempotency.Key("k-1"), idempotency.Fingerprint("f-1"))
	if err != nil {
		t.Fatalf("ConfirmAppointment: %v", err)
	}
	if emailErr != nil {
		t.Fatalf("emailErr = %v, want nil", emailErr)
	}
	if len(email.calls) != 1 || email.calls[0].accessLink != "" {
		t.Fatalf("expected exactly one email with an empty access link, got %+v", email.calls)
	}
}

func homeInput(startsAt time.Time) publicbooking.ConfirmPublicAppointmentInput {
	in := validConfirmInput(startsAt)
	in.HomeService = &publicbooking.HomeServiceInput{Address: "  Calle 10   # 5-20,  Bogotá ", Latitude: 4.598056, Longitude: -74.076111}
	return in
}

func TestConfirmAppointment_HomeService_PersistsNormalizedAddressWhenOffered(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	startsAt := time.Date(2026, time.September, 14, 9, 0, 0, 0, loc)

	svc, profiles, _, appointments, _ := newConfirmationFixture(now)
	profiles.profile.OffersHomeService = true
	appointments.captured = &capturedAppointmentCall{}

	if _, _, err := svc.ConfirmAppointment(context.Background(), homeInput(startsAt), idempotency.Key("k-1"), idempotency.Fingerprint("f-1")); err != nil {
		t.Fatalf("ConfirmAppointment: %v", err)
	}
	got := appointments.captured
	if got.homeAddress == nil || *got.homeAddress != "Calle 10 # 5-20, Bogotá" {
		t.Fatalf("homeAddress = %v, want the trimmed, single-spaced address", got.homeAddress)
	}
	if got.homeLatitude == nil || *got.homeLatitude != 4.598056 || got.homeLongitude == nil || *got.homeLongitude != -74.076111 {
		t.Fatalf("coordinates were not forwarded: %v %v", got.homeLatitude, got.homeLongitude)
	}
}

func TestConfirmAppointment_WithoutHomeService_ForwardsNoAddress(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	startsAt := time.Date(2026, time.September, 14, 9, 0, 0, 0, loc)

	svc, profiles, _, appointments, _ := newConfirmationFixture(now)
	profiles.profile.OffersHomeService = true // ofrecerlo no obliga a pedirlo
	appointments.captured = &capturedAppointmentCall{}

	if _, _, err := svc.ConfirmAppointment(context.Background(), validConfirmInput(startsAt), idempotency.Key("k-1"), idempotency.Fingerprint("f-1")); err != nil {
		t.Fatalf("ConfirmAppointment: %v", err)
	}
	got := appointments.captured
	if got.homeAddress != nil || got.homeLatitude != nil || got.homeLongitude != nil {
		t.Fatalf("a turn in the shop must carry no address data, got %v %v %v", got.homeAddress, got.homeLatitude, got.homeLongitude)
	}
}

// CA-103-05: apagado entre la elección y el envío (o nunca ofrecido) → 422 y no
// se llega a persistir nada.
func TestConfirmAppointment_HomeServiceNotOffered_RejectsWithoutPersisting(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	startsAt := time.Date(2026, time.September, 14, 9, 0, 0, 0, loc)

	svc, _, _, appointments, email := newConfirmationFixture(now)
	appointments.captured = &capturedAppointmentCall{}

	_, _, err := svc.ConfirmAppointment(context.Background(), homeInput(startsAt), idempotency.Key("k-1"), idempotency.Fingerprint("f-1"))
	appErr, ok := apperr.As(err)
	if !ok || appErr.Kind != apperr.KindValidation {
		t.Fatalf("expected apperr.KindValidation, got %v", err)
	}
	if appointments.captured.professionalID != "" {
		t.Fatal("the appointment port must not be called when home service is not offered")
	}
	if len(email.calls) != 0 {
		t.Fatal("no confirmation email may be sent for a rejected request")
	}
}

func TestConfirmAppointment_InvalidHomeService_Rejected(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	now := time.Date(2026, time.September, 14, 8, 0, 0, 0, loc)
	startsAt := time.Date(2026, time.September, 14, 9, 0, 0, 0, loc)

	cases := map[string]publicbooking.HomeServiceInput{
		"empty address":      {Address: "   ", Latitude: 4.6, Longitude: -74},
		"too long address":   {Address: strings.Repeat("x", 201), Latitude: 4.6, Longitude: -74},
		"latitude too high":  {Address: "Calle 1", Latitude: 91, Longitude: -74},
		"longitude too low":  {Address: "Calle 1", Latitude: 4.6, Longitude: -181},
		"not a number":       {Address: "Calle 1", Latitude: math.NaN(), Longitude: -74},
		"infinite longitude": {Address: "Calle 1", Latitude: 4.6, Longitude: math.Inf(1)},
	}
	for name, home := range cases {
		t.Run(name, func(t *testing.T) {
			svc, profiles, _, appointments, _ := newConfirmationFixture(now)
			profiles.profile.OffersHomeService = true
			appointments.captured = &capturedAppointmentCall{}
			in := validConfirmInput(startsAt)
			in.HomeService = &home

			_, _, err := svc.ConfirmAppointment(context.Background(), in, idempotency.Key("k-1"), idempotency.Fingerprint("f-1"))
			appErr, ok := apperr.As(err)
			if !ok || appErr.Kind != apperr.KindValidation {
				t.Fatalf("expected apperr.KindValidation, got %v", err)
			}
			if appointments.captured.professionalID != "" {
				t.Fatal("nothing may be persisted for an invalid address")
			}
		})
	}
}
