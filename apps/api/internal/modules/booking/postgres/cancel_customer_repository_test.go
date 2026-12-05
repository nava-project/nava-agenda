// Pruebas de integración de HU-099 (T5, cancelación por el cliente) contra
// PostgreSQL REAL con dos negocios (shopQ y shopR): mismos fixtures que
// cancel_repository_test.go. La política se cambia por negocio con el
// rol de aplicación dentro de su propio tenant, como lo hace HU-093. El reloj
// llega por CancelAppointmentByCustomerInput.Now para fijar «antes, exacto y
// después» del límite sin dormir.
package postgres_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"testing"
	"time"

	"nava-agenda/internal/modules/booking"
	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/database"
	"nava-agenda/internal/platform/idempotency"
)

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

type customerCancelFixture struct {
	db   *database.DB
	repo booking.CustomerCancellationRepository
	full interface {
		CancelByProfessional(context.Context, string, booking.CancelAppointmentByProfessionalInput, idempotency.Key, idempotency.Fingerprint) (booking.CancelAppointmentByProfessionalResult, error)
	}
	notices     *recordingNoticeHook
	suffix      string
	start       time.Time
	appointment string
	version     string
	tokenHash   string
}

// newCustomerCancelFixture crea una cita futura de shopQ con un enlace vigente
// y deja la política de shopQ en (20, tardía permitida, motivo obligatorio).
func newCustomerCancelFixture(t *testing.T) customerCancelFixture {
	t.Helper()
	db := setupTestDB(t)
	notices := &recordingNoticeHook{}
	repo := newRepository(db).WithNoticeHook(notices)
	suffix := uniqueSuffix(t)
	start := baseStart(t)

	created, err := repo.CreateInternal(context.Background(), string(shopQ), validInput(t, professionalQ1, serviceQ, start, 30, suffix))
	if err != nil {
		t.Fatalf("CreateInternal: %v", err)
	}
	detail, found, err := repo.GetAppointmentDetail(context.Background(), string(shopQ), created.Appointment.ID)
	if err != nil || !found {
		t.Fatalf("GetAppointmentDetail: found=%v err=%v", found, err)
	}
	f := customerCancelFixture{
		db: db, repo: repo, full: repo, notices: notices, suffix: suffix, start: start,
		appointment: created.Appointment.ID, version: detail.VersionToken,
		tokenHash: sha256Hex("token-" + suffix),
	}
	err = db.InTenantTx(context.Background(), shopQ, func(ctx context.Context, q database.Queries) error {
		_, err := q.Exec(ctx,
			`INSERT INTO appointment_access_token (business_id, appointment_id, token_hash, issued_at, expires_at)
			 VALUES ($1, $2, $3, now() - interval '1 minute', now() + interval '90 days')`,
			shopQ, created.Appointment.ID, f.tokenHash)
		return err
	})
	if err != nil {
		t.Fatalf("insert token: %v", err)
	}
	f.setPolicy(t, shopQ, 20, true, true)
	return f
}

func (f customerCancelFixture) setPolicy(t *testing.T, shop database.BusinessID, minutes int, allowed, reasonRequired bool) {
	t.Helper()
	err := f.db.InTenantTx(context.Background(), shop, func(ctx context.Context, q database.Queries) error {
		_, err := q.Exec(ctx,
			`UPDATE business
			    SET cancellation_deadline_minutes = $2, late_cancellation_client_allowed = $3, late_cancellation_reason_required = $4
			  WHERE id = $1`, shop, minutes, allowed, reasonRequired)
		return err
	})
	if err != nil {
		t.Fatalf("setPolicy: %v", err)
	}
}

func (f customerCancelFixture) input(now time.Time, reason string) booking.CancelAppointmentByCustomerInput {
	return booking.CancelAppointmentByCustomerInput{AppointmentID: f.appointment, ExpectedVersionToken: f.version, Reason: reason, Now: now}
}

func (f customerCancelFixture) cancel(t *testing.T, shop database.BusinessID, in booking.CancelAppointmentByCustomerInput, key string) (booking.CancelAppointmentByCustomerResult, error) {
	t.Helper()
	return f.repo.CancelByCustomer(context.Background(), string(shop), in, idempotency.Key(key+"-"+f.suffix), cancelFingerprint(key+"-"+f.suffix))
}

type customerCancelState struct {
	status, reason string
	hasReason      bool
	tokenRevoked   bool
	events         int
	eventReason    string
	eventHasReason bool
	actorType      string
	actorCustomer  bool
}

func (f customerCancelFixture) state(t *testing.T) customerCancelState {
	t.Helper()
	var s customerCancelState
	err := f.db.InTenantTx(context.Background(), shopQ, func(ctx context.Context, q database.Queries) error {
		var reason, eventReason *string
		if err := q.QueryRow(ctx, `SELECT status, cancellation_reason FROM appointment WHERE business_id = $1 AND id = $2`,
			shopQ, f.appointment).Scan(&s.status, &reason); err != nil {
			return err
		}
		if reason != nil {
			s.hasReason, s.reason = true, *reason
		}
		if err := q.QueryRow(ctx, `SELECT revoked_at IS NOT NULL FROM appointment_access_token WHERE token_hash = $1`, f.tokenHash).Scan(&s.tokenRevoked); err != nil {
			return err
		}
		if err := q.QueryRow(ctx, `SELECT count(*) FROM appointment_history WHERE business_id = $1 AND appointment_id = $2 AND event_type = 'appointment_cancelled_by_customer'`,
			shopQ, f.appointment).Scan(&s.events); err != nil {
			return err
		}
		if s.events > 0 {
			if err := q.QueryRow(ctx, `SELECT reason, actor_type, actor_customer_id IS NOT NULL FROM appointment_history
			   WHERE business_id = $1 AND appointment_id = $2 AND event_type = 'appointment_cancelled_by_customer' LIMIT 1`,
				shopQ, f.appointment).Scan(&eventReason, &s.actorType, &s.actorCustomer); err != nil {
				return err
			}
			if eventReason != nil {
				s.eventHasReason, s.eventReason = true, *eventReason
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	return s
}

func (f customerCancelFixture) assertUntouched(t *testing.T) {
	t.Helper()
	s := f.state(t)
	if s.status != "confirmed" || s.hasReason || s.tokenRevoked || s.events != 0 {
		t.Fatalf("un rechazo no debe modificar nada: %+v", s)
	}
}

// CA-099-01: un único cambio de estado, motivo, un único evento con actor
// cliente y enlace VIGENTE (DEC-136: cancelar no lo revoca), todo en la misma transacción.
func TestCancelByCustomer_WithinDeadline_CancelsOnceWithCustomerActor(t *testing.T) {
	f := newCustomerCancelFixture(t)
	now := f.start.Add(-2 * time.Hour)

	result, err := f.cancel(t, shopQ, f.input(now, "cambio de planes"), "ok")
	if err != nil {
		t.Fatalf("CancelByCustomer: %v", err)
	}
	if result.Decision.Outcome != idempotency.OutcomeProceed || result.Response.Status != 200 ||
		result.Response.Body != `{"status":"cancelled_by_customer"}` {
		t.Fatalf("result = %+v", result)
	}
	// DEC-198: la cancelación del CLIENTE avisa al profesional, una sola vez; la reserva
	// hecha desde el panel (CreateInternal) no avisó de nada.
	wantEvent := string(shopQ) + "|" + f.appointment + "|cancelled"
	if got := f.notices.eventSnapshot(); len(got) != 1 || got[0] != wantEvent {
		t.Fatalf("eventos al profesional = %v, quiero [%s]", got, wantEvent)
	}
	s := f.state(t)
	if s.status != "cancelled_by_customer" || !s.hasReason || s.reason != "cambio de planes" || s.tokenRevoked ||
		s.events != 1 || s.actorType != "customer" || !s.actorCustomer || !s.eventHasReason || s.eventReason != "cambio de planes" {
		t.Fatalf("state = %+v", s)
	}
}

func TestCancelByCustomer_WithinDeadlineWithoutReason_StoresNoReason(t *testing.T) {
	f := newCustomerCancelFixture(t)
	if _, err := f.cancel(t, shopQ, f.input(f.start.Add(-time.Hour), ""), "noreason"); err != nil {
		t.Fatalf("CancelByCustomer: %v", err)
	}
	s := f.state(t)
	if s.status != "cancelled_by_customer" || s.hasReason || s.eventHasReason {
		t.Fatalf("no se debe inventar un motivo: %+v", s)
	}
}

// CA-099-02 y CA-099-03 contra la base: antes, exacto y después del límite ×
// política tardía × motivo, con la política leída del negocio.
func TestCancelByCustomer_PolicyBoundaryTable(t *testing.T) {
	cases := []struct {
		name           string
		offset         time.Duration // respecto al límite startsAt-20min
		allowed        bool
		reasonRequired bool
		reason         string
		want           apperr.Kind // vacío = éxito
	}{
		{"antes del límite", -time.Minute, false, false, "", ""},
		{"exactamente en el límite", 0, false, false, "", ""},
		{"un instante después, tardía prohibida", time.Nanosecond, false, false, "", apperr.KindCancellationWindowClosed},
		{"un minuto después, tardía permitida sin motivo obligatorio", time.Minute, true, false, "", ""},
		{"un minuto después, permitida con motivo y con motivo", time.Minute, true, true, "no llego", ""},
		{"un minuto después, permitida con motivo obligatorio sin motivo", time.Minute, true, true, "", apperr.KindCancellationReasonRequired},
		{"ya iniciada", 20 * time.Minute, true, false, "tarde", apperr.KindCancellationWindowClosed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newCustomerCancelFixture(t)
			f.setPolicy(t, shopQ, 20, tc.allowed, tc.reasonRequired)
			now := f.start.Add(-20 * time.Minute).Add(tc.offset)

			_, err := f.cancel(t, shopQ, f.input(now, tc.reason), "table")
			if tc.want == "" {
				if err != nil {
					t.Fatalf("esperaba éxito: %v", err)
				}
				if f.state(t).status != "cancelled_by_customer" {
					t.Fatal("la cita debió quedar cancelada")
				}
				return
			}
			appErr, ok := apperr.As(err)
			if !ok || appErr.Kind != tc.want {
				t.Fatalf("esperaba %s, obtuvo %v", tc.want, err)
			}
			f.assertUntouched(t)
		})
	}
}

// Un cambio de política aplica desde que se confirma, y un rechazo no consume
// la clave: reintentar con la MISMA clave ya con la política abierta funciona.
func TestCancelByCustomer_RejectionDoesNotConsumeKey_PolicyChangeApplies(t *testing.T) {
	f := newCustomerCancelFixture(t)
	f.setPolicy(t, shopQ, 20, false, false)
	late := f.start.Add(-5 * time.Minute)

	_, err := f.cancel(t, shopQ, f.input(late, ""), "retry")
	if appErr, ok := apperr.As(err); !ok || appErr.Kind != apperr.KindCancellationWindowClosed {
		t.Fatalf("esperaba plazo vencido, obtuvo %v", err)
	}
	f.assertUntouched(t)

	f.setPolicy(t, shopQ, 20, true, false)
	if _, err := f.cancel(t, shopQ, f.input(late, ""), "retry"); err != nil {
		t.Fatalf("la misma clave debió poder reintentarse tras un rechazo: %v", err)
	}
	if f.state(t).status != "cancelled_by_customer" {
		t.Fatal("la cita debió quedar cancelada")
	}
}

// CA-099-05: repetición exacta reproduce la respuesta sin duplicar historial.
func TestCancelByCustomer_ExactRepeat_ReplaysWithoutDuplicateEvent(t *testing.T) {
	f := newCustomerCancelFixture(t)
	in := f.input(f.start.Add(-time.Hour), "")

	first, err := f.cancel(t, shopQ, in, "replay")
	if err != nil {
		t.Fatalf("CancelByCustomer(1): %v", err)
	}
	second, err := f.cancel(t, shopQ, in, "replay")
	if err != nil {
		t.Fatalf("CancelByCustomer(2): %v", err)
	}
	if second.Decision.Outcome != idempotency.OutcomeReplay || second.Response.Body != first.Response.Body {
		t.Fatalf("la repetición no reprodujo la respuesta: %+v", second)
	}
	if got := f.state(t).events; got != 1 {
		t.Fatalf("eventos de cancelación = %d, want 1", got)
	}
}

// CA-099-05: clave divergente (misma clave, otra huella) no modifica nada.
func TestCancelByCustomer_SameKeyDifferentFingerprint_IsIdempotencyConflict(t *testing.T) {
	f := newCustomerCancelFixture(t)
	in := f.input(f.start.Add(-time.Hour), "")
	key := idempotency.Key("diverge-" + f.suffix)

	if _, err := f.repo.CancelByCustomer(context.Background(), string(shopQ), in, key, cancelFingerprint("a-"+f.suffix)); err != nil {
		t.Fatalf("CancelByCustomer(1): %v", err)
	}
	result, err := f.repo.CancelByCustomer(context.Background(), string(shopQ), in, key, cancelFingerprint("b-"+f.suffix))
	if err != nil {
		t.Fatalf("CancelByCustomer(2): %v", err)
	}
	if result.Decision.Outcome == idempotency.OutcomeProceed || result.Decision.Outcome == idempotency.OutcomeReplay {
		t.Fatalf("una huella divergente no puede proceder ni reproducir: %v", result.Decision.Outcome)
	}
	if got := f.state(t).events; got != 1 {
		t.Fatalf("eventos de cancelación = %d, want 1", got)
	}
}

// CA-099-05: versión obsoleta no modifica nada.
func TestCancelByCustomer_StaleVersion_ReturnsVersionConflictAndChangesNothing(t *testing.T) {
	f := newCustomerCancelFixture(t)
	in := f.input(f.start.Add(-time.Hour), "")
	in.ExpectedVersionToken = "version-que-ya-no-es"

	_, err := f.cancel(t, shopQ, in, "stale")
	if appErr, ok := apperr.As(err); !ok || appErr.Kind != apperr.KindVersionConflict {
		t.Fatalf("esperaba VersionConflict, obtuvo %v", err)
	}
	f.assertUntouched(t)
}

// CA-099-05: otro estado terminal (aquí, cancelada por el profesional) responde
// InvalidState y no agrega un evento del cliente.
func TestCancelByCustomer_OtherTerminalState_ReturnsInvalidState(t *testing.T) {
	f := newCustomerCancelFixture(t)
	professionalInput := booking.CancelAppointmentByProfessionalInput{
		AppointmentID: f.appointment, ExpectedVersionToken: f.version,
		Actor: booking.Actor{Type: booking.ActorTypeStaff, StaffUserID: strPtr(staffQ)},
	}
	if _, err := f.full.CancelByProfessional(context.Background(), string(shopQ), professionalInput,
		idempotency.Key("professional-"+f.suffix), cancelFingerprint("professional-"+f.suffix)); err != nil {
		t.Fatalf("CancelByProfessional: %v", err)
	}

	_, err := f.cancel(t, shopQ, f.input(f.start.Add(-time.Hour), ""), "terminal")
	if appErr, ok := apperr.As(err); !ok || appErr.Kind != apperr.KindInvalidState {
		t.Fatalf("esperaba InvalidState, obtuvo %v", err)
	}
	if s := f.state(t); s.status != "cancelled_by_professional" || s.events != 0 {
		t.Fatalf("state = %+v", s)
	}
}

// RN-TEN-01: el identificador de la cita de un negocio no existe en otra, y
// la política del otro negocio nunca se aplica.
func TestCancelByCustomer_TwoTenants_OtherShopSeesNotFoundAndKeepsItsOwnPolicy(t *testing.T) {
	f := newCustomerCancelFixture(t)
	f.setPolicy(t, shopR, 0, false, false)

	_, err := f.cancel(t, shopR, f.input(f.start.Add(-time.Hour), ""), "tenant")
	if appErr, ok := apperr.As(err); !ok || appErr.Kind != apperr.KindNotFound {
		t.Fatalf("esperaba NotFound desde otro negocio, obtuvo %v", err)
	}
	f.assertUntouched(t)

	// La política restrictiva de shopR no afecta a shopQ.
	if _, err := f.cancel(t, shopQ, f.input(f.start.Add(-time.Hour), ""), "own"); err != nil {
		t.Fatalf("la política de otro negocio no debe aplicar: %v", err)
	}
}

// CA-099-04: tras cancelar, la franja exacta queda libre para otra cita.
func TestCancelByCustomer_ReleasesSlot(t *testing.T) {
	f := newCustomerCancelFixture(t)
	repo := newRepository(f.db)

	if _, err := f.cancel(t, shopQ, f.input(f.start.Add(-time.Hour), ""), "free"); err != nil {
		t.Fatalf("CancelByCustomer: %v", err)
	}
	if _, err := repo.CreateInternal(context.Background(), string(shopQ), validInput(t, professionalQ1, serviceQ, f.start, 30, f.suffix+"-new")); err != nil {
		t.Fatalf("la franja liberada debió aceptar una cita nueva: %v", err)
	}
}

// Carrera: dos cancelaciones concurrentes con claves distintas. FOR UPDATE las
// serializa; ambas tienen éxito y el historial conserva un único evento.
func TestCancelByCustomer_ConcurrentDoubleCancel_ExactlyOneEvent(t *testing.T) {
	f := newCustomerCancelFixture(t)
	in := f.input(f.start.Add(-time.Hour), "")

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = f.cancel(t, shopQ, in, "race-"+string(rune('a'+i)))
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("cancelación %d: %v", i, err)
		}
	}
	if got := f.state(t).events; got != 1 {
		t.Fatalf("eventos de cancelación = %d, want 1", got)
	}
}

// --- Autogestión del cliente (DEC-197) ----------------------------------------

func (f customerCancelFixture) setSelfService(t *testing.T, shop database.BusinessID, allowed bool, limit *int) {
	t.Helper()
	err := f.db.InTenantTx(context.Background(), shop, func(ctx context.Context, q database.Queries) error {
		_, err := q.Exec(ctx,
			`UPDATE business SET client_cancellation_allowed = $2, client_cancellation_limit = $3 WHERE id = $1`,
			shop, allowed, limit)
		return err
	})
	if err != nil {
		t.Fatalf("setSelfService: %v", err)
	}
}

// previousCancellation crea otro turno del MISMO cliente de la fixture (o de otro si
// otherCustomer) y lo deja en `status` resuelto hace daysAgo días.
func (f customerCancelFixture) previousCancellation(t *testing.T, shop database.BusinessID, status string, daysAgo int, otherCustomer bool) {
	t.Helper()
	repo := f.repo.(interface {
		CreateInternal(context.Context, string, booking.CreateInternalInput) (booking.CreateInternalResult, error)
	})
	professional, service := professionalQ1, serviceQ
	if shop == shopR {
		professional, service = professionalR1, serviceR
	}
	suffix := f.suffix + "-prev-" + status + "-" + string(rune('a'+daysAgo%26))
	in := validInput(t, professional, service, f.start.Add(time.Duration(48+daysAgo)*time.Hour), 30, suffix)
	if !otherCustomer {
		var customerID string
		err := f.db.InTenantTx(context.Background(), shop, func(ctx context.Context, q database.Queries) error {
			return q.QueryRow(ctx, `SELECT customer_id FROM appointment WHERE business_id = $1 AND id = $2`, shop, f.appointment).Scan(&customerID)
		})
		if err != nil {
			t.Fatalf("customer_id: %v", err)
		}
		in = booking.CreateInternalInput{
			ProfessionalID: in.ProfessionalID, ServiceID: in.ServiceID, AttendeeName: in.AttendeeName,
			StartsAt: in.StartsAt, EndsAt: in.EndsAt, Origin: in.Origin, Service: in.Service, Actor: in.Actor,
			Customer: booking.CustomerInput{ExistingID: &customerID},
		}
	}
	created, err := repo.CreateInternal(context.Background(), string(shop), in)
	if err != nil {
		t.Fatalf("CreateInternal previa: %v", err)
	}
	err = f.db.InTenantTx(context.Background(), shop, func(ctx context.Context, q database.Queries) error {
		_, err := q.Exec(ctx,
			`UPDATE appointment SET status = $3, created_at = now() - make_interval(days => $4 + 1),
			        resolved_at = now() - make_interval(days => $4)
			  WHERE business_id = $1 AND id = $2`, shop, created.Appointment.ID, status, daysAgo)
		return err
	})
	if err != nil {
		t.Fatalf("resolver turno previo: %v", err)
	}
}

func asRejectedCancellation(t *testing.T, err error) {
	t.Helper()
	if appErr, ok := apperr.As(err); !ok || appErr.Kind != apperr.KindCancellationWindowClosed {
		t.Fatalf("esperaba el rechazo «contacta al negocio», obtuvo %v", err)
	}
}

func intRef(n int) *int { return &n }

// Interruptor apagado: aun dentro de plazo el cliente no cancela por su cuenta y no se toca nada;
// al volver a encenderlo, la misma clave procede.
func TestCancelByCustomer_SelfServiceOff_RejectsEvenWithinDeadline(t *testing.T) {
	f := newCustomerCancelFixture(t)
	f.setSelfService(t, shopQ, false, nil)
	now := f.start.Add(-2 * time.Hour)

	_, err := f.cancel(t, shopQ, f.input(now, ""), "off")
	asRejectedCancellation(t, err)
	f.assertUntouched(t)

	f.setSelfService(t, shopQ, true, nil)
	if _, err := f.cancel(t, shopQ, f.input(now, ""), "off"); err != nil {
		t.Fatalf("encendido otra vez debía proceder: %v", err)
	}
}

// Tope por cliente en 30 días móviles: cuentan las cancelaciones propias (a tiempo o tardías) de ESTE
// cliente; no cuentan las del profesional, las de otro cliente ni las de hace más de 30 días.
func TestCancelByCustomer_ClientLimit_CountsOnlyOwnCancellationsInThirtyDays(t *testing.T) {
	f := newCustomerCancelFixture(t)
	now := f.start.Add(-2 * time.Hour)
	f.setSelfService(t, shopQ, true, intRef(1))

	// Nada cuenta todavía: del profesional, de otro cliente y de hace 31 días.
	f.previousCancellation(t, shopQ, "cancelled_by_professional", 1, false)
	f.previousCancellation(t, shopQ, "cancelled_by_customer", 2, true)
	f.previousCancellation(t, shopQ, "cancelled_by_customer", 31, false)

	// Con N=1 y ninguna cuenta, procede; el cliente se queda con una.
	if _, err := f.cancel(t, shopQ, f.input(now, ""), "limit"); err != nil {
		t.Fatalf("con 0 cancelaciones propias en 30 días y tope 1 debía proceder: %v", err)
	}
}

func TestCancelByCustomer_ClientLimit_RejectsAtTheLimitAndAcceptsBelowIt(t *testing.T) {
	f := newCustomerCancelFixture(t)
	now := f.start.Add(-2 * time.Hour)
	f.setSelfService(t, shopQ, true, intRef(2))

	// Una propia de hace 29 días (cuenta) y una del profesional (no cuenta): 1 < 2, procede.
	f.previousCancellation(t, shopQ, "cancelled_by_customer", 29, false)
	f.previousCancellation(t, shopQ, "cancelled_by_professional", 1, false)
	f.setSelfService(t, shopQ, true, intRef(1))

	// Ya hizo 1 y el tope es 1: se rechaza y no se toca nada.
	_, err := f.cancel(t, shopQ, f.input(now, ""), "at-limit")
	asRejectedCancellation(t, err)
	f.assertUntouched(t)

	// Tope 2: con 1 hecha todavía puede; tope vacío: sin límite.
	f.setSelfService(t, shopQ, true, intRef(2))
	if _, err := f.cancel(t, shopQ, f.input(now, ""), "at-limit"); err != nil {
		t.Fatalf("tope 2 con 1 hecha debía proceder: %v", err)
	}
}

func TestCancelByCustomer_ClientLimit_NullMeansNoLimit(t *testing.T) {
	f := newCustomerCancelFixture(t)
	for d := 1; d <= 5; d++ {
		f.previousCancellation(t, shopQ, "cancelled_by_customer", d, false)
	}
	f.setSelfService(t, shopQ, true, nil)
	if _, err := f.cancel(t, shopQ, f.input(f.start.Add(-2*time.Hour), ""), "nolimit"); err != nil {
		t.Fatalf("sin tope debía proceder: %v", err)
	}
}

// El límite y el interruptor son de cada negocio: apagar la cancelación en uno no toca al otro.
func TestCancelByCustomer_SelfServiceSettings_AreIsolatedPerBusiness(t *testing.T) {
	f := newCustomerCancelFixture(t)
	f.setSelfService(t, shopR, false, intRef(1))
	if _, err := f.cancel(t, shopQ, f.input(f.start.Add(-2*time.Hour), ""), "tenant"); err != nil {
		t.Fatalf("el negocio Q no se ve afectado por la configuración de R: %v", err)
	}
	f.setSelfService(t, shopR, true, nil) // deja R como lo encontró
}
