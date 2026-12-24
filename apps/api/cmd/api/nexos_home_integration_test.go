// Domicilio desde Nava Nexos (#915) contra PostgreSQL real: búsqueda, token, cita y
// que nada cambia para las citas sin dirección.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"nava-agenda/internal/modules/nexosaccess"
	"nava-agenda/internal/platform/database"
)

const nexosHomeText = "Carrera 7 # 71-21, apto 301"

func setHomeService(t *testing.T, db *database.DB, offers bool) {
	t.Helper()
	set := func(value bool) {
		err := db.InTenantTx(context.Background(), database.BusinessID(nexosShopUno), func(ctx context.Context, q database.Queries) error {
			_, err := q.Exec(ctx, `UPDATE business SET offers_home_service = $1 WHERE id = $2`, value, nexosShopUno)
			return err
		})
		if err != nil {
			t.Fatalf("offers_home_service: %v", err)
		}
	}
	set(offers)
	t.Cleanup(func() { set(false) })
}

// nexosLookup firma una búsqueda como lo hace Nava Nexos, sin Idempotency-Key.
func nexosLookup(router http.Handler, address string) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(map[string]any{"address": address})
	path := "/api/v1/integrations/nexos/businesses/" + nexosSlugUno + "/home-address"
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	req.Header.Set("X-Nexos-Timestamp", ts)
	req.Header.Set("X-Nexos-Signature", nexosaccess.Sign([]byte(nexosTestSecret), ts, http.MethodPost, path, "", raw))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestNexos_HTTP_HomeAddressLookupThenAppointment(t *testing.T) {
	router, db := nexosRouter(t)
	setHomeService(t, db, true)

	found := nexosLookup(router, nexosHomeText)
	if found.Code != http.StatusOK {
		t.Fatalf("lookup: %d %s", found.Code, found.Body.String())
	}
	var lookup struct {
		FormattedAddress string `json:"formattedAddress"`
		City             string `json:"city"`
		AddressToken     string `json:"addressToken"`
		PlateDiffers     *bool  `json:"plateDiffers"`
	}
	if err := json.Unmarshal(found.Body.Bytes(), &lookup); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if lookup.City == "" || lookup.AddressToken == "" || lookup.PlateDiffers == nil || *lookup.PlateDiffers || bytes.Contains(found.Body.Bytes(), []byte("latitude")) {
		t.Fatalf("respuesta: %s", found.Body.String())
	}

	slot := lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 4)
	body := nexosBody(slot, "Cliente Prueba Domicilio", uniquePhone(), "", false)
	body["homeService"] = map[string]any{"address": "Calle 99 # 1-1", "addressToken": lookup.AddressToken}
	other := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t), body: body})
	if other.Code != http.StatusUnprocessableEntity || problemCode(t, other) != "address-token-invalid" {
		t.Fatalf("otra dirección: %d %s", other.Code, other.Body.String())
	}

	body["homeService"] = map[string]any{"address": nexosHomeText, "addressToken": lookup.AddressToken}
	key := nexosKey(t)
	rec := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: key, body: body})
	if rec.Code != http.StatusCreated {
		t.Fatalf("cita: %d %s", rec.Code, rec.Body.String())
	}
	got := decodeNexos(t, rec)
	if bytes.Contains(rec.Body.Bytes(), []byte("Carrera")) {
		t.Fatal("la respuesta no devuelve la dirección")
	}
	stored := countNexos(t, db, `SELECT count(*) FROM appointment WHERE id = $1 AND is_home_service
		AND service_address = $2 AND service_latitude IS NOT NULL AND service_longitude IS NOT NULL`, got.AppointmentRef, nexosHomeText)
	if stored != 1 {
		t.Fatalf("la cita debe guardar el domicilio (filas: %d)", stored)
	}
	again := nexosRequest(router, nexosCall{slug: nexosSlugUno, key: key, body: body})
	if again.Code != http.StatusCreated || again.Header().Get("Idempotent-Replay") != "true" {
		t.Fatalf("replay: %d %s", again.Code, again.Body.String())
	}
}

func TestNexos_HTTP_HomeServiceRejections(t *testing.T) {
	router, db := nexosRouter(t)
	setHomeService(t, db, false)

	rec := nexosLookup(router, nexosHomeText)
	if rec.Code != http.StatusUnprocessableEntity || problemCode(t, rec) != "home-service-not-offered" {
		t.Fatalf("lookup sin domicilio: %d %s", rec.Code, rec.Body.String())
	}

	slot := lastFreeSlot(t, router, nexosSlugUno, nexosServiceUn, nexosProfUno1, 5)
	body := nexosBody(slot, "Cliente Prueba Domicilio", uniquePhone(), "", false)
	body["homeService"] = map[string]any{"address": nexosHomeText, "addressToken": "AAAA"}
	rec = nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t), body: body})
	if rec.Code != http.StatusUnprocessableEntity || problemCode(t, rec) != "home-service-not-offered" {
		t.Fatalf("cita sin domicilio: %d %s", rec.Code, rec.Body.String())
	}

	// Coordenadas sueltas: el contrato no las conoce.
	body["homeService"] = map[string]any{"address": nexosHomeText, "latitude": 4.6, "longitude": -74.0}
	rec = nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t), body: body})
	if rec.Code < 400 || rec.Code >= 500 {
		t.Fatalf("coordenadas sueltas: %d %s", rec.Code, rec.Body.String())
	}

	// Sin homeService la cita se crea como siempre, en el local.
	delete(body, "homeService")
	rec = nexosRequest(router, nexosCall{slug: nexosSlugUno, key: nexosKey(t), body: body})
	if rec.Code != http.StatusCreated {
		t.Fatalf("sin domicilio: %d %s", rec.Code, rec.Body.String())
	}
	local := countNexos(t, db, `SELECT count(*) FROM appointment WHERE id = $1 AND NOT is_home_service AND service_address IS NULL`, decodeNexos(t, rec).AppointmentRef)
	if local != 1 {
		t.Fatalf("debe quedar en el local (filas: %d)", local)
	}
}
