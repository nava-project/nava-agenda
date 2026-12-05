package notification

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Avisos por correo a quien atiende (DEC-198). Mismos valores que noticetext.Kind y que
// appointmentnotice: este paquete no importa ninguno (se satisfacen estructuralmente).
const (
	professionalNoticeNew         = "new"
	professionalNoticeCancelled   = "cancelled"
	professionalNoticeRescheduled = "rescheduled"
	professionalNoticeReminder    = "reminder"
	professionalNoticeDigest      = "digest"
)

var errUnknownProfessionalNotice = errors.New("notification: tipo de aviso al profesional desconocido")

// professionalNoticeEmail viste el texto ya redactado (asunto y cuerpo, con el texto propio del
// negocio o el de fábrica) con la marca del negocio. El título, el sello y la tarjeta salen del
// tipo de aviso; el texto de la persona va en un párrafo, escapado por la plantilla. lines son
// las filas (hora, texto) del resumen diario.
func professionalNoticeEmail(
	kind, subject, body, businessName, brandAccent, logoURL string,
	startsAt time.Time, service, client string, lines [][2]string,
) (emailContent, error) {
	c := emailContent{
		Preheader:   subject,
		Brand:       businessName,
		BrandAccent: brandAccent,
		LogoURL:     logoURL,
		Kicker:      "Aviso para ti",
		Paragraphs:  []string{body},
		Footnotes: []string{
			"Recibes este aviso porque atiendes en " + businessName +
				". Puedes elegir cuáles recibir en Configuración, en «Avisos».",
		},
	}
	rows := []emailDetail{{Label: "Servicio", Value: service}, {Label: "Cliente", Value: client}}
	switch kind {
	case professionalNoticeNew:
		c.Title = "Nueva reserva"
		c.Ticket = appointmentTicket("Nueva reserva", startsAt, rows...)
	case professionalNoticeCancelled:
		c.Title = "Reserva cancelada"
		c.Ticket = appointmentTicket("Cancelado", startsAt, rows...)
		c.Ticket.Danger, c.Ticket.Struck = true, true
	case professionalNoticeRescheduled:
		c.Title = "Cambio de hora"
		c.Ticket = appointmentTicket("Nuevo horario", startsAt, rows...)
	case professionalNoticeReminder:
		c.Title = "Tu próximo turno"
		c.Ticket = appointmentTicket("Próximo turno", startsAt, rows...)
	case professionalNoticeDigest:
		c.Title = "Tu agenda de hoy"
		for _, l := range lines {
			c.Paragraphs = append(c.Paragraphs, keepClockTogether(l[0])+" · "+l[1])
		}
	default:
		return emailContent{}, errUnknownProfessionalNotice
	}
	return c, nil
}

// ResendProfessionalNoticeSender satisface appointmentnotice.ProfessionalMailer con las mismas
// credenciales de Resend que el resto de correos.
type ResendProfessionalNoticeSender struct {
	httpClient *http.Client
	cfg        ResendChangeNoticeConfig
}

// NewResendProfessionalNoticeSender construye el adaptador. httpClient permite inyectar un
// *http.Client de prueba; nil usa http.DefaultClient.
func NewResendProfessionalNoticeSender(cfg ResendChangeNoticeConfig, httpClient *http.Client) ResendProfessionalNoticeSender {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return ResendProfessionalNoticeSender{httpClient: httpClient, cfg: cfg}
}

// SendProfessionalNotice implementa appointmentnotice.ProfessionalMailer.
func (s ResendProfessionalNoticeSender) SendProfessionalNotice(
	ctx context.Context,
	kind, to, subject, body, businessName, brandAccent, logoPath string,
	startsAt time.Time, service, client string, lines [][2]string,
) error {
	content, err := professionalNoticeEmail(kind, subject, body, businessName, brandAccent,
		absoluteLogoURL(s.cfg.PublicWebBaseURL, logoPath), startsAt, service, client, lines)
	if err != nil {
		return err
	}
	htmlBody, err := content.HTML()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, resendSendTimeout)
	defer cancel()

	payload, err := json.Marshal(resendEmailRequest{From: s.cfg.FromAddress, To: []string{to}, Subject: subject, HTML: htmlBody, Text: content.Text()})
	if err != nil {
		return fmt.Errorf("notification: codificar aviso al profesional de Resend: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, resendAPIURL, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("notification: construir solicitud del aviso al profesional a Resend: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.cfg.APIKey)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		// Sin envolver el original: no debe arrastrar nada del destinatario (RN-DAT-02).
		return errors.New("notification: enviar aviso al profesional a Resend: fallo de transporte")
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return deliveryError{status: resp.StatusCode}
	}
	return nil
}
