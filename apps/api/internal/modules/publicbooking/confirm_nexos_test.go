// Pruebas del canal de Nava Nexos en el caso de uso, sin PostgreSQL: el contacto de una
// ficha existente no se modifica, el enlace de gestión viaja solo en la primera respuesta,
// los avisos dependen de lo que se pidió y los errores de política son estables. La
// persistencia real se prueba en cmd/api/nexos_integration_test.go.
package publicbooking_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"nava-agenda/internal/modules/publicbooking"
	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/idempotency"
)

type fakeNexosPort struct {
	decision idempotency.Decision
	stored   idempotency.StoredResponse
	err      error

	created       int
	existingID    *string
	phoneVerified bool
	homeAddress   *string
	homeLatitude  *float64
	homeLongitude *float64
	replay        idempotency.Decision
	replayStored  idempotency.StoredResponse
	replayCalls   int
}

func (f *fakeNexosPort) CreateNexosAppointment(
	_ context.Context,
	_, _, _ string, _, _ string, _, _ time.Time, _ string, _ string, _ int, _ int64, _ string, _ *string,
	homeAddress *string, homeLatitude, homeLongitude *float64,
	existingID *string,
	_, _, _ string, phoneVerified bool, _, _ string, _, _ time.Time, _ string,
	_ idempotency.Key, _ idempotency.Fingerprint,
) (idempotency.Decision, idempotency.StoredResponse, error) {
	f.created++
	f.existingID, f.phoneVerified = existingID, phoneVerified
	f.homeAddress, f.homeLatitude, f.homeLongitude = homeAddress, homeLatitude, homeLongitude
	return f.decision, f.stored, f.err
}

func (f *fakeNexosPort) ReplayNexosAppointment(context.Context, string, idempotency.Key, idempotency.Fingerprint) (idempotency.Decision, idempotency.StoredResponse, error) {
	f.replayCalls++
	return f.replay, f.replayStored, nil
}

func nexosConfirmFixture(now time.Time) (*publicbooking.ConfirmationService, *fakeRepository, *fakeCustomerRepository, *fakeNexosPort, *fakeConfirmationEmailPort) {
	svc, profiles, customers, _, email := newConfirmationFixture(now)
	port := &fakeNexosPort{
		decision: idempotency.Decision{Outcome: idempotency.OutcomeProceed},
		stored:   idempotency.StoredResponse{Status: 201, ContentType: "application/json", Body: "{}"},
	}
	return svc.WithNexos(port), profiles, customers, port, email
}

func nexosInput(startsAt time.Time, phone, emailAddr string, notifyEmail bool) publicbooking.ConfirmPublicAppointmentInput {
	in := validConfirmInput(startsAt)
	in.Identity.Phone, in.Identity.Email = phone, emailAddr
	in.Nexos = &publicbooking.NexosRequest{NotifyEmail: notifyEmail}
	return in
}

func nexosTimes() (time.Time, time.Time) {
	loc, _ := time.LoadLocation("America/Bogota")
	return time.Date(2026, time.September, 14, 8, 0, 0, 0, loc), time.Date(2026, time.September, 14, 9, 0, 0, 0, loc)
}

// Un teléfono verificado (WhatsApp) une la cita a su ficha. El correo, que es tecleado, no
// se usa para buscar: la búsqueda no lo recibe.
func TestNexosConfirm_VerifiedPhoneReusesItsCustomerAndIgnoresTheTypedEmail(t *testing.T) {
	now, startsAt := nexosTimes()
	svc, _, customers, port, _ := nexosConfirmFixture(now)
	id := "55555555-5555-5555-5555-555555555555"
	customers.phoneMatchID = &id
	in := nexosInput(startsAt, "+573001234567", "otro@example.com", false)
	in.Nexos.PhoneVerified = true

	if _, _, err := svc.ConfirmAppointment(context.Background(), in, idempotency.Key("k"), idempotency.Fingerprint("f")); err != nil {
		t.Fatalf("ConfirmAppointment: %v", err)
	}
	if port.existingID == nil || *port.existingID != id || !port.phoneVerified {
		t.Fatalf("debe usar la ficha del teléfono verificado: id=%v verificado=%v", port.existingID, port.phoneVerified)
	}
	if customers.searchedPhone != "+573001234567" || customers.searchedEmail != "" {
		t.Fatalf("solo se busca por el teléfono: phone=%q email=%q", customers.searchedPhone, customers.searchedEmail)
	}
}

// Sin verificación (chat web) no se une a ninguna ficha, aunque el dato coincida.
func TestNexosConfirm_UnverifiedContactNeverJoinsAnExistingCustomer(t *testing.T) {
	now, startsAt := nexosTimes()
	svc, _, customers, port, _ := nexosConfirmFixture(now)
	id := "55555555-5555-5555-5555-555555555555"
	customers.phoneMatchID, customers.emailMatchID = &id, &id

	if _, _, err := svc.ConfirmAppointment(context.Background(), nexosInput(startsAt, "+573001234567", "carlos@example.com", false), idempotency.Key("k"), idempotency.Fingerprint("f")); err != nil {
		t.Fatalf("ConfirmAppointment: %v", err)
	}
	if port.existingID != nil || port.phoneVerified || port.created != 1 {
		t.Fatalf("debe crear una ficha aparte: id=%v verificado=%v creadas=%d", port.existingID, port.phoneVerified, port.created)
	}
}

func TestNexosConfirm_VerifiedWithoutPhoneIsAValidationError(t *testing.T) {
	now, startsAt := nexosTimes()
	svc, _, _, port, _ := nexosConfirmFixture(now)
	in := nexosInput(startsAt, "", "carlos@example.com", false)
	in.Nexos.PhoneVerified = true

	_, _, err := svc.ConfirmAppointment(context.Background(), in, idempotency.Key("k"), idempotency.Fingerprint("f"))
	if appErr, ok := apperr.As(err); !ok || appErr.Kind != apperr.KindValidation || port.created != 0 {
		t.Fatalf("esperaba error de validación sin crear nada, llegó %v (creadas %d)", err, port.created)
	}
}

// El enlace de gestión (token en claro) va en la primera respuesta y nunca en un replay.
func TestNexosConfirm_ManageURLOnlyOnTheFirstResponse(t *testing.T) {
	now, startsAt := nexosTimes()
	svc, _, _, port, email := nexosConfirmFixture(now)

	first, _, err := svc.ConfirmAppointment(context.Background(), nexosInput(startsAt, "+573001234567", "carlos@example.com", true), idempotency.Key("k"), idempotency.Fingerprint("f"))
	if err != nil {
		t.Fatalf("ConfirmAppointment: %v", err)
	}
	if first.ManageURL == "" {
		t.Fatal("la primera respuesta debe traer el enlace de gestión")
	}
	if len(email.calls) != 1 || email.calls[0].accessLink != first.ManageURL {
		t.Fatalf("el correo lleva el mismo enlace: %+v", email.calls)
	}

	port.decision = idempotency.Decision{Outcome: idempotency.OutcomeReplay}
	again, _, err := svc.ConfirmAppointment(context.Background(), nexosInput(startsAt, "+573001234567", "carlos@example.com", true), idempotency.Key("k"), idempotency.Fingerprint("f"))
	if err != nil {
		t.Fatalf("ConfirmAppointment (replay): %v", err)
	}
	if again.ManageURL != "" {
		t.Fatalf("un replay no reexpone el enlace de gestión: %q", again.ManageURL)
	}
	if len(email.calls) != 1 {
		t.Fatalf("un replay nunca reenvía el correo (%d envíos)", len(email.calls))
	}
}

func TestNexosConfirm_EmailOnlyWhenRequestedAndGiven(t *testing.T) {
	now, startsAt := nexosTimes()
	svc, _, _, _, email := nexosConfirmFixture(now)

	// Sin pedir aviso por correo: no se envía aunque haya correo.
	if _, _, err := svc.ConfirmAppointment(context.Background(), nexosInput(startsAt, "+573001234567", "carlos@example.com", false), idempotency.Key("k1"), idempotency.Fingerprint("f1")); err != nil {
		t.Fatalf("ConfirmAppointment: %v", err)
	}
	if len(email.calls) != 0 {
		t.Fatalf("sin notify.email no hay correo (%d envíos)", len(email.calls))
	}

	// Pedir el aviso sin dar correo es 422.
	_, _, err := svc.ConfirmAppointment(context.Background(), nexosInput(startsAt, "+573001234567", "", true), idempotency.Key("k2"), idempotency.Fingerprint("f2"))
	appErr, ok := apperr.As(err)
	if !ok || appErr.Kind != apperr.KindValidation {
		t.Fatalf("esperaba un error de validación, llegó %v", err)
	}
}

func TestNexosConfirm_WithoutConfiguredPortIsAnInternalError(t *testing.T) {
	now, startsAt := nexosTimes()
	svc, _, _, _, _ := newConfirmationFixture(now)
	_, _, err := svc.ConfirmAppointment(context.Background(), nexosInput(startsAt, "+573001234567", "", false), idempotency.Key("k"), idempotency.Fingerprint("f"))
	appErr, ok := apperr.As(err)
	if !ok || appErr.Kind != apperr.KindInternal {
		t.Fatalf("sin puerto de Nexos no debe caer a la reserva pública: %v", err)
	}
}

func TestNexosConfirm_OutsideBookingWindowIsAStablePolicyError(t *testing.T) {
	now, _ := nexosTimes()
	svc, _, _, port, _ := nexosConfirmFixture(now)

	tooEarly := now.Add(-time.Hour)
	_, _, err := svc.ConfirmAppointment(context.Background(), nexosInput(tooEarly, "+573001234567", "", false), idempotency.Key("k"), idempotency.Fingerprint("f"))
	var window *publicbooking.BookingWindowError
	if !errors.As(err, &window) || window.Code != publicbooking.PolicyAdvance {
		t.Fatalf("antes de la antelación mínima: %v", err)
	}

	tooFar := now.AddDate(5, 0, 0)
	_, _, err = svc.ConfirmAppointment(context.Background(), nexosInput(tooFar, "+573001234567", "", false), idempotency.Key("k2"), idempotency.Fingerprint("f2"))
	if !errors.As(err, &window) || window.Code != publicbooking.PolicyOther {
		t.Fatalf("más allá de la ventana de reserva: %v", err)
	}
	if port.created != 0 {
		t.Fatalf("una hora fuera de política no crea cita (%d)", port.created)
	}

	// Una clave que ya completó la cita responde con la original aunque la hora ya no valga.
	port.replay = idempotency.Decision{Outcome: idempotency.OutcomeReplay}
	got, _, err := svc.ConfirmAppointment(context.Background(), nexosInput(tooEarly, "+573001234567", "", false), idempotency.Key("k"), idempotency.Fingerprint("f"))
	if err != nil || got.Decision.Outcome != idempotency.OutcomeReplay {
		t.Fatalf("el replay gana a la política: %+v %v", got, err)
	}
}

func TestNexosConfirm_ErrorTextsAndProfessionalName(t *testing.T) {
	window := &publicbooking.BookingWindowError{Code: publicbooking.PolicyOther, Cause: errors.New("fuera de ventana")}
	if window.Error() != "fuera de ventana" || !errors.Is(window, window.Cause) {
		t.Fatalf("BookingWindowError debe exponer y envolver su causa: %q", window.Error())
	}

	now, _ := nexosTimes()
	svc, profiles, _, _, _ := nexosConfirmFixture(now)
	profiles.professionalsFound = true
	profiles.professionalsResult = publicbooking.PublicProfessionalListResult{Items: []publicbooking.PublicProfessional{
		{ID: confirmProfessionalID, FullName: "Profesional Demo"},
	}}
	if got := svc.ProfessionalDisplayName(context.Background(), confirmSlug, confirmServiceID, confirmProfessionalID); got != "Profesional Demo" {
		t.Fatalf("ProfessionalDisplayName = %q", got)
	}
	if got := svc.ProfessionalDisplayName(context.Background(), confirmSlug, confirmServiceID, "00000000-0000-0000-0000-000000000000"); got != "" {
		t.Fatalf("un profesional desconocido da vacío: %q", got)
	}
}
