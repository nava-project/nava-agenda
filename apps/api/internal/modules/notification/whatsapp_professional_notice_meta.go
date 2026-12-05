package notification

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// DefaultProfessionalNoticeLanguageCode es el idioma de las plantillas UTILITY de los avisos al
// profesional (DEC-200).
const DefaultProfessionalNoticeLanguageCode = "es_CO"

// MetaProfessionalNoticeConfig son los nombres de las cinco plantillas aprobadas por Meta, por
// tipo de aviso (los mismos valores que noticetext.Kind), y su idioma. El número emisor, el token
// y la versión de la API son los del código de acceso.
type MetaProfessionalNoticeConfig struct {
	LanguageCode string
	// Templates mapea el tipo de aviso («new», «cancelled», «rescheduled», «reminder», «digest»)
	// con el nombre de su plantilla.
	Templates map[string]string
}

// MetaProfessionalNoticeSender satisface appointmentnotice.ProfessionalWhatsAppSender de forma
// estructural (este paquete no importa la cola de avisos). Por WhatsApp se envía el texto
// aprobado por Meta, no el del negocio: el mensaje fuera de una conversación abierta solo puede
// ser una plantilla (DEC-200).
type MetaProfessionalNoticeSender struct {
	meta MetaWhatsAppSender
	cfg  MetaProfessionalNoticeConfig
}

// NewMetaProfessionalNoticeSender construye el adaptador sobre el emisor de Meta ya configurado.
func NewMetaProfessionalNoticeSender(meta MetaWhatsAppSender, cfg MetaProfessionalNoticeConfig) MetaProfessionalNoticeSender {
	if cfg.LanguageCode == "" {
		cfg.LanguageCode = DefaultProfessionalNoticeLanguageCode
	}
	return MetaProfessionalNoticeSender{meta: meta, cfg: cfg}
}

// SendProfessionalWhatsApp envía la plantilla de kind con params en el orden {{1}}…{{n}} de su
// cuerpo. Un número inválido, inalcanzable o fuera de la lista de pruebas es permanente; un
// límite de Meta, una falla de red o una plantilla aún sin aprobar se reintentan. Un error
// nunca incluye el teléfono (RN-DAT-02).
func (s MetaProfessionalNoticeSender) SendProfessionalWhatsApp(ctx context.Context, kind, phoneE164 string, params []string) error {
	name := s.cfg.Templates[kind]
	if name == "" {
		return permanentError{fmt.Errorf("notification: sin plantilla de WhatsApp para el aviso %q", kind)}
	}
	if !e164Pattern.MatchString(phoneE164) {
		return permanentError{ErrInvalidRecipient}
	}
	if len(s.meta.cfg.TestRecipients) > 0 && !slices.Contains(s.meta.cfg.TestRecipients, phoneE164) {
		return permanentError{ErrRecipientNotAuthorized}
	}
	_, err := s.meta.post(ctx, s.buildMessage(name, strings.TrimPrefix(phoneE164, "+"), params))
	if err != nil && (errors.Is(err, ErrRecipientUnreachable) || errors.Is(err, ErrRecipientNotAllowed)) {
		return permanentError{err}
	}
	return err
}

func (s MetaProfessionalNoticeSender) buildMessage(name, to string, params []string) metaMessage {
	body := make([]metaParameter, len(params))
	for i, p := range params {
		body[i] = metaParameter{Type: "text", Text: templateText(p)}
	}
	return metaMessage{
		MessagingProduct: "whatsapp",
		RecipientType:    "individual",
		To:               to,
		Type:             "template",
		Template: &metaTemplate{
			Name:       name,
			Language:   metaLanguage{Code: s.cfg.LanguageCode},
			Components: []metaComponent{{Type: "body", Parameters: body}},
		},
	}
}
