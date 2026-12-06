package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"nava-agenda/internal/platform/config"
)

// DEC-201: WhatsApp solo se ofrece en el registro si el despliegue tiene Meta completo, y la captura
// del código en claro nunca se activa fuera de local/test.
func TestSelectSignupCodeSender_WhatsAppOnlyWithMetaAndCaptureOnlyInLocalOrTest(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	meta := config.Config{
		Environment: "production", MetaWhatsAppMode: "template",
		MetaWhatsAppPhoneNumberID: fakeMetaPhoneNumberID, MetaWhatsAppAccessToken: fakeMetaAccessToken,
		MetaWhatsAppTemplateName: fakeMetaTemplateName, MetaWhatsAppCustomerCodeTemplateName: "nava_codigo_turno",
		ResendAPIKey: "re_test", ResendFromAddress: "no-responder@nava.test",
	}

	if _, whatsapp, err := selectSignupCodeSender(meta, logger); err != nil || !whatsapp {
		t.Fatalf("con Meta completo se ofrece WhatsApp: %v %v", whatsapp, err)
	}
	noMeta := meta
	noMeta.MetaWhatsAppAccessToken = ""
	if _, whatsapp, err := selectSignupCodeSender(noMeta, logger); err != nil || whatsapp {
		t.Fatalf("sin Meta solo el correo: %v %v", whatsapp, err)
	}

	capture := filepath.Join(t.TempDir(), "codigo.json")
	t.Setenv("APP_SIGNUP_CODE_CAPTURE_FILE", capture)
	if _, _, err := selectSignupCodeSender(meta, logger); err == nil {
		t.Fatal("la captura del código en claro no puede activarse en producción")
	}
	local := config.Config{Environment: "local"}
	if _, whatsapp, err := selectSignupCodeSender(local, logger); err != nil || !whatsapp {
		t.Fatalf("en local con captura se prueban los dos canales: %v %v", whatsapp, err)
	}
}
