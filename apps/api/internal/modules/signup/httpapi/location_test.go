package httpapi_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"nava-agenda/internal/modules/signup"
	signuphttpapi "nava-agenda/internal/modules/signup/httpapi"
	"nava-agenda/internal/platform/clientip"
	"nava-agenda/internal/platform/httpserver"
)

type geocoder struct {
	point signup.Point
	err   error
	calls int
}

func (g *geocoder) Geocode(context.Context, string) (signup.Point, error) {
	g.calls++
	return g.point, g.err
}

func routerWithGeocoder(r *repo, g signup.Geocoder) http.Handler {
	svc := signup.NewService(signup.Deps{
		Repo: r, Hasher: hasher{}, Limiter: limiter{}, CodeLimiter: limiter{}, Sender: &sender{}, Secret: []byte("s"),
		WhatsAppAvailable: true, Geocoder: g,
		ValidatePassword: func(string, string) error { return nil },
		ValidateLogo:     func(d string, _ []byte) (string, error) { return d, nil },
	})
	trusted, _ := clientip.ParseTrustedProxies(nil)
	h := signuphttpapi.NewHandler(svc, trusted)
	mux, _ := httpserver.NewRouter(slog.New(slog.DiscardHandler))
	mux.Post("/api/v1/public/signup/{token}/code", h.SendCode)
	mux.Post("/api/v1/public/signup/{token}", h.Register)
	return mux
}

const locationCodeBody = `{"email":"solo@ejemplo.test","phone":"+573001112233","fullName":"Ana Pérez","password":"una-clave-larga",` +
	`"passwordConfirmation":"una-clave-larga","businessName":"","brandAccent":"emerald","channel":"email",` +
	`"hasPhysicalLocation":true,"address":"Calle 10 # 5-20, Bogotá","offersHomeService":true}`

func TestSendCode_IndependentReturnsTheResolvedPoint(t *testing.T) {
	g := &geocoder{point: signup.Point{Latitude: 4.6532, Longitude: -74.0836}}
	rec := sendCode(routerWithGeocoder(&repo{accountType: "independiente"}, g), token(t), locationCodeBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("respuesta = %d %s", rec.Code, rec.Body.String())
	}
	var body signuphttpapi.SendCodeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Latitude == nil || body.Longitude == nil ||
		*body.Latitude != 4.6532 || *body.Longitude != -74.0836 {
		t.Fatalf("cuerpo = %s %v", rec.Body.String(), err)
	}
	if g.calls != 1 {
		t.Fatalf("se ubica una vez: %d", g.calls)
	}
}

func TestSendCode_WithoutAnAddressTheResponseCarriesNoPoint(t *testing.T) {
	body := strings.Replace(locationCodeBody, `"hasPhysicalLocation":true,"address":"Calle 10 # 5-20, Bogotá"`, `"hasPhysicalLocation":false`, 1)
	rec := sendCode(routerWithGeocoder(&repo{accountType: "independiente"}, &geocoder{}), token(t), body)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "latitude") {
		t.Fatalf("sin dirección no hay punto: %d %s", rec.Code, rec.Body.String())
	}
}

func TestSendCode_LocationProblems(t *testing.T) {
	cases := []struct {
		name    string
		repo    *repo
		geo     signup.Geocoder
		body    string
		status  int
		problem string
	}{
		{"la dirección no se ubica", &repo{accountType: "independiente"}, &geocoder{err: signup.ErrAddressUnresolvable}, locationCodeBody, http.StatusUnprocessableEntity, "validation-error"},
		{"el geocodificador no responde", &repo{accountType: "independiente"}, &geocoder{err: signup.ErrGeocoderUnavailable}, locationCodeBody, http.StatusUnprocessableEntity, "validation-error"},
		{"el independiente no respondió", &repo{accountType: "independiente"}, &geocoder{}, strings.Replace(locationCodeBody, `"hasPhysicalLocation":true,`, ``, 1), http.StatusUnprocessableEntity, "validation-error"},
		{"la empresa no envía ubicación", &repo{accountType: "empresa"}, &geocoder{}, locationCodeBody, http.StatusUnprocessableEntity, "validation-error"},
		{"latitud que no es número", &repo{accountType: "independiente"}, &geocoder{}, strings.Replace(locationCodeBody, `"offersHomeService":true`, `"latitude":"x"`, 1), http.StatusBadRequest, "invalid-request"},
	}
	for _, c := range cases {
		rec := sendCode(routerWithGeocoder(c.repo, c.geo), token(t), c.body)
		if rec.Code != c.status || !strings.Contains(rec.Body.String(), c.problem) {
			t.Fatalf("%s: %d %s", c.name, rec.Code, rec.Body.String())
		}
		if len(c.repo.requested) != 0 {
			t.Fatalf("%s: no se gasta el código", c.name)
		}
	}
}

func TestRegister_IndependentLocationFieldsReachTheRepository(t *testing.T) {
	r := &repo{accountType: "independiente", outcome: signup.OutcomeCreated}
	g := &geocoder{}
	fields := goodFields()
	fields["hasPhysicalLocation"], fields["address"] = "true", "Calle 10 # 5-20, Bogotá"
	fields["latitude"], fields["longitude"], fields["offersHomeService"] = "4.6532", "-74.0836", "true"
	if rec := post(routerWithGeocoder(r, g), token(t), fields, nil, t); rec.Code != http.StatusCreated {
		t.Fatalf("respuesta = %d %s", rec.Code, rec.Body.String())
	}
	loc := r.got[0].Location
	if loc == nil || !loc.HasPlace || !loc.OffersHomeService || *loc.Address != "Calle 10 # 5-20, Bogotá" ||
		loc.Point == nil || loc.Point.Latitude != 4.6532 || loc.Point.Longitude != -74.0836 {
		t.Fatalf("ubicación = %+v", loc)
	}
	if g.calls != 0 {
		t.Fatalf("con el punto en el formulario no se vuelve a ubicar: %d", g.calls)
	}
}

func TestRegister_LocationFieldsMalformedAreBadRequest(t *testing.T) {
	for name, set := range map[string]map[string]string{
		"booleano":  {"hasPhysicalLocation": "quizá"},
		"domicilio": {"hasPhysicalLocation": "false", "offersHomeService": "1"},
		"latitud":   {"hasPhysicalLocation": "true", "address": "Calle 1", "latitude": "norte", "longitude": "1"},
		"longitud":  {"hasPhysicalLocation": "true", "address": "Calle 1", "latitude": "1", "longitude": "NaN"},
	} {
		fields := goodFields()
		for k, v := range set {
			fields[k] = v
		}
		r := &repo{accountType: "independiente", outcome: signup.OutcomeCreated}
		rec := post(routerWithGeocoder(r, &geocoder{}), token(t), fields, nil, t)
		if rec.Code != http.StatusBadRequest || len(r.got) != 0 {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
}
