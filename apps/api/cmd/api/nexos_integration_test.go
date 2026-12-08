// Pruebas de integración del endpoint con el que Nava Nexos crea citas, contra el
// router REAL (buildRouter) y PostgreSQL real con el rol de la API. Requieren las
// migraciones aplicadas (incluida 20261206170000_nexos_business_link_and_origin.sql) y
// database/testdata/nexos_vinculo.sql cargado.
//
//	export TEST_DATABASE_URL="postgres://agenda_app:app_test@localhost:5432/postgres?sslmode=disable"
//	go test -race ./cmd/api/...
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"nava-agenda/internal/modules/nexosaccess"
	"nava-agenda/internal/platform/database"
)

const (
	nexosTestSecret = "nexos-secret-de-prueba-0123456789abcdef"

	nexosShopUno   = "0e0e0001-0000-4000-8000-000000000001"
	nexosSlugUno   = "barberia-nexos-uno"
	nexosSlugDos   = "barberia-nexos-dos" // sin vínculo con Nexos
	nexosServiceUn = "0e0e0101-0000-4000-8000-000000000101"
	nexosProfUno1  = "0e0e0011-0000-4000-8000-000000000011"
	nexosServiceDo = "0e0e0201-0000-4000-8000-000000000201"
	nexosProfDos1  = "0e0e0021-0000-4000-8000-000000000021"
)

func nexosRouter(t *testing.T) (http.Handler, *database.DB) {
	t.Helper()
	db := setupTestDB(t)
	cfg := testRouterConfig()
	cfg.NexosServiceSecret = nexosTestSecret
	router, err := buildRouter(db, discardLogger(), cfg)
	if err != nil {
		t.Fatalf("buildRouter: %v", err)
	}
	return router, db
}

type nexosCall struct {
	slug      string
	key       string
	body      any
	secret    string
	timestamp time.Time
}

// nexosRequest firma y envía una llamada como lo hace Nava Nexos.
func nexosRequest(router http.Handler, c nexosCall) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(c.body)
	path := "/api/v1/integrations/nexos/businesses/" + c.slug + "/appointments"
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", c.key)
	stamp := c.timestamp
	if stamp.IsZero() {
		stamp = time.Now()
	}
	ts := strconv.FormatInt(stamp.Unix(), 10)
	secret := c.secret
	if secret == "" {
		secret = nexosTestSecret
	}
	req.Header.Set("X-Nexos-Timestamp", ts)
	req.Header.Set("X-Nexos-Signature", nexosaccess.Sign([]byte(secret), ts, http.MethodPost, path, c.key, raw))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

var nexosKeySeq struct {
	sync.Mutex
	n int
}

// nexosKey da una clave de idempotencia distinta por prueba y por corrida.
func nexosKey(t *testing.T) string {
	nexosKeySeq.Lock()
	defer nexosKeySeq.Unlock()
	nexosKeySeq.n++
	// La clave solo admite letras, dígitos, punto, guion y guion bajo.
	safe := regexp.MustCompile(`[^A-Za-z0-9._-]`).ReplaceAllString(t.Name(), "_")
	return fmt.Sprintf("nexos-%s-%d-%d", safe, time.Now().UnixNano(), nexosKeySeq.n)
}

// lastFreeSlot devuelve la última franja libre del profesional (lejos de la que usan otras suites).
func lastFreeSlot(t *testing.T, router http.Handler, slug, serviceID, professionalID string, fromEnd int) time.Time {
	t.Helper()
	rec := doPublicAvailabilityRequest(router, slug, serviceID, professionalID)
	if rec.Code != http.StatusOK {
		t.Fatalf("availability: %d %s", rec.Code, rec.Body.String())
	}
	var body availabilityResponseBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode availability: %v", err)
	}
	if len(body.Slots) <= fromEnd {
		t.Fatalf("hay solo %d franjas libres", len(body.Slots))
	}
	return body.Slots[len(body.Slots)-1-fromEnd].StartsAt
}

func nexosBody(slot time.Time, name, phone, email string, notifyEmail bool) map[string]any {
	customer := map[string]any{"name": name}
	if phone != "" {
		customer["phone"] = phone
	}
	if email != "" {
		customer["email"] = email
	}
	return map[string]any{
		"serviceId":      nexosServiceUn,
		"professionalId": nexosProfUno1,
		"startsAt":       slot.UTC().Format(time.RFC3339),
		"customer":       customer,
		"notify":         map[string]any{"email": notifyEmail, "whatsapp": false},
	}
}

type nexosCreated struct {
	AppointmentRef   string `json:"appointmentRef"`
	StartsAt         string `json:"startsAt"`
	ServiceName      string `json:"serviceName"`
	ProfessionalName string `json:"professionalName"`
	ManageURL        string `json:"manageUrl"`
	Notified         struct {
		Email    string `json:"email"`
		WhatsApp string `json:"whatsapp"`
	} `json:"notified"`
}

func decodeNexos(t *testing.T, rec *httptest.ResponseRecorder) nexosCreated {
	t.Helper()
	var out nexosCreated
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	return out
}

func countNexos(t *testing.T, db *database.DB, query string, args ...any) int {
	t.Helper()
	var n int
	err := db.InTenantTx(context.Background(), database.BusinessID(nexosShopUno), func(ctx context.Context, q database.Queries) error {
		return q.QueryRow(ctx, query, args...).Scan(&n)
	})
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

// uniquePhone da un celular colombiano válido distinto por prueba, sin datos reales.
func uniquePhone() string {
	return fmt.Sprintf("+57300%07d", time.Now().UnixNano()%10_000_000)
}

func TestNexos_HTTP_Creates201WithOriginNexosAndAManageLink(t *testing.T) {
	router, db := nexosRouter(t)
	slot := lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 0)
	phone := uniquePhone()

	rec := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t),
		body: nexosBody(slot, "Cliente Prueba Nexos", phone, "nexos.prueba@ejemplo.test", true)})
	if rec.Code != http.StatusCreated {
		t.Fatalf("esperaba 201, llegó %d: %s", rec.Code, rec.Body.String())
	}
	got := decodeNexos(t, rec)
	if got.AppointmentRef == "" || got.ServiceName != "Corte Nexos Uno" || got.ProfessionalName != "Profesional Nexos Uno-1" {
		t.Fatalf("respuesta inesperada: %+v", got)
	}
	if got.Notified.Email != "sent" || got.Notified.WhatsApp != "disabled" {
		t.Fatalf("notified = %+v, quería email sent y whatsapp disabled", got.Notified)
	}
	if got.ManageURL == "" && testRouterConfig().PublicWebBaseURL != "" {
		t.Fatal("falta manageUrl")
	}
	origin := countNexos(t, db, `SELECT count(*) FROM appointment WHERE id = $1 AND origin = 'nexos' AND status = 'confirmed'`, got.AppointmentRef)
	if origin != 1 {
		t.Fatalf("la cita debe quedar confirmada y con origen nexos (filas: %d)", origin)
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"appointmentRef"`)) || bytes.Contains(rec.Body.Bytes(), []byte(phone)) {
		t.Fatal("la respuesta no debe devolver el teléfono del cliente")
	}
}

func TestNexos_HTTP_RejectsBadSignaturesWithUniform401(t *testing.T) {
	router, _ := nexosRouter(t)
	slot := lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 1)
	body := nexosBody(slot, "Cliente Prueba Firma", uniquePhone(), "", false)

	cases := map[string]nexosCall{
		"otro secreto":         {slug: nexosSlugUno, key: nexosKey(t), body: body, secret: "otro-secreto-de-prueba-0123456789abcdef"},
		"marca vieja (replay)": {slug: nexosSlugUno, key: nexosKey(t), body: body, timestamp: time.Now().Add(-10 * time.Minute)},
		"marca del futuro":     {slug: nexosSlugUno, key: nexosKey(t), body: body, timestamp: time.Now().Add(10 * time.Minute)},
	}
	var first *httptest.ResponseRecorder
	for name, call := range cases {
		rec := nexosRequest(router, call)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: esperaba 401, llegó %d", name, rec.Code)
		}
		if first == nil {
			first = rec
		}
	}

	// Sin cabeceras de firma.
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/integrations/nexos/businesses/"+nexosSlugUno+"/appointments", bytes.NewReader(raw))
	req.Header.Set("Idempotency-Key", nexosKey(t))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("sin firma: esperaba 401, llegó %d", rec.Code)
	}

	// Una firma de otro negocio (otra ruta) no sirve en este.
	path := "/api/v1/integrations/nexos/businesses/" + nexosSlugDos + "/appointments"
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	key := nexosKey(t)
	foreign := nexosaccess.Sign([]byte(nexosTestSecret), ts, http.MethodPost, path, key, raw)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/integrations/nexos/businesses/"+nexosSlugUno+"/appointments", bytes.NewReader(raw))
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("X-Nexos-Timestamp", ts)
	req.Header.Set("X-Nexos-Signature", foreign)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("firma de otra ruta: esperaba 401, llegó %d", rec.Code)
	}
}

// El secreto de servicio es de Nexos para TODO negocio, pero solo crea citas donde Nexos
// está habilitado: un negocio sin vínculo y uno inexistente responden idéntico.
func TestNexos_HTTP_UnlinkedBusinessIsIndistinguishableFromUnknown(t *testing.T) {
	router, db := nexosRouter(t)
	slot := lastFreeSlot(t, router, nexosSlugDos, nexosServiceDo, nexosProfDos1, 0)
	body := map[string]any{
		"serviceId": nexosServiceDo, "professionalId": nexosProfDos1,
		"startsAt": slot.UTC().Format(time.RFC3339),
		"customer": map[string]any{"name": "Cliente Prueba Dos", "phone": uniquePhone()},
		"notify":   map[string]any{"email": false},
	}
	unlinked := nexosRequest(router, nexosCall{slug: nexosSlugDos, key: nexosKey(t), body: body})
	unknown := nexosRequest(router, nexosCall{slug: "barberia-que-no-existe", key: nexosKey(t), body: body})
	if unlinked.Code != http.StatusNotFound || unknown.Code != http.StatusNotFound {
		t.Fatalf("esperaba 404 y 404, llegó %d y %d", unlinked.Code, unknown.Code)
	}
	type problem struct {
		Type, Title, Detail, Code string
		Status                    int
	}
	var a, b problem
	_ = json.Unmarshal(unlinked.Body.Bytes(), &a)
	_ = json.Unmarshal(unknown.Body.Bytes(), &b)
	if a != b {
		t.Fatalf("el 404 del negocio sin vínculo debe ser idéntico al del inexistente: %+v vs %+v", a, b)
	}

	// Nada se creó en el negocio sin vínculo (se mira con su propio contexto).
	var created int
	err := db.InTenantTx(context.Background(), database.BusinessID("0e0e0002-0000-4000-8000-000000000002"), func(ctx context.Context, q database.Queries) error {
		return q.QueryRow(ctx, `SELECT count(*) FROM appointment WHERE origin = 'nexos'`).Scan(&created)
	})
	if err != nil || created != 0 {
		t.Fatalf("el negocio sin vínculo no debe tener citas de Nexos (n=%d, err=%v)", created, err)
	}
}

func TestNexos_HTTP_ContactNeedsAtLeastOneAndEmailNotifyNeedsEmail(t *testing.T) {
	router, _ := nexosRouter(t)
	slot := lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 2)

	t.Run("ni teléfono ni correo", func(t *testing.T) {
		rec := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t), body: nexosBody(slot, "Cliente Sin Contacto", "", "", false)})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("esperaba 422, llegó %d: %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("aviso por correo sin correo", func(t *testing.T) {
		rec := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t), body: nexosBody(slot, "Cliente Solo Telefono", uniquePhone(), "", true)})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("esperaba 422, llegó %d: %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("formato inválido de lo que sí llega", func(t *testing.T) {
		rec := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t), body: nexosBody(slot, "Cliente Malo", "no-es-telefono", "", false)})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("esperaba 422, llegó %d", rec.Code)
		}
	})
	t.Run("solo teléfono, sin aviso por correo", func(t *testing.T) {
		rec := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t), body: nexosBody(slot, "Cliente Solo Telefono", uniquePhone(), "", false)})
		if rec.Code != http.StatusCreated {
			t.Fatalf("esperaba 201, llegó %d: %s", rec.Code, rec.Body.String())
		}
		if got := decodeNexos(t, rec); got.Notified.Email != "skipped" {
			t.Fatalf("notified.email = %q, quería skipped", got.Notified.Email)
		}
	})
}

func TestNexos_HTTP_SameKeyAndBodyReturnsTheSameAppointmentOnce(t *testing.T) {
	router, db := nexosRouter(t)
	slot := lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 3)
	call := nexosCall{slug: nexosSlugUno, key: nexosKey(t),
		body: nexosBody(slot, "Cliente Reintento", uniquePhone(), "reintento@ejemplo.test", true)}

	first := nexosRequest(router, call)
	again := nexosRequest(router, call)
	if first.Code != http.StatusCreated || again.Code != http.StatusCreated {
		t.Fatalf("esperaba 201 y 201, llegó %d y %d: %s", first.Code, again.Code, again.Body.String())
	}
	a, b := decodeNexos(t, first), decodeNexos(t, again)
	if a.AppointmentRef != b.AppointmentRef || a.StartsAt != b.StartsAt {
		t.Fatalf("la repetición debe devolver la misma cita: %+v vs %+v", a, b)
	}
	// El enlace de gestión lleva el token en claro: va solo en la primera respuesta y no se
	// guarda en el cuerpo de idempotencia (24 h). El cliente ya lo tiene en el correo.
	if b.ManageURL != "" {
		t.Fatalf("la repetición no debe reexponer el enlace de gestión (llegó %q)", b.ManageURL)
	}
	var stored string
	err := db.InTenantTx(context.Background(), database.BusinessID(nexosShopUno), func(ctx context.Context, q database.Queries) error {
		return q.QueryRow(ctx, `SELECT response_body FROM idempotency_record WHERE idempotency_key = $1`, call.key).Scan(&stored)
	})
	if err != nil {
		t.Fatalf("leer el cuerpo almacenado: %v", err)
	}
	if strings.Contains(stored, "mi-turno") || strings.Contains(stored, "manageUrl") {
		t.Fatalf("el cuerpo de idempotencia no debe guardar el enlace de gestión: %s", stored)
	}
	if again.Header().Get("Idempotent-Replay") != "true" {
		t.Fatal("la repetición debe marcarse con Idempotent-Replay")
	}
	if b.Notified.Email != "unknown" {
		t.Fatalf("en la repetición el correo no se vuelve a enviar y su estado es unknown (llegó %q)", b.Notified.Email)
	}
	if n := countNexos(t, db, `SELECT count(*) FROM appointment WHERE id = $1`, a.AppointmentRef); n != 1 {
		t.Fatalf("debe existir una sola cita (hay %d)", n)
	}

	// Misma clave con otro cuerpo: conflicto de idempotencia, no una cita nueva.
	other := call
	other.body = nexosBody(slot, "Otro Cliente Distinto", uniquePhone(), "", false)
	if rec := nexosRequest(router, other); rec.Code != http.StatusConflict {
		t.Fatalf("misma clave y otro cuerpo: esperaba 409, llegó %d", rec.Code)
	}
}

// Dos envíos simultáneos con la misma clave y el mismo cuerpo crean UNA cita y ambos
// reciben la misma referencia.
func TestNexos_HTTP_ConcurrentSameKeyCreatesOneAppointment(t *testing.T) {
	router, db := nexosRouter(t)
	slot := lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 4)
	call := nexosCall{slug: nexosSlugUno, key: nexosKey(t),
		body: nexosBody(slot, "Cliente Simultaneo", uniquePhone(), "simultaneo@ejemplo.test", true)}

	const workers = 6
	results := make([]*httptest.ResponseRecorder, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i] = nexosRequest(router, call)
		}(i)
	}
	close(start)
	wg.Wait()

	// Todos reciben el 201 con la misma cita: quien llega mientras la primera llamada sigue
	// en curso espera y recibe la misma respuesta, no un conflicto.
	refs := map[string]int{}
	for i, rec := range results {
		if rec.Code != http.StatusCreated {
			t.Fatalf("envío %d: esperaba 201, llegó %d %s", i, rec.Code, rec.Body.String())
		}
		refs[decodeNexos(t, rec).AppointmentRef]++
	}
	if len(refs) != 1 {
		t.Fatalf("todas las respuestas 201 deben compartir una sola cita (refs: %v)", refs)
	}
	for ref := range refs {
		if n := countNexos(t, db, `SELECT count(*) FROM appointment WHERE id = $1`, ref); n != 1 {
			t.Fatalf("debe existir una sola cita (hay %d)", n)
		}
	}
	if n := countNexos(t, db, `SELECT count(*) FROM appointment WHERE professional_id = $1 AND starts_at = $2`, nexosProfUno1, slot); n != 1 {
		t.Fatalf("la franja debe tener una sola cita (hay %d)", n)
	}
}

// Claves distintas para la MISMA franja: la exclusión de PostgreSQL deja pasar a una sola.
func TestNexos_HTTP_ConcurrentDifferentKeysSameSlotOnlyOneWins(t *testing.T) {
	router, db := nexosRouter(t)
	slot := lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 5)

	const workers = 6
	results := make([]*httptest.ResponseRecorder, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i] = nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t),
				body: nexosBody(slot, fmt.Sprintf("Cliente Carrera %d", i), fmt.Sprintf("+57310%06d%d", time.Now().UnixNano()%1_000_000, i), "", false)})
		}(i)
	}
	close(start)
	wg.Wait()

	won, lost := 0, 0
	for i, rec := range results {
		switch rec.Code {
		case http.StatusCreated:
			won++
		case http.StatusConflict:
			lost++
			var p struct {
				Alternatives []struct {
					StartsAt         time.Time `json:"startsAt"`
					ProfessionalID   string    `json:"professionalId"`
					ProfessionalName string    `json:"professionalName"`
				} `json:"alternatives"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &p)
			if len(p.Alternatives) == 0 || len(p.Alternatives) > 3 {
				t.Fatalf("envío %d: el 409 debe traer de 1 a 3 alternativas (trae %d)", i, len(p.Alternatives))
			}
			for _, alt := range p.Alternatives {
				if alt.ProfessionalID != nexosProfUno1 || alt.ProfessionalName != "Profesional Nexos Uno-1" || alt.StartsAt.Equal(slot) {
					t.Fatalf("alternativa inesperada: %+v", alt)
				}
			}
		default:
			t.Fatalf("envío %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if won != 1 || lost != workers-1 {
		t.Fatalf("debía ganar exactamente una (ganaron %d, perdieron %d)", won, lost)
	}
	if n := countNexos(t, db, `SELECT count(*) FROM appointment WHERE professional_id = $1 AND starts_at = $2 AND occupies_schedule`, nexosProfUno1, slot); n != 1 {
		t.Fatalf("la franja debe tener una sola cita que ocupa agenda (hay %d)", n)
	}
}

func TestNexos_HTTP_PolicyViolationIs422WithAStableCode(t *testing.T) {
	router, _ := nexosRouter(t)
	rec := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t),
		body: nexosBody(time.Now().Add(-2*time.Hour), "Cliente Pasado", uniquePhone(), "", false)})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("esperaba 422, llegó %d: %s", rec.Code, rec.Body.String())
	}
	var p struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if p.Code != "antelacion" {
		t.Fatalf("code = %q, quería antelacion", p.Code)
	}

	far := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t),
		body: nexosBody(time.Now().Add(30*24*time.Hour), "Cliente Lejano", uniquePhone(), "", false)})
	_ = json.Unmarshal(far.Body.Bytes(), &p)
	if far.Code != http.StatusUnprocessableEntity || p.Code != "otro" {
		t.Fatalf("más allá de la ventana: %d code=%q, quería 422 otro", far.Code, p.Code)
	}
}

// Un cliente que ya existe se reutiliza por el dato que llega, sin duplicarlo, y nunca se
// le borra el dato que no llegó (DEC-205).
func TestNexos_HTTP_ReconcilesExistingCustomerWithoutDuplicating(t *testing.T) {
	router, db := nexosRouter(t)
	phone := uniquePhone()
	email := fmt.Sprintf("recon%d@ejemplo.test", time.Now().UnixNano())

	first := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t),
		body: nexosBody(lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 6), "Cliente Completo", phone, email, false)})
	if first.Code != http.StatusCreated {
		t.Fatalf("primera cita: %d %s", first.Code, first.Body.String())
	}
	// Solo teléfono: reutiliza al mismo cliente.
	byPhone := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t),
		body: nexosBody(lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 7), "Cliente Completo", phone, "", false)})
	// Solo correo: reutiliza al mismo cliente.
	byEmail := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t),
		body: nexosBody(lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 8), "Cliente Completo", "", email, false)})
	if byPhone.Code != http.StatusCreated || byEmail.Code != http.StatusCreated {
		t.Fatalf("esperaba 201 y 201, llegó %d y %d: %s %s", byPhone.Code, byEmail.Code, byPhone.Body.String(), byEmail.Body.String())
	}
	if n := countNexos(t, db, `SELECT count(*) FROM customer WHERE phone = $1 OR email = $2`, phone, email); n != 1 {
		t.Fatalf("debe existir un solo cliente para ese teléfono/correo (hay %d)", n)
	}
	if n := countNexos(t, db, `SELECT count(*) FROM customer WHERE phone = $1 AND email = $2`, phone, email); n != 1 {
		t.Fatal("el cliente conserva teléfono y correo aunque llegaran por separado")
	}
	if n := countNexos(t, db, `SELECT count(*) FROM appointment a JOIN customer c ON c.id = a.customer_id WHERE c.phone = $1 AND a.origin = 'nexos'`, phone); n != 3 {
		t.Fatalf("el cliente debe tener sus 3 citas de Nexos (tiene %d)", n)
	}
}

// Nexos reutiliza la ficha SIN tocarle el contacto: quien escribe en el chat no está
// verificado y no puede atar su correo (o teléfono) a la ficha de otra persona.
func TestNexos_HTTP_ExistingCustomerContactIsNeverOverwritten(t *testing.T) {
	router, db := nexosRouter(t)
	phone := uniquePhone()
	email := fmt.Sprintf("victima%d@ejemplo.test", time.Now().UnixNano())
	if rec := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t),
		body: nexosBody(lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 9), "Cliente Original", phone, email, false)}); rec.Code != http.StatusCreated {
		t.Fatalf("primera cita: %d %s", rec.Code, rec.Body.String())
	}

	// Mismo teléfono con OTRO correo: la cita se agenda, pero la ficha conserva el suyo.
	otherEmail := fmt.Sprintf("intruso%d@ejemplo.test", time.Now().UnixNano())
	if rec := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t),
		body: nexosBody(lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 10), "Cliente Original", phone, otherEmail, false)}); rec.Code != http.StatusCreated {
		t.Fatalf("mismo teléfono, otro correo: %d %s", rec.Code, rec.Body.String())
	}
	if n := countNexos(t, db, `SELECT count(*) FROM customer WHERE phone = $1 AND email = $2`, phone, email); n != 1 {
		t.Fatalf("la ficha debe conservar su correo original (coincidencias: %d)", n)
	}
	if n := countNexos(t, db, `SELECT count(*) FROM customer WHERE email = $1`, otherEmail); n != 0 {
		t.Fatalf("el correo recibido por Nexos no debe quedar atado a la ficha (hay %d)", n)
	}

	// Mismo correo con OTRO teléfono: igual, la ficha conserva su teléfono.
	otherPhone := uniquePhone()
	if rec := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t),
		body: nexosBody(lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 11), "Cliente Original", otherPhone, email, false)}); rec.Code != http.StatusCreated {
		t.Fatalf("mismo correo, otro teléfono: %d %s", rec.Code, rec.Body.String())
	}
	if n := countNexos(t, db, `SELECT count(*) FROM customer WHERE phone = $1 AND email = $2`, phone, email); n != 1 {
		t.Fatalf("la ficha debe conservar su teléfono original (coincidencias: %d)", n)
	}
	if n := countNexos(t, db, `SELECT count(*) FROM customer WHERE phone = $1`, otherPhone); n != 0 {
		t.Fatalf("el teléfono recibido por Nexos no debe quedar atado a la ficha (hay %d)", n)
	}
	if n := countNexos(t, db, `SELECT count(*) FROM appointment a JOIN customer c ON c.id = a.customer_id WHERE c.phone = $1 AND c.email = $2 AND a.origin = 'nexos'`, phone, email); n != 3 {
		t.Fatalf("las tres citas quedan en la misma ficha (hay %d)", n)
	}
}

// La ventana de la marca de tiempo es de ±300 s: dentro se acepta, fuera es 401.
func TestNexos_HTTP_TimestampWindowEdges(t *testing.T) {
	router, _ := nexosRouter(t)
	for i, tc := range []struct {
		offset time.Duration
		want   int
	}{
		{-295 * time.Second, http.StatusCreated},
		{295 * time.Second, http.StatusCreated},
		{-305 * time.Second, http.StatusUnauthorized},
		{305 * time.Second, http.StatusUnauthorized},
	} {
		slot := lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 12+i)
		rec := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t), timestamp: time.Now().Add(tc.offset),
			body: nexosBody(slot, "Cliente Ventana", uniquePhone(), "", false)})
		if rec.Code != tc.want {
			t.Fatalf("desfase %v: esperaba %d, llegó %d", tc.offset, tc.want, rec.Code)
		}
	}
}
