package appointmentnotice

import (
	"context"
	"time"
)

// Tipos de aviso (valores de `appointment_notice.kind`).
const (
	KindCancelledByProfessional = "cancelled_by_professional"
	KindRescheduled             = "rescheduled"
	// KindReminder es el recordatorio previo al turno (HU-131, DEC-144). Su
	// `state_at` es el instante del turno para el que se programó.
	KindReminder = "reminder"
	// KindReminderWhatsApp es el mismo recordatorio por WhatsApp, con la
	// plantilla aprobada de Meta (DEC-175). Fila propia: su intento, su
	// reintento y su causa de omisión no dependen del correo.
	KindReminderWhatsApp = "reminder_whatsapp"
)

// IsReminder informa si kind es un recordatorio, por cualquier canal.
func IsReminder(kind string) bool {
	return kind == KindReminder || kind == KindReminderWhatsApp
}

// Resultados con los que se cierra un aviso (argumento de `notice_finish`).
const (
	OutcomeSent      = "sent"
	OutcomeSkipped   = "skipped"
	OutcomeRetry     = "retry"
	OutcomePermanent = "permanent"
)

// Códigos de causa que quedan en la evidencia. Son códigos cortos, nunca texto
// libre ni datos del cliente (RN-REC-04, RN-DAT-02).
const (
	CodeSuperseded   = "superseded"
	CodeNotConfirmed = "not_confirmed"
	CodeNotCancelled = "not_cancelled"
	CodePast         = "past"
	CodeNoEmail      = "no_email"
	CodeNoPhone      = "no_phone"
	// CodeChannelUnavailable: el despliegue no tiene WhatsApp configurado.
	CodeChannelUnavailable  = "channel_unavailable"
	CodeProviderUnavailable = "provider_unavailable"
	CodeProviderRejected    = "provider_rejected"
	CodeInvalidTimezone     = "invalid_timezone"
)

// Notice es un aviso reclamado de la cola.
type Notice struct {
	ID         string
	ClaimToken string
	Attempts   int
}

// Context es lo mínimo que el worker necesita para redactar UN aviso con el
// estado actual del turno (RN-REC-03). CustomerEmail, CustomerPhone y
// AttendeeName son datos personales: solo viajan hasta el puerto de envío y
// nunca a logs ni evidencia.
type Context struct {
	Kind              string
	AppointmentStatus string
	StartsAt          time.Time
	// StateAt es el updated_at que tenía el turno al leerlo: el estado que este
	// envío cubre.
	StateAt       time.Time
	CustomerEmail string
	AttendeeName  string
	ServiceName   string
	BusinessName  string
	// BrandAccent es la clave de color del negocio para el correo (DEC-194).
	BrandAccent string
	// LogoPath es la ruta pública del logo del negocio para el correo (DEC-195); vacía sin logo.
	LogoPath string
	Timezone string
	// AlreadyCovered indica que otro aviso de la misma clase ya envió un estado
	// igual o más reciente (para un recordatorio, el mismo instante del turno).
	AlreadyCovered bool
	// NoticeStateAt es el estado que ESTE aviso cubre. Para un recordatorio es el
	// instante del turno con el que se programó: si ya no coincide con StartsAt,
	// el turno cambió de hora y el recordatorio quedó viejo (RN-REC-01, RN-REC-03).
	NoticeStateAt time.Time
	// CustomerPhone es el teléfono E.164 del cliente, o vacío.
	CustomerPhone string
	// ProfessionalName es quien atiende el turno: la plantilla de WhatsApp y la
	// tarjeta del correo lo nombran.
	ProfessionalName string
}

// FinishInput cierra un aviso con CAS sobre su claim_token.
type FinishInput struct {
	NoticeID      string
	ClaimToken    string
	Outcome       string
	Code          string
	RetrySeconds  int
	MaxAttempts   int
	CoversStateAt time.Time
	Now           time.Time
}

// Store es el puerto de persistencia del worker. Lo implementa
// postgres.WorkerRepository con las funciones SECURITY DEFINER de la migración
// (DEC-040): el worker no tiene acceso directo a ninguna tabla.
type Store interface {
	ClaimNotices(ctx context.Context, limit, leaseSeconds, maxAttempts int, now time.Time) ([]Notice, error)
	// NoticeContext devuelve found=false cuando la reclamación ya no es vigente.
	NoticeContext(ctx context.Context, noticeID, claimToken string) (Context, bool, error)
	// FinishNotice devuelve false cuando la reclamación se perdió (CAS).
	FinishNotice(ctx context.Context, in FinishInput) (bool, error)
}

// Mailer envía el correo del aviso. El adaptador de Resend en el paquete
// notification lo satisface de forma estructural. startsAt llega en la zona del
// negocio y el adaptador redacta la fecha (#755); relativeWhen es el «cuándo»
// del recordatorio («hoy a las 3:30 p. m.») y va vacío en los demás avisos. Un error nunca debe incluir el
// destinatario (RN-DAT-02); si implementa `Permanent() bool` y devuelve true, el
// rechazo no se reintenta.
type Mailer interface {
	SendChangeNotice(
		ctx context.Context,
		kind, email, businessName, brandAccent, logoPath, serviceName, professionalName, attendeeName string,
		startsAt time.Time, relativeWhen string,
	) error
}

// WhatsAppReminderSender envía el recordatorio por WhatsApp con la plantilla
// aprobada (DEC-175). El adaptador de Meta del paquete notification lo
// satisface de forma estructural. `when` llega ya redactado en la zona del
// negocio («hoy a las 3:30 p. m.»). Un error nunca incluye el teléfono
// (RN-DAT-02); si implementa `Permanent() bool` y devuelve true, el rechazo no
// se reintenta.
type WhatsAppReminderSender interface {
	SendReminder(
		ctx context.Context,
		phoneE164, attendeeName, businessName, when, serviceName, professionalName string,
	) error
}
