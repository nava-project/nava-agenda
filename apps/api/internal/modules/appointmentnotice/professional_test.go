package appointmentnotice_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"nava-agenda/internal/modules/appointmentnotice"
)

type proClock struct{ now time.Time }

func (c proClock) Now() time.Time { return c.now }

type proStore struct {
	ctx      appointmentnotice.ProfessionalContext
	items    []appointmentnotice.DigestItem
	finished []appointmentnotice.ProfessionalFinishInput
}

func (s *proStore) Claim(context.Context, int, int, int, time.Time) ([]appointmentnotice.ProfessionalNotice, error) {
	return []appointmentnotice.ProfessionalNotice{{ID: "n1", ClaimToken: "t1", Attempts: 1}}, nil
}
func (s *proStore) Context(context.Context, string, string) (appointmentnotice.ProfessionalContext, bool, error) {
	return s.ctx, true, nil
}
func (s *proStore) DigestItems(context.Context, string, string) ([]appointmentnotice.DigestItem, error) {
	return s.items, nil
}
func (s *proStore) Finish(_ context.Context, in appointmentnotice.ProfessionalFinishInput) (bool, error) {
	s.finished = append(s.finished, in)
	return true, nil
}

type proMailer struct {
	sent []appointmentnotice.ProfessionalMessage
	err  error
}

func (m *proMailer) SendProfessionalNotice(_ context.Context, kind, to, subject, body, business, accent, logo string,
	startsAt time.Time, service, client string, lines [][2]string) error {
	if m.err != nil {
		return m.err
	}
	msg := appointmentnotice.ProfessionalMessage{Kind: kind, To: to, Subject: subject, Body: body, BusinessName: business,
		BrandAccent: accent, LogoPath: logo, StartsAt: startsAt, Service: service, Client: client}
	for _, l := range lines {
		msg.Lines = append(msg.Lines, appointmentnotice.ProfessionalLine{Clock: l[0], Service: l[1]})
	}
	m.sent = append(m.sent, msg)
	return nil
}

var proNow = time.Date(2099, 1, 7, 12, 0, 0, 0, time.UTC) // 7:00 a. m. en Bogotá

func baseContext(kind string) appointmentnotice.ProfessionalContext {
	start := proNow.Add(3 * time.Hour) // 10:00 a. m. en Bogotá
	return appointmentnotice.ProfessionalContext{
		Kind: kind, StateAt: start, AppointmentStatus: "confirmed", StartsAt: start,
		AttendeeName: "Ana Pérez", ServiceName: "Corte", ProfessionalName: "Jhonner",
		RecipientEmail: "jhonner@ejemplo.test", BusinessName: "Vibras", BrandAccent: "emerald",
		Timezone: "America/Bogota", Enabled: true, LeadMinutes: 30,
		LocalDate: time.Date(2099, 1, 7, 0, 0, 0, 0, time.UTC),
	}
}

func run(t *testing.T, c appointmentnotice.ProfessionalContext, items []appointmentnotice.DigestItem, mailErr error) (*proStore, *proMailer) {
	t.Helper()
	store := &proStore{ctx: c, items: items}
	mailer := &proMailer{err: mailErr}
	d := appointmentnotice.NewProfessionalDispatcher(appointmentnotice.ProfessionalDeps{
		Store: store, Mailer: mailer, Clock: proClock{proNow},
	})
	if d.RunOnce(context.Background()) != 1 {
		t.Fatal("debía reclamar un aviso")
	}
	if len(store.finished) != 1 {
		t.Fatalf("debía cerrar el aviso una vez: %+v", store.finished)
	}
	return store, mailer
}

func TestProfessionalDispatcher_SkipReasons(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*appointmentnotice.ProfessionalContext)
		kind   string
		code   string
	}{
		{"apagado", func(c *appointmentnotice.ProfessionalContext) { c.Enabled = false }, "new", appointmentnotice.CodeDisabled},
		{"sin correo", func(c *appointmentnotice.ProfessionalContext) { c.RecipientEmail = "" }, "new", appointmentnotice.CodeNoEmail},
		{"reserva ya no confirmada", func(c *appointmentnotice.ProfessionalContext) { c.AppointmentStatus = "cancelled_by_customer" }, "new", appointmentnotice.CodeNotConfirmed},
		{"cambio de hora de un turno cancelado", func(c *appointmentnotice.ProfessionalContext) { c.AppointmentStatus = "cancelled_by_professional" }, "rescheduled", appointmentnotice.CodeNotConfirmed},
		{"cancelación que ya no lo es", func(c *appointmentnotice.ProfessionalContext) { c.AppointmentStatus = "confirmed" }, "cancelled", appointmentnotice.CodeNotCancelled},
		{"cancelación del equipo no es del cliente", func(c *appointmentnotice.ProfessionalContext) { c.AppointmentStatus = "cancelled_by_professional" }, "cancelled", appointmentnotice.CodeNotCancelled},
		{"recordatorio de la hora vieja", func(c *appointmentnotice.ProfessionalContext) { c.StateAt = c.StartsAt.Add(-time.Hour) }, "reminder", appointmentnotice.CodeSuperseded},
		{"turno ya pasado", func(c *appointmentnotice.ProfessionalContext) {
			c.StartsAt = proNow.Add(-time.Minute)
			c.StateAt = c.StartsAt
		}, "reminder", appointmentnotice.CodePast},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := baseContext(tc.kind)
			tc.mutate(&c)
			store, mailer := run(t, c, nil, nil)
			got := store.finished[0]
			if got.Outcome != appointmentnotice.OutcomeSkipped || got.Code != tc.code {
				t.Fatalf("cierre = %+v, quiero omitido con %s", got, tc.code)
			}
			if len(mailer.sent) != 0 {
				t.Fatalf("no debe enviar nada: %+v", mailer.sent)
			}
		})
	}
}

func TestProfessionalDispatcher_EventMessageUsesCurrentStateAndDefaultText(t *testing.T) {
	_, mailer := run(t, baseContext("new"), nil, nil)
	if len(mailer.sent) != 1 {
		t.Fatalf("enviados = %d", len(mailer.sent))
	}
	m := mailer.sent[0]
	if m.To != "jhonner@ejemplo.test" || m.BrandAccent != "emerald" || m.BusinessName != "Vibras" {
		t.Fatalf("mensaje = %+v", m)
	}
	if !strings.Contains(m.Subject, "Ana Pérez") || !strings.Contains(m.Subject, "10:00 a. m.") ||
		!strings.Contains(m.Body, "Corte") || !strings.Contains(m.Body, "miércoles 7 de enero") {
		t.Fatalf("texto de fábrica sin resolver: %q / %q", m.Subject, m.Body)
	}
	if strings.ContainsAny(m.Subject+m.Body, "{}") {
		t.Fatalf("quedó un marcador sin resolver: %q / %q", m.Subject, m.Body)
	}
}

func TestProfessionalDispatcher_CustomTemplateWins(t *testing.T) {
	c := baseContext("reminder")
	c.TemplateSubject, c.TemplateBody = "En {minutos} min: {cliente}", "{servicio} con {cliente}"
	_, mailer := run(t, c, nil, nil)
	m := mailer.sent[0]
	if m.Subject != "En 30 min: Ana Pérez" || m.Body != "Corte con Ana Pérez" {
		t.Fatalf("plantilla propia = %q / %q", m.Subject, m.Body)
	}
}

func TestProfessionalDispatcher_DigestListsTurnsAndSkipsEmptyDay(t *testing.T) {
	c := baseContext("digest")
	c.AppointmentStatus, c.StartsAt, c.AttendeeName, c.ServiceName = "", time.Time{}, "", ""
	items := []appointmentnotice.DigestItem{
		{StartsAt: proNow.Add(2 * time.Hour), ServiceName: "Corte", AttendeeName: "Ana"},
		{StartsAt: proNow.Add(4 * time.Hour), ServiceName: "Barba", AttendeeName: "Luis"},
	}
	_, mailer := run(t, c, items, nil)
	m := mailer.sent[0]
	if !strings.Contains(m.Subject, "2 turnos") || len(m.Lines) != 2 || m.Lines[0].Clock != "9:00 a. m." || !strings.Contains(m.Lines[1].Service, "Luis") {
		t.Fatalf("resumen = %+v", m)
	}

	store, mailer := run(t, c, nil, nil)
	if store.finished[0].Code != appointmentnotice.CodeEmpty || len(mailer.sent) != 0 {
		t.Fatalf("un día sin turnos no se envía: %+v", store.finished[0])
	}
}

func TestProfessionalDispatcher_ProviderFailures(t *testing.T) {
	store, _ := run(t, baseContext("new"), nil, errors.New("caído"))
	if got := store.finished[0]; got.Outcome != appointmentnotice.OutcomeRetry || got.RetrySeconds != 60 || got.Code != appointmentnotice.CodeProviderUnavailable {
		t.Fatalf("un fallo transitorio se reintenta: %+v", got)
	}
	store, _ = run(t, baseContext("new"), nil, permanentErr{})
	if got := store.finished[0]; got.Outcome != appointmentnotice.OutcomePermanent || got.Code != appointmentnotice.CodeProviderRejected {
		t.Fatalf("un rechazo permanente no se reintenta: %+v", got)
	}
}

// faultyStore falla en el paso indicado: el despachador debe registrar y NO cerrar el aviso con
// un resultado inventado (el lease lo devolverá a la cola).
type faultyStore struct {
	proStore
	claimErr, contextErr, itemsErr, finishErr error
	notFound, lost                            bool
	claims                                    int
}

func (s *faultyStore) Claim(ctx context.Context, a, b, c int, now time.Time) ([]appointmentnotice.ProfessionalNotice, error) {
	s.claims++
	if s.claimErr != nil {
		return nil, s.claimErr
	}
	if s.claims > 1 {
		return nil, nil
	}
	return s.proStore.Claim(ctx, a, b, c, now)
}
func (s *faultyStore) Context(ctx context.Context, id, tok string) (appointmentnotice.ProfessionalContext, bool, error) {
	if s.contextErr != nil || s.notFound {
		return appointmentnotice.ProfessionalContext{}, false, s.contextErr
	}
	return s.proStore.Context(ctx, id, tok)
}
func (s *faultyStore) DigestItems(ctx context.Context, id, tok string) ([]appointmentnotice.DigestItem, error) {
	if s.itemsErr != nil {
		return nil, s.itemsErr
	}
	return s.proStore.DigestItems(ctx, id, tok)
}
func (s *faultyStore) Finish(ctx context.Context, in appointmentnotice.ProfessionalFinishInput) (bool, error) {
	if s.finishErr != nil {
		return false, s.finishErr
	}
	if s.lost {
		return false, nil
	}
	return s.proStore.Finish(ctx, in)
}

func runFaulty(s *faultyStore) *proMailer {
	mailer := &proMailer{}
	d := appointmentnotice.NewProfessionalDispatcher(appointmentnotice.ProfessionalDeps{
		Store: s, Mailer: mailer, Clock: proClock{proNow},
	})
	d.RunOnce(context.Background())
	return mailer
}

func TestProfessionalDispatcher_StoreFailuresNeverInventAnOutcome(t *testing.T) {
	boom := errors.New("base caída")
	digest := baseContext("digest")
	digest.StartsAt = time.Time{}
	cases := map[string]*faultyStore{
		"reclamo":         {claimErr: boom},
		"contexto":        {proStore: proStore{ctx: baseContext("new")}, contextErr: boom},
		"sin reclamación": {proStore: proStore{ctx: baseContext("new")}, notFound: true},
		"resumen":         {proStore: proStore{ctx: digest}, itemsErr: boom},
		"cierre":          {proStore: proStore{ctx: baseContext("new")}, finishErr: boom},
		"reclamo perdido": {proStore: proStore{ctx: baseContext("new")}, lost: true},
	}
	for name, s := range cases {
		runFaulty(s)
		if len(s.finished) != 0 {
			t.Errorf("%s: no debía quedar un cierre registrado: %+v", name, s.finished)
		}
	}
}

func TestProfessionalDispatcher_InvalidTimezoneIsPermanent(t *testing.T) {
	c := baseContext("new")
	c.Timezone = "No/Existe"
	store, mailer := run(t, c, nil, nil)
	if store.finished[0].Outcome != appointmentnotice.OutcomePermanent || len(mailer.sent) != 0 {
		t.Fatalf("una zona inválida no se reintenta: %+v", store.finished[0])
	}
}

func TestProfessionalDispatcher_DigestWithOneTurnSaysSingular(t *testing.T) {
	c := baseContext("digest")
	c.StartsAt = time.Time{}
	_, mailer := run(t, c, []appointmentnotice.DigestItem{{StartsAt: proNow.Add(2 * time.Hour), ServiceName: "Corte"}}, nil)
	if !strings.Contains(mailer.sent[0].Subject, "1 turno") || strings.Contains(mailer.sent[0].Subject, "1 turnos") {
		t.Fatalf("asunto = %q", mailer.sent[0].Subject)
	}
}

// signalStore avisa por un canal cuando se cierra el primer aviso: la prueba no lee el estado
// del almacén mientras el despachador lo escribe.
type signalStore struct {
	faultyStore
	closed chan struct{}
	once   sync.Once
}

func (s *signalStore) Finish(ctx context.Context, in appointmentnotice.ProfessionalFinishInput) (bool, error) {
	ok, err := s.faultyStore.Finish(ctx, in)
	s.once.Do(func() { close(s.closed) })
	return ok, err
}

func TestProfessionalDispatcher_RunStopsWithItsContext(t *testing.T) {
	store := &signalStore{faultyStore: faultyStore{proStore: proStore{ctx: baseContext("new")}}, closed: make(chan struct{})}
	d := appointmentnotice.NewProfessionalDispatcher(appointmentnotice.ProfessionalDeps{
		Store: store, Mailer: &proMailer{}, Clock: proClock{proNow},
		Config: appointmentnotice.Config{BatchSize: 1, LeaseSeconds: 60, MaxAttempts: 3, PollInterval: time.Millisecond, SendTimeout: time.Second},
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.Run(ctx); close(done) }()
	select {
	case <-store.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("debía procesar el aviso")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run debía terminar al cancelar su contexto")
	}
}
