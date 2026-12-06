package signup_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"nava-agenda/internal/modules/signup"
	"nava-agenda/internal/platform/apperr"
)

// fakeGeocoder cuenta las consultas: el punto debe ubicarse una sola vez (DEC-202).
type fakeGeocoder struct {
	point signup.Point
	err   error
	calls []string
}

func (g *fakeGeocoder) Geocode(_ context.Context, address string) (signup.Point, error) {
	g.calls = append(g.calls, address)
	return g.point, g.err
}

func locationService(repo *fakeRepo, geo signup.Geocoder) (*signup.Service, *fakeSender) {
	sender := &fakeSender{}
	return signup.NewService(signup.Deps{
		Repo: repo, Hasher: fakeHasher{},
		ValidatePassword: func(string, string) error { return nil },
		ValidateLogo:     func(d string, _ []byte) (string, error) { return d, nil },
		Limiter:          fakeLimiter{}, CodeLimiter: fakeLimiter{}, Sender: sender,
		Secret: []byte("secreto-de-prueba"), WhatsAppAvailable: true, Geocoder: geo,
	}), sender
}

func boolPtr(b bool) *bool        { return &b }
func floatPtr(f float64) *float64 { return &f }
func independentRequest(t *testing.T) signup.Request {
	req := goodRequest(t)
	req.HasPhysicalLocation = boolPtr(true)
	req.Address = "  Calle 10 # 5-20,   Bogotá "
	return req
}

func TestSendCode_IndependentAddressIsGeocodedOnceAndThePointComesBack(t *testing.T) {
	repo := &fakeRepo{accountType: "independiente"}
	geo := &fakeGeocoder{point: signup.Point{Latitude: 4.6532, Longitude: -74.0836}}
	svc, sender := locationService(repo, geo)
	sent, err := svc.SendCode(context.Background(), "ip", independentRequest(t))
	if err != nil {
		t.Fatal(err)
	}
	if sent.Point == nil || *sent.Point != geo.point {
		t.Fatalf("el envío devuelve el punto resuelto: %+v", sent.Point)
	}
	if len(geo.calls) != 1 || geo.calls[0] != "Calle 10 # 5-20, Bogotá" {
		t.Fatalf("se geocodifica una vez con la dirección normalizada: %q", geo.calls)
	}
	if len(sender.sent) != 1 {
		t.Fatalf("el código se envía tras ubicar la dirección: %+v", sender.sent)
	}
}

func TestRegister_IndependentWithThePointDoesNotGeocodeAgain(t *testing.T) {
	repo := &fakeRepo{accountType: "independiente", outcome: signup.OutcomeCreated}
	geo := &fakeGeocoder{point: signup.Point{Latitude: 9, Longitude: 9}}
	svc, _ := locationService(repo, geo)
	req := independentRequest(t)
	req.Latitude, req.Longitude = floatPtr(4.6532), floatPtr(-74.0836)
	req.OffersHomeService = true
	if err := svc.Register(context.Background(), "ip", req); err != nil {
		t.Fatal(err)
	}
	if len(geo.calls) != 0 {
		t.Fatalf("con el punto en la solicitud no se consulta el mapa: %q", geo.calls)
	}
	loc := repo.got[0].Location
	if loc == nil || !loc.HasPlace || !loc.OffersHomeService || loc.Address == nil || *loc.Address != "Calle 10 # 5-20, Bogotá" ||
		loc.Point == nil || loc.Point.Latitude != 4.6532 || loc.Point.Longitude != -74.0836 {
		t.Fatalf("ubicación enviada a la base = %+v", loc)
	}
}

func TestRegister_IndependentWithoutThePointGeocodesHere(t *testing.T) {
	repo := &fakeRepo{accountType: "independiente", outcome: signup.OutcomeCreated}
	geo := &fakeGeocoder{point: signup.Point{Latitude: 6.2, Longitude: -75.5}}
	svc, _ := locationService(repo, geo)
	if err := svc.Register(context.Background(), "ip", independentRequest(t)); err != nil {
		t.Fatal(err)
	}
	if len(geo.calls) != 1 || repo.got[0].Location.Point == nil || repo.got[0].Location.Point.Latitude != 6.2 {
		t.Fatalf("sin punto se ubica en el registro: calls=%q loc=%+v", geo.calls, repo.got[0].Location)
	}
}

func TestIndependent_NoPlaceKeepsNoAddressNorPointButKeepsHomeService(t *testing.T) {
	repo := &fakeRepo{accountType: "independiente", outcome: signup.OutcomeCreated}
	geo := &fakeGeocoder{}
	svc, _ := locationService(repo, geo)
	req := goodRequest(t)
	req.HasPhysicalLocation = boolPtr(false)
	// Un formulario que conserva lo escrito antes de elegir «No» no debe guardarlo ni consultarlo.
	req.Address, req.Latitude, req.Longitude = "Calle vieja 1", floatPtr(1), floatPtr(2)
	req.OffersHomeService = true
	sent, err := svc.SendCode(context.Background(), "ip", req)
	if err != nil || sent.Point != nil {
		t.Fatalf("sin lugar no hay punto: %+v %v", sent, err)
	}
	if err := svc.Register(context.Background(), "ip", req); err != nil {
		t.Fatal(err)
	}
	loc := repo.got[0].Location
	if loc == nil || loc.HasPlace || loc.Address != nil || loc.Point != nil || !loc.OffersHomeService {
		t.Fatalf("con No: sin dirección ni punto, con domicilio = %+v", loc)
	}
	if len(geo.calls) != 0 {
		t.Fatalf("con No no se geocodifica: %q", geo.calls)
	}
}

func TestIndependent_LocationValidation(t *testing.T) {
	long := strings.Repeat("a", signup.MaxAddressLength+1)
	cases := []struct {
		name string
		edit func(*signup.Request)
	}{
		{"sin respuesta sobre el lugar", func(r *signup.Request) { r.HasPhysicalLocation = nil }},
		{"con lugar y sin dirección", func(r *signup.Request) { r.Address = "   " }},
		{"dirección de más de 200", func(r *signup.Request) { r.Address = long }},
		{"latitud sin longitud", func(r *signup.Request) { r.Latitude = floatPtr(4.6) }},
		{"latitud fuera de rango", func(r *signup.Request) { r.Latitude, r.Longitude = floatPtr(91), floatPtr(0) }},
		{"longitud fuera de rango", func(r *signup.Request) { r.Latitude, r.Longitude = floatPtr(0), floatPtr(181) }},
	}
	for _, c := range cases {
		repo := &fakeRepo{accountType: "independiente"}
		svc, sender := locationService(repo, &fakeGeocoder{})
		req := independentRequest(t)
		c.edit(&req)
		_, err := svc.SendCode(context.Background(), "ip", req)
		assertKind(t, err, apperr.KindValidation)
		if len(sender.sent) != 0 || len(repo.requested) != 0 {
			t.Fatalf("%s: un error de ubicación no envía ni gasta el código", c.name)
		}
	}
}

func TestSendCode_UnresolvableAddressFailsBeforeSpendingTheCode(t *testing.T) {
	for _, tc := range []struct {
		name    string
		geoErr  error
		message string
		geo     bool
	}{
		{"no se ubica", signup.ErrAddressUnresolvable, "no pudimos ubicar esa dirección", true},
		{"geocodificador caído", signup.ErrGeocoderUnavailable, "inténtalo de nuevo", true},
		{"sin geocodificador", nil, "inténtalo de nuevo", false},
	} {
		repo := &fakeRepo{accountType: "independiente"}
		var geo signup.Geocoder
		if tc.geo {
			geo = &fakeGeocoder{err: tc.geoErr}
		}
		svc, sender := locationService(repo, geo)
		_, err := svc.SendCode(context.Background(), "ip", independentRequest(t))
		assertKind(t, err, apperr.KindValidation)
		if !strings.Contains(err.Error(), tc.message) {
			t.Fatalf("%s: mensaje = %v", tc.name, err)
		}
		if len(sender.sent) != 0 || len(repo.requested) != 0 {
			t.Fatalf("%s: no se envía ni se registra el código", tc.name)
		}
	}
	// Un fallo inesperado del geocodificador es interno y no se filtra.
	svc, _ := locationService(&fakeRepo{accountType: "independiente"}, &fakeGeocoder{err: errors.New("boom")})
	_, err := svc.SendCode(context.Background(), "ip", independentRequest(t))
	assertKind(t, err, apperr.KindInternal)
}

func TestCompany_RejectsAnyLocationField(t *testing.T) {
	for name, edit := range map[string]func(*signup.Request){
		"respuesta": func(r *signup.Request) { r.HasPhysicalLocation = boolPtr(false) },
		"dirección": func(r *signup.Request) { r.Address = "Calle 1" },
		"punto":     func(r *signup.Request) { r.Latitude, r.Longitude = floatPtr(1), floatPtr(2) },
		"domicilio": func(r *signup.Request) { r.OffersHomeService = true },
	} {
		repo := &fakeRepo{accountType: "empresa"}
		geo := &fakeGeocoder{}
		svc, sender := locationService(repo, geo)
		req := goodRequest(t)
		edit(&req)
		_, err := svc.SendCode(context.Background(), "ip", req)
		assertKind(t, err, apperr.KindValidation)
		if len(sender.sent) != 0 || len(geo.calls) != 0 {
			t.Fatalf("%s: la empresa no pregunta por el lugar", name)
		}
	}
	// Sin campos de ubicación la empresa sigue igual y no lleva Location.
	repo := &fakeRepo{accountType: "empresa", outcome: signup.OutcomeCreated}
	svc, _ := locationService(repo, &fakeGeocoder{})
	if err := svc.Register(context.Background(), "ip", goodRequest(t)); err != nil {
		t.Fatal(err)
	}
	if repo.got[0].Location != nil {
		t.Fatalf("la empresa no lleva ubicación: %+v", repo.got[0].Location)
	}
}
