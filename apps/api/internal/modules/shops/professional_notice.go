package shops

import (
	"context"
	"fmt"
	"strings"

	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/noticetext"
)

// Avisos a quien atiende (DEC-198, DEC-200): qué avisos quiere cada profesional, a qué correo y,
// con la bandera encendida, a qué WhatsApp, y el texto propio del negocio. El envío vive en appointmentnotice y el worker; aquí
// solo se leen y se guardan las preferencias.

// ProfessionalNoticeLeadOptions es la lista cerrada de anticipaciones del aviso previo.
var ProfessionalNoticeLeadOptions = []int{15, 30, 60, 120}

// ProfessionalNoticeSetting son los avisos de UN profesional. Sin fila guardada rigen los
// valores de fábrica (todo activo, resumen a las 7:00, aviso previo de 30 minutos); no se
// envía nada mientras NoticeEmail esté vacío.
type ProfessionalNoticeSetting struct {
	ProfessionalID   string
	ProfessionalName string
	NoticeEmail      string
	// NoticePhone es el teléfono E.164, sin verificar, de los avisos por WhatsApp (DEC-200).
	NoticePhone string
	// Channel es por dónde recibe los avisos: correo, WhatsApp o ambos.
	Channel           string
	NotifyNew         bool
	NotifyCancelled   bool
	NotifyRescheduled bool
	DigestEnabled     bool
	// DigestTime es la hora local del resumen, «HH:MM», en cuartos de hora.
	DigestTime  string
	LeadEnabled bool
	LeadMinutes int
}

// DefaultProfessionalNoticeSetting es lo que rige a un profesional sin fila guardada.
func DefaultProfessionalNoticeSetting(professionalID, professionalName string) ProfessionalNoticeSetting {
	return ProfessionalNoticeSetting{
		ProfessionalID: professionalID, ProfessionalName: professionalName,
		Channel:   NoticeChannelEmail,
		NotifyNew: true, NotifyCancelled: true, NotifyRescheduled: true,
		DigestEnabled: true, DigestTime: "07:00", LeadEnabled: true, LeadMinutes: 30,
	}
}

// Canales de los avisos al profesional (valores de `professional_notice_setting.channel`).
const (
	NoticeChannelEmail    = "email"
	NoticeChannelWhatsApp = "whatsapp"
	NoticeChannelBoth     = "both"
)

// ProfessionalNoticeInput es lo que se guarda para un profesional (reemplazo completo).
type ProfessionalNoticeInput struct {
	NoticeEmail string
	// NoticePhone y Channel solo cuentan con WhatsApp disponible (DEC-200). Un Channel vacío
	// rige como correo.
	NoticePhone       string
	Channel           string
	NotifyNew         bool
	NotifyCancelled   bool
	NotifyRescheduled bool
	DigestEnabled     bool
	DigestTime        string
	LeadEnabled       bool
	LeadMinutes       int
	// LeaveWhatsApp la fija el servicio cuando WhatsApp no está disponible: el repositorio no
	// toca el teléfono ni el canal guardados.
	LeaveWhatsApp bool
}

// AnyEnabled informa si hay algún aviso activo: entonces el correo es obligatorio.
func (in ProfessionalNoticeInput) AnyEnabled() bool {
	return in.NotifyNew || in.NotifyCancelled || in.NotifyRescheduled || in.DigestEnabled || in.LeadEnabled
}

// ProfessionalNoticeTemplate es el texto de un aviso: el propio del negocio si lo editó, o el
// de fábrica. Default* y Placeholders le dicen a la pantalla qué restaurar y qué marcadores
// ofrecer.
type ProfessionalNoticeTemplate struct {
	Kind           noticetext.Kind
	Subject        string
	Body           string
	Custom         bool
	DefaultSubject string
	DefaultBody    string
	Placeholders   []string
}

// ProfessionalNoticeRepository es el puerto de persistencia. Todo corre en una transacción
// tenant-aware; el repositorio, al guardar, regenera los avisos previos pendientes en la misma
// transacción.
type ProfessionalNoticeRepository interface {
	// List devuelve a TODOS los profesionales del negocio con sus preferencias (las de
	// fábrica si no guardaron), por nombre.
	List(ctx context.Context, businessID string) ([]ProfessionalNoticeSetting, error)
	// Upsert guarda el correo y las preferencias de professionalID. found=false cuando el
	// profesional no existe en el negocio: CERO escritura.
	Upsert(ctx context.Context, businessID, professionalID string, in ProfessionalNoticeInput) (ProfessionalNoticeSetting, bool, error)
	// ListTemplates devuelve los textos propios guardados, por tipo.
	ListTemplates(ctx context.Context, businessID string) (map[noticetext.Kind]noticetext.Template, error)
	UpsertTemplate(ctx context.Context, businessID string, kind noticetext.Kind, t noticetext.Template) error
	// DeleteTemplate restaura el texto de fábrica; idempotente.
	DeleteTemplate(ctx context.Context, businessID string, kind noticetext.Kind) error
}

// ProfessionalNoticeService lee y guarda los avisos al profesional del negocio de la sesión.
type ProfessionalNoticeService struct {
	repo ProfessionalNoticeRepository
	// whatsapp indica que el despliegue puede avisar por WhatsApp (bandera encendida).
	whatsapp bool
}

// WithWhatsApp enciende WhatsApp como canal elegible (DEC-200). Apagado, la pantalla no lo
// ofrece, guardar no toca el teléfono ni el canal y pedir WhatsApp se rechaza.
func (s *ProfessionalNoticeService) WithWhatsApp(enabled bool) *ProfessionalNoticeService {
	s.whatsapp = enabled
	return s
}

// WhatsAppAvailable informa si WhatsApp puede elegirse como canal.
func (s *ProfessionalNoticeService) WhatsAppAvailable() bool { return s.whatsapp }

// NewProfessionalNoticeService construye el servicio.
func NewProfessionalNoticeService(repo ProfessionalNoticeRepository) *ProfessionalNoticeService {
	return &ProfessionalNoticeService{repo: repo}
}

func ctxErr(ctx context.Context, doing string) error {
	if err := ctx.Err(); err != nil {
		return apperr.Internal(fmt.Errorf("shops: contexto cancelado antes de %s: %w", doing, err))
	}
	return nil
}

// List devuelve las preferencias de todos los profesionales del negocio.
func (s *ProfessionalNoticeService) List(ctx context.Context, businessID string) ([]ProfessionalNoticeSetting, error) {
	if err := ctxErr(ctx, "listar los avisos al profesional"); err != nil {
		return nil, err
	}
	items, err := s.repo.List(ctx, businessID)
	if err != nil {
		return nil, apperr.Internal(fmt.Errorf("shops: listar avisos al profesional: %w", err))
	}
	return items, nil
}

// Put valida y guarda las preferencias de professionalID.
func (s *ProfessionalNoticeService) Put(ctx context.Context, businessID, professionalID string, in ProfessionalNoticeInput) (ProfessionalNoticeSetting, error) {
	if err := ctxErr(ctx, "guardar los avisos al profesional"); err != nil {
		return ProfessionalNoticeSetting{}, err
	}
	if !professionalIDShapePattern.MatchString(professionalID) {
		return ProfessionalNoticeSetting{}, errProfessionalForPolicyNotFound()
	}
	normalized, err := normalizeProfessionalNotice(in, s.whatsapp)
	if err != nil {
		return ProfessionalNoticeSetting{}, err
	}
	saved, found, err := s.repo.Upsert(ctx, businessID, professionalID, normalized)
	if err != nil {
		return ProfessionalNoticeSetting{}, apperr.Internal(fmt.Errorf("shops: guardar avisos al profesional: %w", err))
	}
	if !found {
		return ProfessionalNoticeSetting{}, errProfessionalForPolicyNotFound()
	}
	return saved, nil
}

func normalizeProfessionalNotice(in ProfessionalNoticeInput, whatsapp bool) (ProfessionalNoticeInput, error) {
	email := ""
	if normalized := NormalizeContactEmail(in.NoticeEmail); normalized != nil {
		email = *normalized
		if len(email) > 254 || !contactEmailShapePattern.MatchString(email) {
			return in, apperr.Validation("el correo de avisos no tiene un formato válido")
		}
	}
	channel, phone := strings.TrimSpace(in.Channel), strings.TrimSpace(in.NoticePhone)
	if channel == "" {
		channel = NoticeChannelEmail
	}
	switch channel {
	case NoticeChannelEmail, NoticeChannelWhatsApp, NoticeChannelBoth:
	default:
		return in, apperr.Validation("el canal de avisos admite correo, WhatsApp o ambos")
	}
	if whatsapp {
		if phone != "" && !contactPhoneE164Pattern.MatchString(phone) {
			return in, apperr.Validation("el teléfono de avisos debe estar en formato internacional, como +573001112233")
		}
	} else {
		// Sin WhatsApp disponible nada de eso se guarda ni se pide: el canal es el correo.
		if channel != NoticeChannelEmail || phone != "" {
			return in, apperr.Validation("los avisos por WhatsApp no están disponibles todavía")
		}
		in.LeaveWhatsApp = true
	}
	if in.AnyEnabled() {
		if email == "" && channel != NoticeChannelWhatsApp {
			return in, apperr.Validation("para recibir avisos por correo falta el correo de este profesional")
		}
		if phone == "" && channel != NoticeChannelEmail {
			return in, apperr.Validation("para recibir avisos por WhatsApp falta el teléfono de este profesional")
		}
	}
	valid := false
	for _, option := range ProfessionalNoticeLeadOptions {
		if in.LeadMinutes == option {
			valid = true
		}
	}
	if !valid {
		return in, apperr.Validation("el aviso previo admite 15, 30, 60 o 120 minutos")
	}
	if !validDigestTime(in.DigestTime) {
		return in, apperr.Validation("la hora del resumen debe ser «HH:MM» en cuartos de hora")
	}
	in.NoticeEmail, in.NoticePhone, in.Channel = email, phone, channel
	return in, nil
}

func validDigestTime(s string) bool {
	if len(s) != 5 || s[2] != ':' {
		return false
	}
	var h, m int
	if _, err := fmt.Sscanf(s, "%02d:%02d", &h, &m); err != nil {
		return false
	}
	return h >= 0 && h <= 23 && (m == 0 || m == 15 || m == 30 || m == 45)
}

// Templates devuelve los cinco textos del negocio, con su estado (propio o de fábrica).
func (s *ProfessionalNoticeService) Templates(ctx context.Context, businessID string) ([]ProfessionalNoticeTemplate, error) {
	if err := ctxErr(ctx, "leer las plantillas de avisos"); err != nil {
		return nil, err
	}
	custom, err := s.repo.ListTemplates(ctx, businessID)
	if err != nil {
		return nil, apperr.Internal(fmt.Errorf("shops: leer plantillas de avisos: %w", err))
	}
	out := make([]ProfessionalNoticeTemplate, 0, len(noticetext.Kinds))
	for _, kind := range noticetext.Kinds {
		out = append(out, buildTemplate(kind, custom))
	}
	return out, nil
}

func buildTemplate(kind noticetext.Kind, custom map[noticetext.Kind]noticetext.Template) ProfessionalNoticeTemplate {
	def := noticetext.Default(kind)
	t := ProfessionalNoticeTemplate{
		Kind: kind, Subject: def.Subject, Body: def.Body,
		DefaultSubject: def.Subject, DefaultBody: def.Body, Placeholders: noticetext.Placeholders(kind),
	}
	if own, ok := custom[kind]; ok {
		t.Subject, t.Body, t.Custom = own.Subject, own.Body, true
	}
	return t
}

// PutTemplate valida y guarda el texto propio de kind.
func (s *ProfessionalNoticeService) PutTemplate(ctx context.Context, businessID string, kind noticetext.Kind, in noticetext.Template) (ProfessionalNoticeTemplate, error) {
	if err := ctxErr(ctx, "guardar la plantilla de aviso"); err != nil {
		return ProfessionalNoticeTemplate{}, err
	}
	if !kind.Valid() {
		return ProfessionalNoticeTemplate{}, apperr.NotFound("tipo de aviso no encontrado")
	}
	if err := noticetext.Validate(kind, in); err != nil {
		return ProfessionalNoticeTemplate{}, apperr.Validation(err.Error())
	}
	in = noticetext.Template{Subject: strings.TrimSpace(in.Subject), Body: strings.TrimSpace(in.Body)}
	if err := s.repo.UpsertTemplate(ctx, businessID, kind, in); err != nil {
		return ProfessionalNoticeTemplate{}, apperr.Internal(fmt.Errorf("shops: guardar plantilla de aviso: %w", err))
	}
	return buildTemplate(kind, map[noticetext.Kind]noticetext.Template{kind: in}), nil
}

// ResetTemplate restaura el texto de fábrica de kind.
func (s *ProfessionalNoticeService) ResetTemplate(ctx context.Context, businessID string, kind noticetext.Kind) (ProfessionalNoticeTemplate, error) {
	if err := ctxErr(ctx, "restaurar la plantilla de aviso"); err != nil {
		return ProfessionalNoticeTemplate{}, err
	}
	if !kind.Valid() {
		return ProfessionalNoticeTemplate{}, apperr.NotFound("tipo de aviso no encontrado")
	}
	if err := s.repo.DeleteTemplate(ctx, businessID, kind); err != nil {
		return ProfessionalNoticeTemplate{}, apperr.Internal(fmt.Errorf("shops: restaurar plantilla de aviso: %w", err))
	}
	return buildTemplate(kind, nil), nil
}
