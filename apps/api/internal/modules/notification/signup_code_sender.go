package notification

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
)

// signupCodeEmailSubject es el asunto fijo del correo con el código con el que una persona
// verifica su contacto antes de crear su cuenta (DEC-201). El negocio todavía no existe: el
// correo lleva la marca de Nava Agenda, no la de un negocio.
const signupCodeEmailSubject = "Tu código para crear tu cuenta de Nava Agenda"

// SignupCodeSender entrega el código del registro por invitación: correo por Resend con la plantilla
// de marca de la familia Nava, o WhatsApp por Meta con la plantilla de AUTENTICACIÓN ya aprobada del
// código de acceso (su texto lo fija Meta y es genérico; vence en 10 minutos, como el código).
// Satisface signup.CodeSender sin que ese módulo conozca a ningún proveedor.
type SignupCodeSender struct {
	httpClient *http.Client
	email      ResendEmailConfig
	whatsapp   customerAccessWhatsAppSender
}

// NewSignupCodeSender construye el adaptador. whatsapp puede ser nil si el despliegue no tiene Meta:
// entonces el canal «whatsapp» falla sin enviar nada (la API ni lo ofrece). httpClient nil usa
// http.DefaultClient. Subject de email se ignora: es fijo.
func NewSignupCodeSender(email ResendEmailConfig, whatsapp customerAccessWhatsAppSender, httpClient *http.Client) SignupCodeSender {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return SignupCodeSender{httpClient: httpClient, email: email, whatsapp: whatsapp}
}

// SendCode entrega code a destination (correo o teléfono E.164). Los errores no incluyen el destino
// ni el código (RN-DAT-02).
func (s SignupCodeSender) SendCode(ctx context.Context, channel, destination, code string) error {
	switch channel {
	case "email":
		return postResendEmail(ctx, s.httpClient, s.email, destination, signupCodeEmailSubject, signupCodeEmail(code))
	case "whatsapp":
		if s.whatsapp == nil {
			return fmt.Errorf("%w: WhatsApp no está configurado", errDeliveryFailed)
		}
		return s.whatsapp.Send(ctx, destination, code)
	default:
		return ErrUnknownAccessChannel
	}
}

// signupCodeEmail es el correo del código del registro: cuenta lo que pasa y por qué llega, con la
// marca de la familia Nava (sin negocio, acento ni logo).
func signupCodeEmail(code string) emailContent {
	return emailContent{
		Preheader: "Tu código para terminar de crear tu cuenta de Nava Agenda.",
		Kicker:    "Crea tu cuenta",
		Title:     "Confirma tu contacto",
		Paragraphs: []string{
			"Escribe este código en la pantalla de registro de Nava Agenda para terminar de crear tu cuenta. Vence en 10 minutos.",
		},
		Code:      code,
		Footnotes: []string{"Si no pediste crear una cuenta, ignora este mensaje: nadie podrá entrar sin el código."},
	}
}

// LoggingSignupCodeSender es el remitente de local/test sin credenciales: solo deja constancia del
// canal, nunca el destino ni el código.
type LoggingSignupCodeSender struct{ logger *slog.Logger }

// NewLoggingSignupCodeSender construye el remitente que solo registra.
func NewLoggingSignupCodeSender(logger *slog.Logger) LoggingSignupCodeSender {
	return LoggingSignupCodeSender{logger: logger}
}

// SendCode registra el envío simulado.
func (s LoggingSignupCodeSender) SendCode(ctx context.Context, channel, _, _ string) error {
	s.logger.InfoContext(ctx, "signup: envío de código simulado (proveedor no configurado)", slog.String("channel", channel))
	return nil
}
