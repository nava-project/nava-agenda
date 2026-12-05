package notification_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nava-agenda/internal/modules/notification"
)

func TestResendProfessionalNoticeSender_SendsAndClassifiesFailures(t *testing.T) {
	var got struct {
		To      []string `json:"to"`
		Subject string   `json:"subject"`
	}
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":"destinatario@ejemplo.test"}`))
	}))
	defer srv.Close()
	client := srv.Client()
	client.Transport = redirectTransport{target: srv.URL}
	s := notification.NewResendProfessionalNoticeSender(notification.ResendChangeNoticeConfig{APIKey: "k", FromAddress: "avisos@ejemplo.test"}, client)
	send := func() error {
		return s.SendProfessionalNotice(context.Background(), "new", "jhonner@ejemplo.test", "Nueva reserva: Ana", "Ana reservó",
			"Vibras", "emerald", "", time.Date(2099, 1, 7, 15, 30, 0, 0, time.UTC), "Corte", "Ana", nil)
	}
	if err := send(); err != nil {
		t.Fatalf("envío: %v", err)
	}
	if got.Subject != "Nueva reserva: Ana" || len(got.To) != 1 || got.To[0] != "jhonner@ejemplo.test" {
		t.Fatalf("solicitud = %+v", got)
	}
	status = http.StatusUnprocessableEntity
	err := send()
	if p, ok := err.(interface{ Permanent() bool }); !ok || !p.Permanent() {
		t.Fatalf("un 4xx es un rechazo permanente: %v", err)
	}
	if strings.Contains(err.Error(), "destinatario@") {
		t.Fatal("el error no debe citar al destinatario (RN-DAT-02)")
	}
	status = http.StatusServiceUnavailable
	if err := send(); err == nil {
		t.Fatal("un 503 es un fallo")
	} else if p, ok := err.(interface{ Permanent() bool }); ok && p.Permanent() {
		t.Fatal("un 503 se reintenta")
	}
}
