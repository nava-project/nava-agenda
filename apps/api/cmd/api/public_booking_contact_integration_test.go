// La reserva pública reutiliza la ficha de un cliente sin modificar su contacto.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func publicConfirmRequest(t *testing.T, router http.Handler, startsAt time.Time, phone, email string) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"startsAt": startsAt.UTC().Format(time.RFC3339),
		"fullName": "Cliente de Prueba",
		"phone":    phone,
		"email":    email,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/public/businesses/"+nexosSlugUno+
		"/services/"+nexosServiceUn+"/professionals/"+nexosProfUno1+"/appointments", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", nexosKey(t))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestPublicBooking_HTTP_ExistingCustomerContactIsNeverModified(t *testing.T) {
	router, db := nexosRouter(t)
	phone := uniquePhone()
	email := fmt.Sprintf("original%d@ejemplo.test", time.Now().UnixNano())
	book := func(step string, fromEnd int, phone, email string) {
		t.Helper()
		slot := lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, fromEnd)
		if rec := publicConfirmRequest(t, router, slot, phone, email); rec.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", step, rec.Code, rec.Body.String())
		}
	}
	otherEmail := fmt.Sprintf("distinto%d@ejemplo.test", time.Now().UnixNano())
	otherPhone := uniquePhone()

	book("primera cita", 20, phone, email)
	book("mismo teléfono, otro correo", 21, phone, otherEmail)
	book("mismo correo, otro teléfono", 22, otherPhone, email)

	if n := countNexos(t, db, `SELECT count(*) FROM customer WHERE phone = $1 AND email = $2`, phone, email); n != 1 {
		t.Fatalf("la ficha debe conservar su teléfono y su correo (coincidencias: %d)", n)
	}
	if n := countNexos(t, db, `SELECT count(*) FROM customer WHERE phone = $1 OR email = $2`, otherPhone, otherEmail); n != 0 {
		t.Fatalf("los datos distintos no deben quedar en ninguna ficha (hay %d)", n)
	}
	if n := countNexos(t, db, `SELECT count(*) FROM appointment a JOIN customer c ON c.id = a.customer_id WHERE c.phone = $1 AND a.origin = 'public'`, phone); n != 3 {
		t.Fatalf("las tres citas quedan en la misma ficha (hay %d)", n)
	}
}

// Tampoco se completa un dato que la ficha no tenía.
func TestPublicBooking_HTTP_MissingContactIsNotFilledIn(t *testing.T) {
	router, db := nexosRouter(t)
	phone := uniquePhone()
	if rec := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t),
		body: verifiedPhone(nexosBody(lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 23), "Cliente Sin Correo", phone, "", false))}); rec.Code != http.StatusCreated {
		t.Fatalf("ficha solo con teléfono: %d %s", rec.Code, rec.Body.String())
	}
	email := fmt.Sprintf("nuevo%d@ejemplo.test", time.Now().UnixNano())
	slot := lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 24)
	if rec := publicConfirmRequest(t, router, slot, phone, email); rec.Code != http.StatusCreated {
		t.Fatalf("reserva pública: %d %s", rec.Code, rec.Body.String())
	}
	if n := countNexos(t, db, `SELECT count(*) FROM customer WHERE phone = $1 AND email IS NULL`, phone); n != 1 {
		t.Fatalf("la ficha debe seguir sin correo (coincidencias: %d)", n)
	}
	// El correo de esta reserva queda en la cita: sus avisos van ahí (DEC-206).
	if n := countNexos(t, db, `SELECT count(*) FROM appointment WHERE notice_email = $1 AND notice_phone = $2 AND origin = 'public'`, email, phone); n != 1 {
		t.Fatalf("la cita guarda su contacto de aviso (coincidencias: %d)", n)
	}
}
