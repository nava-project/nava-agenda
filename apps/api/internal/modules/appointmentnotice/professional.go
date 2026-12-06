package appointmentnotice

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"nava-agenda/internal/platform/clock"
	"nava-agenda/internal/platform/noticetext"
)

// Avisos a quien atiende por correo y, con la bandera encendida, por WhatsApp (DEC-198, DEC-200): reserva nueva, cancelación y cambio de
// hora hechos por el cliente, aviso previo por turno y resumen diario. Viven en una cola
// hermana (`professional_notice`) y no en `appointment_notice`: el resumen no pertenece a
// ningún turno y los avisos al cliente quedan intactos. El patrón es el mismo: reclamo con
// lease, contexto con el estado VIGENTE, cierre por CAS y evidencia sin datos de contacto.

// Códigos de omisión propios de los avisos al profesional.
const (
	CodeDisabled = "disabled"
	CodeEmpty    = "empty"
)

// ProfessionalNotice es un aviso al profesional reclamado de la cola.
type ProfessionalNotice struct {
	ID         string
	ClaimToken string
	Attempts   int
}

// ProfessionalContext es lo mínimo para redactar UN aviso con el estado vigente. El correo
// del profesional y el nombre del cliente son datos personales: solo viajan hasta el puerto
// de envío y nunca a logs ni evidencia (RN-DAT-02).
type ProfessionalContext struct {
	Kind              string
	StateAt           time.Time
	LocalDate         time.Time // día civil del resumen (UTC a medianoche)
	AppointmentStatus string
	StartsAt          time.Time
	AttendeeName      string
	ServiceName       string
	ProfessionalName  string
	RecipientEmail    string
	BusinessName      string
	BrandAccent       string
	LogoPath          string
	Timezone          string
	Enabled           bool
	LeadMinutes       int
	TemplateSubject   string
	TemplateBody      string
}

// Canales de los avisos al profesional (valores de `professional_notice_setting.channel`).
const (
	ChannelEmail    = "email"
	ChannelWhatsApp = "whatsapp"
	ChannelBoth     = "both"
)

// ProfessionalDelivery dice por dónde se avisa a UN profesional y qué canal ya salió. El teléfono
// es dato personal: solo viaja hasta el envío (RN-DAT-02). Un Channel vacío rige como correo.
type ProfessionalDelivery struct {
	Channel        string
	RecipientPhone string
	EmailSent      bool
	WhatsAppSent   bool
}

func (d ProfessionalDelivery) wantsEmail() bool { return d.Channel != ChannelWhatsApp }
func (d ProfessionalDelivery) wantsWhatsApp() bool {
	return d.Channel == ChannelWhatsApp || d.Channel == ChannelBoth
}

// DigestItem es un turno del resumen diario.
type DigestItem struct {
	StartsAt time.Time
	// EndsAt es el fin del turno (#896): el rango del resumen por WhatsApp acaba en el fin del
	// último turno, no en su inicio.
	EndsAt       time.Time
	ServiceName  string
	AttendeeName string
}

// ProfessionalFinishInput cierra un aviso con CAS sobre su claim_token.
type ProfessionalFinishInput struct {
	NoticeID     string
	ClaimToken   string
	Outcome      string
	Code         string
	RetrySeconds int
	MaxAttempts  int
	Now          time.Time
}

// ProfessionalStore es el puerto de persistencia del worker para esta cola.
type ProfessionalStore interface {
	// Claim programa los resúmenes vencidos y reclama un lote.
	Claim(ctx context.Context, limit, leaseSeconds, maxAttempts int, now time.Time) ([]ProfessionalNotice, error)
	// Context devuelve found=false cuando la reclamación ya no es vigente.
	Context(ctx context.Context, noticeID, claimToken string) (ProfessionalContext, bool, error)
	DigestItems(ctx context.Context, noticeID, claimToken string) ([]DigestItem, error)
	// Delivery devuelve el canal, el teléfono y los canales ya enviados; found=false cuando la
	// reclamación ya no es vigente.
	Delivery(ctx context.Context, noticeID, claimToken string) (ProfessionalDelivery, bool, error)
	// ChannelSent marca el canal («email» o «whatsapp») como enviado apenas sale, para que un
	// reintento de «ambos» no repita el que sí llegó.
	ChannelSent(ctx context.Context, noticeID, claimToken, channel string) error
	Finish(ctx context.Context, in ProfessionalFinishInput) (bool, error)
}

// ProfessionalLine es una fila de la lista de turnos del resumen, ya redactada.
type ProfessionalLine struct {
	Clock   string
	Service string
	Client  string
}

func (l ProfessionalLine) pair() [2]string {
	text := l.Service
	if l.Client != "" {
		text += " · " + l.Client
	}
	return [2]string{l.Clock, text}
}

// ProfessionalMessage es el correo ya redactado (texto con los marcadores resueltos).
// El adaptador solo lo viste con la marca del negocio.
type ProfessionalMessage struct {
	Kind         string
	To           string
	Subject      string
	Body         string
	BusinessName string
	BrandAccent  string
	LogoPath     string
	// StartsAt, Service y Client describen el turno al que se refiere el aviso; vacíos en el
	// resumen. StartsAt va en la zona del negocio.
	StartsAt time.Time
	Service  string
	Client   string
	// Lines solo lo lleva el resumen diario.
	Lines []ProfessionalLine
}

// ProfessionalMailer envía el correo al profesional. El adaptador de Resend del paquete
// notification lo satisface de forma estructural (por eso solo recibe tipos primitivos):
// viste el texto ya redactado con la marca del negocio. startsAt llega en la zona del
// negocio y va a cero en el resumen, cuyas filas (hora, texto) vienen en lines. Un error
// nunca debe incluir el destinatario (RN-DAT-02); si implementa `Permanent() bool` y
// devuelve true, el rechazo no se reintenta.
type ProfessionalMailer interface {
	SendProfessionalNotice(
		ctx context.Context,
		kind, to, subject, body, businessName, brandAccent, logoPath string,
		startsAt time.Time, service, client string, lines [][2]string,
	) error
}

// ProfessionalWhatsAppSender envía el aviso por WhatsApp con la plantilla aprobada por Meta del
// tipo kind; params va en el orden {{1}}…{{n}} de su cuerpo (ver BuildProfessionalWhatsApp). El
// adaptador de Meta del paquete notification lo satisface de forma estructural. Un error nunca
// debe incluir el teléfono (RN-DAT-02); si implementa `Permanent() bool` y devuelve true, el
// rechazo no se reintenta.
type ProfessionalWhatsAppSender interface {
	SendProfessionalWhatsApp(ctx context.Context, kind, phoneE164 string, params []string) error
}

// ProfessionalDispatcher consume la cola de avisos al profesional.
type ProfessionalDispatcher struct {
	store    ProfessionalStore
	mailer   ProfessionalMailer
	whatsapp ProfessionalWhatsAppSender
	clock    clock.Clock
	cfg      Config
	log      *slog.Logger
}

// ProfessionalDeps son las dependencias del despachador.
type ProfessionalDeps struct {
	Store  ProfessionalStore
	Mailer ProfessionalMailer
	// WhatsApp es nil cuando la bandera de WhatsApp está apagada o falta la configuración de
	// Meta: el despachador avisa solo por correo.
	WhatsApp ProfessionalWhatsAppSender
	Clock    clock.Clock
	Config   Config
	Logger   *slog.Logger
}

// NewProfessionalDispatcher construye el despachador.
func NewProfessionalDispatcher(deps ProfessionalDeps) *ProfessionalDispatcher {
	logger := deps.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	cfg := deps.Config
	if cfg.BatchSize == 0 {
		cfg = DefaultConfig()
	}
	return &ProfessionalDispatcher{store: deps.Store, mailer: deps.Mailer, whatsapp: deps.WhatsApp, clock: deps.Clock, cfg: cfg, log: logger}
}

// Run procesa la cola hasta que ctx termina.
func (d *ProfessionalDispatcher) Run(ctx context.Context) {
	for {
		processed := d.RunOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if processed > 0 {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(d.cfg.PollInterval):
		}
	}
}

// RunOnce reclama un lote y lo procesa. Devuelve cuántos avisos reclamó.
func (d *ProfessionalDispatcher) RunOnce(ctx context.Context) int {
	notices, err := d.store.Claim(ctx, d.cfg.BatchSize, d.cfg.LeaseSeconds, d.cfg.MaxAttempts, d.clock.Now())
	if err != nil {
		d.log.Error("professional_notice.worker.claim_failed", "error", err)
		return 0
	}
	for _, n := range notices {
		if ctx.Err() != nil {
			return len(notices)
		}
		d.Process(ctx, n)
	}
	return len(notices)
}

// professionalSkipReason decide, con el estado VIGENTE, si el aviso ya no debe enviarse
// (RN-REC-02, RN-REC-03). Al ser función del estado y no del momento en que se encoló, un
// reintento o una ejecución fuera de orden nunca avisa algo viejo.
func professionalSkipReason(c ProfessionalContext, now time.Time) string {
	switch {
	case !c.Enabled:
		return CodeDisabled
	case c.Kind == string(noticetext.KindDigest):
		return ""
	case c.Kind == string(noticetext.KindCancelled) && c.AppointmentStatus != "cancelled_by_customer":
		return CodeNotCancelled
	case c.Kind != string(noticetext.KindCancelled) && c.AppointmentStatus != "confirmed":
		return CodeNotConfirmed
	case c.Kind == string(noticetext.KindReminder) && !c.StateAt.Equal(c.StartsAt):
		// El turno cambió de hora: el recordatorio vigente lo programó el cambio.
		return CodeSuperseded
	case !c.StartsAt.After(now):
		return CodePast
	}
	return ""
}

// professionalRecipients decide por qué canales se avisa ahora. Un canal solo cuenta si la
// persona lo eligió, tiene su contacto y, en el caso de WhatsApp, el despliegue lo tiene
// encendido. Quien eligió solo WhatsApp y no puede recibirlo (bandera apagada o sin teléfono) y
// tiene correo de avisos lo recibe por correo: nadie se queda sin avisos sin enterarse. La causa de
// omisión dice el contacto que falta.
func (d *ProfessionalDispatcher) professionalRecipients(c ProfessionalContext, dl ProfessionalDelivery) (email, whatsapp bool, skip string) {
	email = dl.wantsEmail() && c.RecipientEmail != ""
	whatsapp = dl.wantsWhatsApp() && dl.RecipientPhone != "" && d.whatsapp != nil
	if !email && !whatsapp && c.RecipientEmail != "" {
		return true, false, ""
	}
	if email || whatsapp {
		return email, whatsapp, ""
	}
	switch {
	case dl.wantsWhatsApp() && d.whatsapp == nil && !dl.wantsEmail():
		return false, false, CodeChannelUnavailable
	case dl.wantsWhatsApp() && !dl.wantsEmail():
		return false, false, CodeNoPhone
	}
	return false, false, CodeNoEmail
}

// Process envía UN aviso reclamado y lo cierra por CAS. Si la reclamación se perdió, no
// escribe nada.
func (d *ProfessionalDispatcher) Process(ctx context.Context, n ProfessionalNotice) {
	c, found, err := d.store.Context(ctx, n.ID, n.ClaimToken)
	if err != nil {
		d.log.Error("professional_notice.context_failed", "notice_id", n.ID, "error", err)
		return
	}
	if !found {
		return
	}
	dl, found, err := d.store.Delivery(ctx, n.ID, n.ClaimToken)
	if err != nil {
		d.log.Error("professional_notice.delivery_failed", "notice_id", n.ID, "error", err)
		return
	}
	if !found {
		return
	}
	now := d.clock.Now()
	in := ProfessionalFinishInput{NoticeID: n.ID, ClaimToken: n.ClaimToken, MaxAttempts: d.cfg.MaxAttempts, Now: now}

	viaEmail, viaWhatsApp, noRecipient := d.professionalRecipients(c, dl)
	reason := ""
	switch {
	case !c.Enabled:
		reason = CodeDisabled
	case noRecipient != "":
		reason = noRecipient
	default:
		reason = professionalSkipReason(c, now)
	}
	if reason != "" {
		in.Outcome, in.Code = OutcomeSkipped, reason
		d.finish(ctx, n, in)
		return
	}
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		in.Outcome, in.Code = OutcomePermanent, CodeInvalidTimezone
		d.finish(ctx, n, in)
		return
	}

	var items []DigestItem
	if c.Kind == string(noticetext.KindDigest) {
		items, err = d.store.DigestItems(ctx, n.ID, n.ClaimToken)
		if err != nil {
			d.log.Error("professional_notice.digest_items_failed", "notice_id", n.ID, "error", err)
			return
		}
		if len(items) == 0 {
			// Un día sin turnos no merece aviso.
			in.Outcome, in.Code = OutcomeSkipped, CodeEmpty
			d.finish(ctx, n, in)
			return
		}
	}

	// Cada canal se envía solo si no salió antes y se marca apenas sale: un reintento por la
	// falla de uno no repite el otro. Resultado: reintento si algún canal pendiente falló de
	// forma transitoria; enviado si al menos uno salió (ahora o antes); permanente si todos los
	// pendientes fueron rechazados.
	var res channelResults
	if viaEmail {
		d.deliver(ctx, n, &res, ChannelEmail, dl.EmailSent, func() error { return d.sendEmail(ctx, c, items, loc) })
	}
	if viaWhatsApp {
		var wa channelResults
		d.deliver(ctx, n, &wa, ChannelWhatsApp, dl.WhatsAppSent, func() error { return d.sendWhatsApp(ctx, c, dl, items, loc, now) })
		// Quien eligió solo WhatsApp y tiene correo de avisos no se queda sin el aviso: si Meta lo
		// rechaza (plantilla sin aprobar, número inválido) o se agotan los reintentos, sale por correo.
		lastAttempt := n.Attempts >= d.cfg.MaxAttempts
		if !dl.wantsEmail() && !wa.sent && c.RecipientEmail != "" && !viaEmail &&
			(wa.rejected || (wa.retry && lastAttempt)) {
			wa = channelResults{}
			d.deliver(ctx, n, &wa, ChannelEmail, dl.EmailSent, func() error { return d.sendEmail(ctx, c, items, loc) })
		}
		res.sent, res.retry, res.rejected = res.sent || wa.sent, res.retry || wa.retry, res.rejected || wa.rejected
	}
	switch {
	case res.retry:
		in.Outcome, in.Code, in.RetrySeconds = OutcomeRetry, CodeProviderUnavailable, retryAfterSeconds(n.Attempts)
	case res.sent:
		in.Outcome = OutcomeSent
	case res.rejected:
		in.Outcome, in.Code = OutcomePermanent, CodeProviderRejected
	}
	d.finish(ctx, n, in)
}

// channelResults acumula lo ocurrido en los canales de un mismo aviso.
type channelResults struct{ sent, retry, rejected bool }

// deliver envía por un canal (salvo que ya haya salido) y acumula el resultado.
func (d *ProfessionalDispatcher) deliver(ctx context.Context, n ProfessionalNotice, res *channelResults,
	channel string, already bool, send func() error) {
	if already {
		res.sent = true
		return
	}
	switch err := send(); {
	case err == nil:
		res.sent = true
		if err := d.store.ChannelSent(context.WithoutCancel(ctx), n.ID, n.ClaimToken, channel); err != nil {
			// Si no queda marcado, un reintento por otro canal podría repetir este; se acepta
			// antes que perder el aviso.
			d.log.Error("professional_notice.channel_sent_failed", "notice_id", n.ID, "channel", channel, "error", err)
		}
	case isPermanent(err):
		res.rejected = true
	default:
		res.retry = true
	}
}

func (d *ProfessionalDispatcher) sendEmail(ctx context.Context, c ProfessionalContext, items []DigestItem, loc *time.Location) error {
	msg := BuildProfessionalMessage(c, items, loc)
	sendCtx, cancel := context.WithTimeout(ctx, d.cfg.SendTimeout)
	defer cancel()
	lines := make([][2]string, 0, len(msg.Lines))
	for _, l := range msg.Lines {
		lines = append(lines, l.pair())
	}
	return d.mailer.SendProfessionalNotice(sendCtx, msg.Kind, msg.To, msg.Subject, msg.Body,
		msg.BusinessName, msg.BrandAccent, msg.LogoPath, msg.StartsAt, msg.Service, msg.Client, lines)
}

func (d *ProfessionalDispatcher) sendWhatsApp(ctx context.Context, c ProfessionalContext, dl ProfessionalDelivery,
	items []DigestItem, loc *time.Location, now time.Time) error {
	sendCtx, cancel := context.WithTimeout(ctx, d.cfg.SendTimeout)
	defer cancel()
	return d.whatsapp.SendProfessionalWhatsApp(sendCtx, c.Kind, dl.RecipientPhone,
		BuildProfessionalWhatsApp(c, items, loc, now))
}

// BuildProfessionalWhatsApp arma los parámetros {{1}}…{{5}} de la plantilla aprobada por Meta.
// El orden es el contrato con el texto aprobado (ver el runbook de despliegue):
//   - reserva nueva, cancelación, cambio de hora y aviso previo: profesional, cliente, servicio,
//     cuándo («hoy a las 3:30 p. m.») y negocio;
//   - resumen del día: profesional, día («lunes 7 de diciembre»), negocio, cuántos turnos
//     («3 turnos», «1 turno») y el rango («9:00 a. m. y 5:30 p. m.»), que la plantilla lee como
//     «entre las {{5}}»: del inicio del primer turno al FIN del último (#896).
//
// Es pura para poder probarse sin base de datos.
func BuildProfessionalWhatsApp(c ProfessionalContext, items []DigestItem, loc *time.Location, now time.Time) []string {
	if noticetext.Kind(c.Kind) == noticetext.KindDigest {
		day := time.Date(c.LocalDate.Year(), c.LocalDate.Month(), c.LocalDate.Day(), 12, 0, 0, 0, loc)
		return []string{c.ProfessionalName, DayText(day), c.BusinessName, turnosText(len(items)), digestRange(items, loc)}
	}
	return []string{c.ProfessionalName, c.AttendeeName, c.ServiceName, WhenText(c.StartsAt, now, loc), c.BusinessName}
}

// BuildProfessionalMessage redacta el correo con el texto propio del negocio (o el de
// fábrica) y los datos vigentes. Es pura para poder probarse sin base de datos.
func BuildProfessionalMessage(c ProfessionalContext, items []DigestItem, loc *time.Location) ProfessionalMessage {
	kind := noticetext.Kind(c.Kind)
	tpl := noticetext.Default(kind)
	if c.TemplateSubject != "" && c.TemplateBody != "" {
		tpl = noticetext.Template{Subject: c.TemplateSubject, Body: c.TemplateBody}
	}
	msg := ProfessionalMessage{
		Kind: c.Kind, To: c.RecipientEmail, BusinessName: c.BusinessName,
		BrandAccent: c.BrandAccent, LogoPath: c.LogoPath,
	}
	values := map[string]string{noticetext.PlaceholderProfessional: c.ProfessionalName}
	if kind == noticetext.KindDigest {
		day := time.Date(c.LocalDate.Year(), c.LocalDate.Month(), c.LocalDate.Day(), 12, 0, 0, 0, loc)
		values[noticetext.PlaceholderDate] = DayText(day)
		values[noticetext.PlaceholderCount] = turnosText(len(items))
		for _, it := range items {
			msg.Lines = append(msg.Lines, ProfessionalLine{
				Clock: ClockText(it.StartsAt.In(loc)), Service: it.ServiceName, Client: it.AttendeeName,
			})
		}
	} else {
		start := c.StartsAt.In(loc)
		msg.StartsAt, msg.Service, msg.Client = start, c.ServiceName, c.AttendeeName
		values[noticetext.PlaceholderClient] = c.AttendeeName
		values[noticetext.PlaceholderService] = c.ServiceName
		values[noticetext.PlaceholderTime] = ClockText(start)
		values[noticetext.PlaceholderDate] = DayText(start)
		values[noticetext.PlaceholderMinutes] = fmt.Sprint(c.LeadMinutes)
	}
	rendered := noticetext.Render(tpl, values)
	msg.Subject, msg.Body = rendered.Subject, rendered.Body
	return msg
}

// digestRange es el rango del día, «9:00 a. m. y 5:30 p. m.»: la hora de inicio del primer turno
// y la hora de fin que llega más tarde (no la del último por inicio: dos turnos pueden
// solaparse). Un turno de 30 minutos a las 9:00 da «9:00 a. m. y 9:30 a. m.», así que la frase
// «entre las …» se lee bien también con uno solo.
func digestRange(items []DigestItem, loc *time.Location) string {
	if len(items) == 0 {
		return "— y —"
	}
	first, lastEnd := items[0].StartsAt, items[0].EndsAt
	for _, it := range items[1:] {
		if it.StartsAt.Before(first) {
			first = it.StartsAt
		}
		if it.EndsAt.After(lastEnd) {
			lastEnd = it.EndsAt
		}
	}
	return ClockText(first.In(loc)) + " y " + ClockText(lastEnd.In(loc))
}

func turnosText(n int) string {
	if n == 1 {
		return "1 turno"
	}
	return fmt.Sprintf("%d turnos", n)
}

func (d *ProfessionalDispatcher) finish(ctx context.Context, n ProfessionalNotice, in ProfessionalFinishInput) {
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	ok, err := d.store.Finish(finishCtx, in)
	if err != nil {
		d.log.Error("professional_notice.finish_failed", "notice_id", n.ID, "outcome", in.Outcome, "error", err)
		return
	}
	if !ok {
		d.log.Warn("professional_notice.claim_lost", "notice_id", n.ID)
		return
	}
	// Nunca se registra el correo ni el nombre (RN-DAT-02).
	d.log.Info("professional_notice.processed",
		"notice_id", n.ID, "attempt", n.Attempts, "outcome", in.Outcome, "code", in.Code)
}
