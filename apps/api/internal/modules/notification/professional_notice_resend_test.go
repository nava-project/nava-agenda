package notification

import (
	"strings"
	"testing"
	"time"
)

func TestProfessionalNoticeEmail_KindsAndEscaping(t *testing.T) {
	loc, _ := time.LoadLocation("America/Bogota")
	start := time.Date(2099, 1, 7, 15, 30, 0, 0, loc)
	for _, kind := range []string{"new", "cancelled", "rescheduled", "reminder"} {
		c, err := professionalNoticeEmail(kind, "Asunto", "Texto <b>del negocio</b>", "Vibras", "emerald", "", start, "Corte", "Ana <script>", nil)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		html, err := c.HTML()
		if err != nil {
			t.Fatalf("%s HTML: %v", kind, err)
		}
		if strings.Contains(html, "<script>") || strings.Contains(html, "<b>del negocio</b>") {
			t.Errorf("%s: el texto de personas debe ir escapado", kind)
		}
		if !strings.Contains(html, "3:30") || !strings.Contains(html, "Ana") {
			t.Errorf("%s: la tarjeta debe llevar la hora y el cliente", kind)
		}
		if !strings.Contains(c.Text(), "Configuración") {
			t.Errorf("%s: el texto plano debe decir dónde elegir los avisos", kind)
		}
	}
	digest, err := professionalNoticeEmail("digest", "Tu agenda", "Hola", "Vibras", "emerald", "", time.Time{}, "", "",
		[][2]string{{"9:00 a. m.", "Corte · Ana"}, {"10:00 a. m.", "Barba · Luis"}})
	if err != nil || !strings.Contains(digest.Text(), "Barba · Luis") {
		t.Fatalf("el resumen lista los turnos: %v", err)
	}
	if _, err := professionalNoticeEmail("otro", "a", "b", "V", "emerald", "", start, "", "", nil); err == nil {
		t.Fatal("un tipo desconocido es un error")
	}
}
