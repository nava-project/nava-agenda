package appointmentnotice

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"nava-agenda/internal/platform/clock"
	"nava-agenda/internal/platform/noticetext"
)

// Avisos por correo a quien atiende (DEC-198): reserva nueva, cancelación y cambio de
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

// DigestItem es un turno del resumen diario.
type DigestItem struct {
	StartsAt     time.Time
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

// ProfessionalDispatcher consume la cola de avisos al profesional.
type ProfessionalDispatcher struct {
	store  ProfessionalStore
	mailer ProfessionalMailer
	clock  clock.Clock
	cfg    Config
	log    *slog.Logger
}

// ProfessionalDeps son las dependencias del despachador.
type ProfessionalDeps struct {
	Store  ProfessionalStore
	Mailer ProfessionalMailer
	Clock  clock.Clock
	Config Config
	Logger *slog.Logger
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
	return &ProfessionalDispatcher{store: deps.Store, mailer: deps.Mailer, clock: deps.Clock, cfg: cfg, log: logger}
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
	case c.RecipientEmail == "":
		return CodeNoEmail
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
	now := d.clock.Now()
	in := ProfessionalFinishInput{NoticeID: n.ID, ClaimToken: n.ClaimToken, MaxAttempts: d.cfg.MaxAttempts, Now: now}

	if reason := professionalSkipReason(c, now); reason != "" {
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
			// Un día sin turnos no merece correo.
			in.Outcome, in.Code = OutcomeSkipped, CodeEmpty
			d.finish(ctx, n, in)
			return
		}
	}

	msg := BuildProfessionalMessage(c, items, loc)
	sendCtx, cancel := context.WithTimeout(ctx, d.cfg.SendTimeout)
	lines := make([][2]string, 0, len(msg.Lines))
	for _, l := range msg.Lines {
		lines = append(lines, l.pair())
	}
	err = d.mailer.SendProfessionalNotice(sendCtx, msg.Kind, msg.To, msg.Subject, msg.Body,
		msg.BusinessName, msg.BrandAccent, msg.LogoPath, msg.StartsAt, msg.Service, msg.Client, lines)
	cancel()

	switch {
	case err == nil:
		in.Outcome = OutcomeSent
	case isPermanent(err):
		in.Outcome, in.Code = OutcomePermanent, CodeProviderRejected
	default:
		in.Outcome, in.Code, in.RetrySeconds = OutcomeRetry, CodeProviderUnavailable, retryAfterSeconds(n.Attempts)
	}
	d.finish(ctx, n, in)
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
