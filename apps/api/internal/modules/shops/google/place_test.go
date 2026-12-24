package google_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"nava-agenda/internal/modules/shops"
	"nava-agenda/internal/modules/shops/google"
)

const placeText = "Calle 10 # 5-20"

func placeServer(t *testing.T, body string, seen *url.Values) *google.Geocoder {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			*seen = r.URL.Query()
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return google.New(google.Config{APIKey: "clave-de-prueba", URL: server.URL})
}

func result(partial bool, locationType string) string {
	p := "false"
	if partial {
		p = "true"
	}
	return `{"partial_match":` + p + `,"formatted_address":"Cl. 10 #5-20, Bogotá, Colombia",` +
		`"address_components":[{"long_name":"Cundinamarca","types":["administrative_area_level_1"]},{"long_name":"Bogotá","types":["locality","political"]}],` +
		`"geometry":{"location":{"lat":4.6,"lng":-74.08},"location_type":"` + locationType + `"}}`
}

func TestFindPlace_AsksOnlyColombiaWithABiasAndReturnsTheCity(t *testing.T) {
	var seen url.Values
	g := placeServer(t, `{"status":"OK","results":[`+result(false, "ROOFTOP")+`]}`, &seen)

	got, err := g.FindPlace(context.Background(), placeText, &shops.Coordinates{Latitude: 4.6, Longitude: -74.08})
	if err != nil {
		t.Fatalf("FindPlace: %v", err)
	}
	if got.City != "Bogotá" || got.Point.Latitude != 4.6 || got.Formatted == "" {
		t.Fatalf("resultado: %+v", got)
	}
	if seen.Get("components") != "country:CO" || seen.Get("language") != "es" || !strings.Contains(seen.Get("bounds"), "|") {
		t.Fatalf("consulta: %v", seen)
	}
}

func TestFindPlace_RejectsAnythingButOnePreciseResult(t *testing.T) {
	for name, body := range map[string]string{
		"sin resultados": `{"status":"ZERO_RESULTS","results":[]}`,
		"parcial":        `{"status":"OK","results":[` + result(true, "ROOFTOP") + `]}`,
		"aproximado":     `{"status":"OK","results":[` + result(false, "APPROXIMATE") + `]}`,
		"varios":         `{"status":"OK","results":[` + result(false, "ROOFTOP") + `,` + result(false, "ROOFTOP") + `]}`,
	} {
		if _, err := placeServer(t, body, nil).FindPlace(context.Background(), placeText, nil); !errors.Is(err, shops.ErrAddressUnresolvable) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestFindPlace_ProviderFailuresAreUnavailableAndNeverLogTheAddressOrKey(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	defer down.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	for name, cfg := range map[string]google.Config{
		"sin clave": {Logger: logger},
		"http 502":  {APIKey: "clave-de-prueba", URL: down.URL, Logger: logger},
		"red":       {APIKey: "clave-de-prueba", URL: closed.URL, Logger: logger},
	} {
		if _, err := google.New(cfg).FindPlace(context.Background(), placeText, nil); !errors.Is(err, shops.ErrGeocoderUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, body := range map[string]string{"cuota": `{"status":"OVER_QUERY_LIMIT"}`, "cuerpo": `no es json`} {
		g := placeServer(t, body, nil)
		if _, err := g.FindPlace(context.Background(), placeText, nil); !errors.Is(err, shops.ErrGeocoderUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if strings.Contains(logs.String(), "Calle") || strings.Contains(logs.String(), "clave-de-prueba") {
		t.Fatalf("los registros filtran datos: %s", logs.String())
	}
}

func TestSimulatedFindPlace(t *testing.T) {
	got, err := google.Simulated{}.FindPlace(context.Background(), placeText, nil)
	if err != nil || got.City != "Bogotá" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := (google.Simulated{}).FindPlace(context.Background(), "x", nil); !errors.Is(err, shops.ErrAddressUnresolvable) {
		t.Fatalf("corta: %v", err)
	}
}
