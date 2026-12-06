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
	delivery appointmentnotice.ProfessionalDelivery // cero = correo, nada enviado antes
	finished []appointmentnotice.ProfessionalFinishInput
	marked   []string
	markErr  error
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
func (s *proStore) Delivery(context.Context, string, string) (appointmentnotice.ProfessionalDelivery, bool, error) {
	return s.delivery, true, nil
}
func (s *proStore) ChannelSent(_ context.Context, _, _, channel string) error {
	s.marked = append(s.marked, channel)
	return s.markErr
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
	claimErr, contextErr, itemsErr, finishErr, deliveryErr error
	notFound, lost                                         bool
	claims                                                 int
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
func (s *faultyStore) Delivery(ctx context.Context, id, tok string) (appointmentnotice.ProfessionalDelivery, bool, error) {
	if s.deliveryErr != nil {
		return appointmentnotice.ProfessionalDelivery{}, false, s.deliveryErr
	}
	return s.proStore.Delivery(ctx, id, tok)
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
		"entrega":         {proStore: proStore{ctx: baseContext("new")}, deliveryErr: boom},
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

// --- WhatsApp como segundo canal (DEC-200) ---

type proWhatsApp struct {
	sent   []waCall
	errs   []error // un error por llamada, en orden; vacío = éxito
	called int
}

type waCall struct {
	kind, phone string
	params      []string
}

func (w *proWhatsApp) SendProfessionalWhatsApp(_ context.Context, kind, phone string, params []string) error {
	w.called++
	if len(w.errs) >= w.called && w.errs[w.called-1] != nil {
		return w.errs[w.called-1]
	}
	w.sent = append(w.sent, waCall{kind, phone, params})
	return nil
}

func runChannels(t *testing.T, c appointmentnotice.ProfessionalContext, dl appointmentnotice.ProfessionalDelivery,
	items []appointmentnotice.DigestItem, mailErr error, wa *proWhatsApp) (*proStore, *proMailer) {
	t.Helper()
	store := &proStore{ctx: c, items: items, delivery: dl}
	mailer := &proMailer{err: mailErr}
	deps := appointmentnotice.ProfessionalDeps{Store: store, Mailer: mailer, Clock: proClock{proNow}}
	if wa != nil {
		deps.WhatsApp = wa
	}
	if appointmentnotice.NewProfessionalDispatcher(deps).RunOnce(context.Background()) != 1 || len(store.finished) != 1 {
		t.Fatalf("debía reclamar y cerrar un aviso: %+v", store.finished)
	}
	return store, mailer
}

func TestProfessionalDispatcher_WhatsAppOnlySendsTheTemplateAndNoEmail(t *testing.T) {
	wa := &proWhatsApp{}
	dl := appointmentnotice.ProfessionalDelivery{Channel: appointmentnotice.ChannelWhatsApp, RecipientPhone: "+573001112233"}
	store, mailer := runChannels(t, baseContext("new"), dl, nil, nil, wa)
	if len(mailer.sent) != 0 || len(wa.sent) != 1 {
		t.Fatalf("correo=%d whatsapp=%d", len(mailer.sent), len(wa.sent))
	}
	got := wa.sent[0]
	want := []string{"Jhonner", "Ana Pérez", "Corte", "hoy a las 10:00 a. m.", "Vibras"}
	if got.kind != "new" || got.phone != "+573001112233" || strings.Join(got.params, "|") != strings.Join(want, "|") {
		t.Fatalf("envío inesperado: %+v", got)
	}
	if f := store.finished[0]; f.Outcome != appointmentnotice.OutcomeSent || len(store.marked) != 1 || store.marked[0] != "whatsapp" {
		t.Fatalf("cierre=%+v marcados=%v", f, store.marked)
	}
}

func TestProfessionalDispatcher_BothSendsEmailAndWhatsApp(t *testing.T) {
	wa := &proWhatsApp{}
	dl := appointmentnotice.ProfessionalDelivery{Channel: appointmentnotice.ChannelBoth, RecipientPhone: "+573001112233"}
	store, mailer := runChannels(t, baseContext("new"), dl, nil, nil, wa)
	if len(mailer.sent) != 1 || len(wa.sent) != 1 {
		t.Fatalf("correo=%d whatsapp=%d", len(mailer.sent), len(wa.sent))
	}
	if store.finished[0].Outcome != appointmentnotice.OutcomeSent || strings.Join(store.marked, ",") != "email,whatsapp" {
		t.Fatalf("cierre=%+v marcados=%v", store.finished[0], store.marked)
	}
}

func TestProfessionalDispatcher_BothRetryDoesNotRepeatTheChannelThatArrived(t *testing.T) {
	// Primer intento: el correo sale y WhatsApp falla de forma transitoria → reintento.
	wa := &proWhatsApp{errs: []error{errors.New("límite de Meta")}}
	dl := appointmentnotice.ProfessionalDelivery{Channel: appointmentnotice.ChannelBoth, RecipientPhone: "+573001112233"}
	store, mailer := runChannels(t, baseContext("new"), dl, nil, nil, wa)
	if f := store.finished[0]; f.Outcome != appointmentnotice.OutcomeRetry || f.Code != appointmentnotice.CodeProviderUnavailable {
		t.Fatalf("la falla de un canal pendiente se reintenta: %+v", f)
	}
	if len(mailer.sent) != 1 || strings.Join(store.marked, ",") != "email" {
		t.Fatalf("el correo debía salir y quedar marcado: correo=%d marcados=%v", len(mailer.sent), store.marked)
	}
	// Reintento: el correo ya constaba; solo sale WhatsApp.
	dl.EmailSent = true
	wa2 := &proWhatsApp{}
	store, mailer = runChannels(t, baseContext("new"), dl, nil, nil, wa2)
	if len(mailer.sent) != 0 || len(wa2.sent) != 1 || store.finished[0].Outcome != appointmentnotice.OutcomeSent {
		t.Fatalf("el reintento no debe repetir el correo: correo=%d whatsapp=%d cierre=%+v", len(mailer.sent), len(wa2.sent), store.finished[0])
	}
}

func TestProfessionalDispatcher_BothOutcomeRules(t *testing.T) {
	phone := "+573001112233"
	both := appointmentnotice.ProfessionalDelivery{Channel: appointmentnotice.ChannelBoth, RecipientPhone: phone}
	cases := []struct {
		name    string
		mailErr error
		waErr   error
		dl      appointmentnotice.ProfessionalDelivery
		want    string
		code    string
	}{
		{"uno enviado y el otro rechazado cuenta como enviado", nil, permanentErr{}, both, appointmentnotice.OutcomeSent, ""},
		{"los dos rechazados es permanente", permanentErr{}, permanentErr{}, both, appointmentnotice.OutcomePermanent, appointmentnotice.CodeProviderRejected},
		{"uno rechazado y el otro por reintentar se reintenta", permanentErr{}, errors.New("caído"), both, appointmentnotice.OutcomeRetry, appointmentnotice.CodeProviderUnavailable},
		{"los dos ya habían salido cierra como enviado", nil, nil, appointmentnotice.ProfessionalDelivery{
			Channel: appointmentnotice.ChannelBoth, RecipientPhone: phone, EmailSent: true, WhatsAppSent: true}, appointmentnotice.OutcomeSent, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wa := &proWhatsApp{errs: []error{tc.waErr}}
			store, _ := runChannels(t, baseContext("new"), tc.dl, nil, tc.mailErr, wa)
			if f := store.finished[0]; f.Outcome != tc.want || f.Code != tc.code {
				t.Fatalf("cierre = %+v, quiero %s/%s", f, tc.want, tc.code)
			}
		})
	}
}

func TestProfessionalDispatcher_ChannelSkipReasons(t *testing.T) {
	phone := "+573001112233"
	cases := []struct {
		name string
		dl   appointmentnotice.ProfessionalDelivery
		mut  func(*appointmentnotice.ProfessionalContext)
		wa   bool
		code string
	}{
		{"WhatsApp sin teléfono y sin correo", appointmentnotice.ProfessionalDelivery{Channel: appointmentnotice.ChannelWhatsApp},
			func(c *appointmentnotice.ProfessionalContext) { c.RecipientEmail = "" }, true, appointmentnotice.CodeNoPhone},
		{"WhatsApp con la bandera apagada y sin correo", appointmentnotice.ProfessionalDelivery{Channel: appointmentnotice.ChannelWhatsApp, RecipientPhone: phone},
			func(c *appointmentnotice.ProfessionalContext) { c.RecipientEmail = "" }, false, appointmentnotice.CodeChannelUnavailable},
		{"ambos sin ningún contacto", appointmentnotice.ProfessionalDelivery{Channel: appointmentnotice.ChannelBoth},
			func(c *appointmentnotice.ProfessionalContext) { c.RecipientEmail = "" }, true, appointmentnotice.CodeNoEmail},
		{"correo sin correo aunque haya teléfono", appointmentnotice.ProfessionalDelivery{Channel: appointmentnotice.ChannelEmail, RecipientPhone: phone},
			func(c *appointmentnotice.ProfessionalContext) { c.RecipientEmail = "" }, true, appointmentnotice.CodeNoEmail},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := baseContext("new")
			if tc.mut != nil {
				tc.mut(&c)
			}
			var wa *proWhatsApp
			if tc.wa {
				wa = &proWhatsApp{}
			}
			store, mailer := runChannels(t, c, tc.dl, nil, nil, wa)
			if f := store.finished[0]; f.Outcome != appointmentnotice.OutcomeSkipped || f.Code != tc.code {
				t.Fatalf("cierre = %+v, quiero omitido con %s", f, tc.code)
			}
			if len(mailer.sent) != 0 || (wa != nil && len(wa.sent) != 0) {
				t.Fatal("no debe enviar nada")
			}
		})
	}
}

func TestProfessionalDispatcher_BothWithTheFlagOffFallsBackToEmail(t *testing.T) {
	dl := appointmentnotice.ProfessionalDelivery{Channel: appointmentnotice.ChannelBoth, RecipientPhone: "+573001112233"}
	store, mailer := runChannels(t, baseContext("new"), dl, nil, nil, nil)
	if len(mailer.sent) != 1 || store.finished[0].Outcome != appointmentnotice.OutcomeSent {
		t.Fatalf("sin WhatsApp encendido «ambos» debe salir al menos por correo: %+v", store.finished[0])
	}
}

func TestProfessionalDispatcher_ChannelSentFailureStillClosesAsSent(t *testing.T) {
	store := &proStore{ctx: baseContext("new"), markErr: errors.New("base caída")}
	d := appointmentnotice.NewProfessionalDispatcher(appointmentnotice.ProfessionalDeps{
		Store: store, Mailer: &proMailer{}, Clock: proClock{proNow}})
	d.RunOnce(context.Background())
	if len(store.finished) != 1 || store.finished[0].Outcome != appointmentnotice.OutcomeSent {
		t.Fatalf("un marcador que falla no debe perder el aviso ya enviado: %+v", store.finished)
	}
}

func TestBuildProfessionalWhatsApp_KindsAndDigest(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	c := baseContext("reminder")
	got := appointmentnotice.BuildProfessionalWhatsApp(c, nil, loc, proNow)
	if len(got) != 5 || got[0] != "Jhonner" || got[4] != "Vibras" {
		t.Fatalf("parámetros de un aviso de turno: %q", got)
	}
	d := baseContext("digest")
	at := func(h, m int) time.Time { return time.Date(2099, 1, 7, h, m, 0, 0, time.UTC) }
	// 14:00Z = 9:00 a. m. en Bogotá (UTC-5).
	cases := []struct {
		name  string
		items []appointmentnotice.DigestItem
		count string
		span  string
	}{
		{"dos turnos: del inicio del primero al fin del último",
			[]appointmentnotice.DigestItem{
				{StartsAt: at(14, 0), EndsAt: at(14, 30)},
				{StartsAt: at(22, 30), EndsAt: at(23, 0)},
			}, "2 turnos", "9:00 a. m. y 6:00 p. m."},
		// «entre las {{5}}» no puede leerse con una hora sola (#896): un turno de 30 min da un rango.
		{"un solo turno: «1 turno» y su inicio y su fin",
			[]appointmentnotice.DigestItem{{StartsAt: at(14, 0), EndsAt: at(14, 30)}},
			"1 turno", "9:00 a. m. y 9:30 a. m."},
		// Dos turnos pueden solaparse: el fin del día es el que llega más tarde, no el del último
		// por hora de inicio.
		{"turnos solapados: el fin mayor, no el del último por inicio",
			[]appointmentnotice.DigestItem{
				{StartsAt: at(14, 0), EndsAt: at(20, 0)},
				{StartsAt: at(15, 0), EndsAt: at(15, 30)},
			}, "2 turnos", "9:00 a. m. y 3:00 p. m."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := appointmentnotice.BuildProfessionalWhatsApp(d, tc.items, loc, proNow)
			want := []string{"Jhonner", "miércoles 7 de enero", "Vibras", tc.count, tc.span}
			if strings.Join(got, "|") != strings.Join(want, "|") {
				t.Fatalf("parámetros del resumen = %q, quería %q", got, want)
			}
		})
	}
}

// Quien eligió solo WhatsApp y tiene correo no se queda sin el aviso (DEC-200).
func TestProfessionalDispatcher_WhatsAppOnlyFallsBackToEmail(t *testing.T) {
	waOnly := appointmentnotice.ProfessionalDelivery{Channel: appointmentnotice.ChannelWhatsApp, RecipientPhone: "+573001112233"}
	cases := []struct {
		name     string
		dl       appointmentnotice.ProfessionalDelivery
		wa       *proWhatsApp
		attempts int // 0 = el de la cola de prueba (1)
		mailErr  error
		email    int
		outcome  string
	}{
		{"bandera apagada", waOnly, nil, 0, nil, 1, appointmentnotice.OutcomeSent},
		{"sin teléfono", appointmentnotice.ProfessionalDelivery{Channel: appointmentnotice.ChannelWhatsApp}, &proWhatsApp{}, 0, nil, 1, appointmentnotice.OutcomeSent},
		{"Meta rechaza la plantilla", waOnly, &proWhatsApp{errs: []error{permanentErr{}}}, 0, nil, 1, appointmentnotice.OutcomeSent},
		{"falla transitoria que aún se reintenta", waOnly, &proWhatsApp{errs: []error{errors.New("caído")}}, 0, nil, 0, appointmentnotice.OutcomeRetry},
		{"falla transitoria en el último intento", waOnly, &proWhatsApp{errs: []error{errors.New("caído")}}, 5, nil, 1, appointmentnotice.OutcomeSent},
		{"Meta rechaza y el correo falla igual", waOnly, &proWhatsApp{errs: []error{permanentErr{}}}, 0, permanentErr{}, 0, appointmentnotice.OutcomePermanent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &proStore{ctx: baseContext("new"), delivery: tc.dl}
			mailer := &proMailer{err: tc.mailErr}
			deps := appointmentnotice.ProfessionalDeps{Store: store, Mailer: mailer, Clock: proClock{proNow}}
			if tc.wa != nil {
				deps.WhatsApp = tc.wa
			}
			d := appointmentnotice.NewProfessionalDispatcher(deps)
			n := appointmentnotice.ProfessionalNotice{ID: "n1", ClaimToken: "t1", Attempts: 1}
			if tc.attempts > 0 {
				n.Attempts = tc.attempts
			}
			d.Process(context.Background(), n)
			if len(store.finished) != 1 || store.finished[0].Outcome != tc.outcome {
				t.Fatalf("cierre = %+v, quiero %s", store.finished, tc.outcome)
			}
			if len(mailer.sent) != tc.email {
				t.Fatalf("correos = %d, quería %d", len(mailer.sent), tc.email)
			}
			if tc.email == 1 && (len(store.marked) == 0 || store.marked[len(store.marked)-1] != "email") {
				t.Fatalf("el correo de respaldo debe quedar marcado: %v", store.marked)
			}
		})
	}
}
