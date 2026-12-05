package notification_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nava-agenda/internal/modules/notification"
)

func professionalNoticeSender(t *testing.T, srv *httptest.Server, recipients ...string) notification.MetaProfessionalNoticeSender {
	t.Helper()
	cfg := templateConfig()
	cfg.TestRecipients = recipients
	return notification.NewMetaProfessionalNoticeSender(newMetaSenderAgainstTestServer(t, srv, cfg),
		notification.MetaProfessionalNoticeConfig{Templates: map[string]string{
			"new": "plantilla_nuevo", "digest": "plantilla_resumen",
		}})
}

func TestMetaProfessionalNotice_PostsTheTemplateOfTheKindWithCleanParameters(t *testing.T) {
	var c capturedRequest
	srv := acceptingServer(t, &c)
	defer srv.Close()

	err := professionalNoticeSender(t, srv).SendProfessionalWhatsApp(context.Background(), "new", testRecipient,
		[]string{"Camilo", "Laura\nPérez", "Corte   clásico", "hoy a las 3:30 p. m.", ""})
	if err != nil {
		t.Fatalf("SendProfessionalWhatsApp: %v", err)
	}
	raw, _ := json.Marshal(c.body)
	var msg struct {
		To       string `json:"to"`
		Template struct {
			Name     string `json:"name"`
			Language struct {
				Code string `json:"code"`
			} `json:"language"`
			Components []struct {
				Parameters []struct{ Text string } `json:"parameters"`
			} `json:"components"`
		} `json:"template"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Template.Name != "plantilla_nuevo" || msg.Template.Language.Code != "es_CO" {
		t.Fatalf("plantilla inesperada: %+v", msg.Template)
	}
	if strings.HasPrefix(msg.To, "+") {
		t.Fatalf("el destinatario va sin «+»: %q", msg.To)
	}
	got := []string{}
	for _, p := range msg.Template.Components[0].Parameters {
		got = append(got, p.Text)
	}
	want := []string{"Camilo", "Laura Pérez", "Corte clásico", "hoy a las 3:30 p. m.", "—"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("parámetros = %q, quería %q", got, want)
	}
}

func TestMetaProfessionalNotice_PermanentAndRetryableFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	s := professionalNoticeSender(t, srv, testRecipient)
	ctx := context.Background()

	for name, tc := range map[string]struct{ kind, phone string }{
		"número inválido":    {"new", "3001112233"},
		"fuera de la lista":  {"new", "+573119998877"},
		"tipo sin plantilla": {"reminder", testRecipient},
	} {
		if err := s.SendProfessionalWhatsApp(ctx, tc.kind, tc.phone, []string{"a"}); err == nil || !isPermanent(err) {
			t.Errorf("%s: debía ser permanente, fue %v", name, err)
		}
	}
	err := s.SendProfessionalWhatsApp(ctx, "new", testRecipient, []string{"a"})
	if err == nil || isPermanent(err) {
		t.Fatalf("un límite de Meta debe poder reintentarse, fue %v", err)
	}
	if strings.Contains(err.Error(), strings.TrimPrefix(testRecipient, "+")) {
		t.Fatalf("el error no debe incluir el teléfono: %v", err)
	}
	if errors.Is(err, notification.ErrInvalidRecipient) {
		t.Fatalf("error mal clasificado: %v", err)
	}
}
