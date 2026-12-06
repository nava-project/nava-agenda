package notification_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nava-agenda/internal/modules/notification"
)

func newSignupSender(t *testing.T, resend *httptest.Server, meta *httptest.Server) notification.SignupCodeSender {
	t.Helper()
	var whatsapp interface {
		Send(ctx context.Context, phoneE164, code string) error
	}
	if meta != nil {
		whatsapp = newMetaSenderAgainstTestServer(t, meta, notification.MetaWhatsAppConfig{
			APIVersion: "v24.0", PhoneNumberID: "111", AccessToken: "meta-token",
			Mode: notification.MetaModeTemplate, TemplateName: "nava_codigo_turno", LanguageCode: "es_CO",
		})
	}
	client := resend.Client()
	client.Transport = redirectTransport{target: resend.URL}
	return notification.NewSignupCodeSender(notification.ResendEmailConfig{
		APIKey: "resend-key", FromAddress: "no-responder@nava.test", Subject: "asunto que no aplica",
	}, whatsapp, client)
}

// DEC-201: el correo del código del registro lleva el código exacto, su propio asunto, la marca de
// Nava Agenda y la vigencia, y no habla de ningún negocio ni de turnos.
func TestSignupCodeSender_Email_CarriesTheCodeAndTheNavaBrand(t *testing.T) {
	var body map[string]any
	resend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(http.StatusOK)
	}))
	defer resend.Close()

	if err := newSignupSender(t, resend, nil).SendCode(context.Background(), "email", "dueno@ejemplo.test", "482913"); err != nil {
		t.Fatalf("SendCode: %v", err)
	}
	if body["subject"] != "Tu código para crear tu cuenta de Nava Agenda" {
		t.Fatalf("unexpected subject %v", body["subject"])
	}
	text, _ := body["text"].(string)
	html, _ := body["html"].(string)
	for _, want := range []string{"482913", "10 minutos", "Nava Agenda", "Confirma tu contacto"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the text must say %q, got %q", want, text)
		}
	}
	if !strings.Contains(html, "Confirma tu contacto") || !strings.Contains(html, "Nava") {
		t.Fatalf("the HTML must carry the title and the Nava brand")
	}
	if strings.Contains(strings.ToLower(text), "turno") {
		t.Fatalf("the signup email must not talk about appointments, got %q", text)
	}
}

func TestSignupCodeSender_WhatsApp_SendsTheAuthenticationTemplate(t *testing.T) {
	var body map[string]any
	meta := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write([]byte(`{"messages":[{"id":"wamid.X"}]}`))
	}))
	defer meta.Close()
	resend := httptest.NewServer(http.NotFoundHandler())
	defer resend.Close()

	if err := newSignupSender(t, resend, meta).SendCode(context.Background(), "whatsapp", "+573001234567", "482913"); err != nil {
		t.Fatalf("SendCode: %v", err)
	}
	if body["to"] != "573001234567" {
		t.Fatalf("the number goes to Meta without the plus sign, got %v", body["to"])
	}
	if template, _ := body["template"].(map[string]any); template["name"] != "nava_codigo_turno" {
		t.Fatalf("expected the approved authentication template, got %v", template["name"])
	}
}

func TestSignupCodeSender_WhatsApp_WithoutMetaFailsWithoutLeaking(t *testing.T) {
	resend := httptest.NewServer(http.NotFoundHandler())
	defer resend.Close()

	err := newSignupSender(t, resend, nil).SendCode(context.Background(), "whatsapp", "+573001234567", "482913")
	if err == nil {
		t.Fatal("without Meta the WhatsApp channel must fail")
	}
	for _, secret := range []string{"+573001234567", "482913"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("the error must not leak %q: %v", secret, err)
		}
	}
}

func TestSignupCodeSender_Email_ProviderErrorDoesNotLeakRecipientOrCode(t *testing.T) {
	resend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"message":"invalid to dueno@ejemplo.test"}`))
	}))
	defer resend.Close()

	err := newSignupSender(t, resend, nil).SendCode(context.Background(), "email", "dueno@ejemplo.test", "482913")
	if err == nil {
		t.Fatal("expected an error on a non-2xx response")
	}
	for _, secret := range []string{"dueno@ejemplo.test", "482913"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("the error must not leak %q: %v", secret, err)
		}
	}
}

func TestSignupCodeSender_UnknownChannel(t *testing.T) {
	resend := httptest.NewServer(http.NotFoundHandler())
	defer resend.Close()
	if err := newSignupSender(t, resend, nil).SendCode(context.Background(), "sms", "x", "482913"); err == nil {
		t.Fatal("an unknown channel must fail")
	}
}
