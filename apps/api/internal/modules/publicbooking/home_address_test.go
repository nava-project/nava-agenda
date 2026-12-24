package publicbooking_test

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"nava-agenda/internal/modules/publicbooking"
	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/idempotency"
)

const testHomeAddress = "Calle 10 # 5-20, apto 301"

type movingClock struct{ now time.Time }

func (c *movingClock) Now() time.Time { return c.now }

type fakeAddressFinder struct {
	found publicbooking.FoundAddress
	err   error
	calls int
	near  *publicbooking.AddressPoint
}

func (f *fakeAddressFinder) FindHomeAddress(_ context.Context, _ string, near *publicbooking.AddressPoint) (publicbooking.FoundAddress, error) {
	f.calls++
	f.near = near
	return f.found, f.err
}

func testTokens(t *testing.T, clk *movingClock) *publicbooking.AddressTokens {
	t.Helper()
	tokens, err := publicbooking.NewAddressTokens([]byte("secreto-de-prueba-0123456789abcdef"), clk)
	if err != nil {
		t.Fatalf("NewAddressTokens: %v", err)
	}
	return tokens
}

func codeOf(err error) string {
	var coded *publicbooking.CodedError
	if errors.As(err, &coded) {
		return coded.Code
	}
	return ""
}

func kindOf(err error) apperr.Kind {
	appErr, ok := apperr.As(err)
	if !ok {
		return ""
	}
	return appErr.Kind
}

// El token solo abre para el mismo negocio y el mismo texto, mientras esté vigente, y
// no deja leer la dirección ni el punto.
func TestAddressTokens_BindBusinessAndAddressAndExpire(t *testing.T) {
	clk := &movingClock{now: time.Date(2026, 9, 14, 8, 0, 0, 0, time.UTC)}
	tokens := testTokens(t, clk)
	point := publicbooking.AddressPoint{Latitude: 4.6486, Longitude: -74.0628}

	token, expires, err := tokens.Seal("negocio-1", testHomeAddress, point)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if !expires.Equal(clk.now.Add(24 * time.Hour)) {
		t.Fatalf("vence %v", expires)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(token)
	if strings.Contains(string(raw), "Calle") || strings.Contains(token, "Calle") {
		t.Fatal("el token no puede llevar la dirección legible")
	}

	// Los espacios repetidos no cambian el texto buscado.
	got, err := tokens.Open("negocio-1", "  Calle 10 #  5-20, apto 301 ", token)
	if err != nil || got != point {
		t.Fatalf("Open = %+v, %v", got, err)
	}

	for name, open := range map[string]func() error{
		"otro negocio":   func() error { _, e := tokens.Open("negocio-2", testHomeAddress, token); return e },
		"otra dirección": func() error { _, e := tokens.Open("negocio-1", "Calle 11 # 5-20", token); return e },
		"alterado":       func() error { _, e := tokens.Open("negocio-1", testHomeAddress, "A"+token[1:]+"A"); return e },
		"basura":         func() error { _, e := tokens.Open("negocio-1", testHomeAddress, "¿?"); return e },
		"vacío corto":    func() error { _, e := tokens.Open("negocio-1", testHomeAddress, "AAAA"); return e },
	} {
		if code := codeOf(open()); code != publicbooking.CodeAddressTokenInvalid {
			t.Errorf("%s: código %q", name, code)
		}
	}

	clk.now = expires
	if _, err := tokens.Open("negocio-1", testHomeAddress, token); codeOf(err) != publicbooking.CodeAddressTokenExpired {
		t.Fatalf("vencido: %v", err)
	}
}

func newLookupFixture(t *testing.T, clk *movingClock, finder publicbooking.HomeAddressFinder) (*publicbooking.HomeAddressService, *fakeRepository) {
	t.Helper()
	profiles := &fakeRepository{found: true, profile: publicbooking.BusinessProfile{Name: "Barbería", Timezone: "America/Bogota", OffersHomeService: true}}
	companies, _, _, _, _, _ := newAvailabilityFixture(clk.now)
	return publicbooking.NewHomeAddressService(profiles, companies, finder, testTokens(t, clk), clk), profiles
}

func TestHomeAddressLookup_ReturnsTheFoundPlaceAndATokenBiasedToTheShop(t *testing.T) {
	clk := &movingClock{now: time.Date(2026, 9, 14, 8, 0, 0, 0, time.UTC)}
	finder := &fakeAddressFinder{found: publicbooking.FoundAddress{Formatted: "Cl. 10 #5-20, Medellín", City: "Medellín", Point: publicbooking.AddressPoint{Latitude: 6.2, Longitude: -75.5}}}
	svc, profiles := newLookupFixture(t, clk, finder)
	profiles.profile.Location = &publicbooking.Location{Address: "Local", Latitude: 4.6, Longitude: -74.08}

	got, err := svc.Lookup(context.Background(), confirmSlug, testHomeAddress)
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	// Aunque quede en otra ciudad se devuelve con su ciudad: decide el cliente.
	if got.City != "Medellín" || got.Token == "" || got.Formatted == "" || got.PlateDiffers {
		t.Fatalf("resultado: %+v", got)
	}
	finder.found.Formatted = "Cl. 10 #5-2, Medellín"
	if other, err := svc.Lookup(context.Background(), confirmSlug, testHomeAddress); err != nil || !other.PlateDiffers || other.Token == "" {
		t.Fatalf("placa distinta: se avisa, no se rechaza: %+v %v", other, err)
	}
	if finder.near == nil || finder.near.Latitude != 4.6 {
		t.Fatalf("debe inclinar la búsqueda hacia el local: %+v", finder.near)
	}
}

func TestHomeAddressLookup_Rejections(t *testing.T) {
	clk := &movingClock{now: time.Date(2026, 9, 14, 8, 0, 0, 0, time.UTC)}
	ctx := context.Background()

	for name, tc := range map[string]struct {
		finder publicbooking.HomeAddressFinder
		offers bool
		text   string
		code   string
		kind   apperr.Kind
	}{
		"sin domicilio":    {&fakeAddressFinder{}, false, testHomeAddress, publicbooking.CodeHomeServiceNotOffered, apperr.KindValidation},
		"no encontrada":    {&fakeAddressFinder{err: publicbooking.ErrHomeAddressNotFound}, true, testHomeAddress, publicbooking.CodeAddressNotFound, apperr.KindValidation},
		"proveedor caído":  {&fakeAddressFinder{err: publicbooking.ErrHomeAddressLookupUnavailable}, true, testHomeAddress, publicbooking.CodeAddressLookupUnavailable, apperr.KindUnavailable},
		"sin proveedor":    {nil, true, testHomeAddress, publicbooking.CodeAddressLookupUnavailable, apperr.KindUnavailable},
		"vacía":            {&fakeAddressFinder{}, true, "   ", "", apperr.KindValidation},
		"demasiado larga":  {&fakeAddressFinder{}, true, strings.Repeat("a", 201), "", apperr.KindValidation},
		"error imprevisto": {&fakeAddressFinder{err: errors.New("otro")}, true, testHomeAddress, "", apperr.KindInternal},
	} {
		svc, profiles := newLookupFixture(t, clk, tc.finder)
		profiles.profile.OffersHomeService = tc.offers
		_, err := svc.Lookup(ctx, confirmSlug, tc.text)
		if codeOf(err) != tc.code || kindOf(err) != tc.kind {
			t.Errorf("%s: código %q clase %q (%v)", name, codeOf(err), kindOf(err), err)
		}
		if err != nil && strings.Contains(err.Error(), "Calle 10") {
			t.Errorf("%s: el error repite la dirección", name)
		}
	}

	svc, profiles := newLookupFixture(t, clk, &fakeAddressFinder{})
	profiles.found = false
	if _, err := svc.Lookup(ctx, confirmSlug, testHomeAddress); kindOf(err) != apperr.KindNotFound {
		t.Fatalf("negocio desconocido: %v", err)
	}
}

func TestHomeAddressLookup_RejectsAnIncompletePlate(t *testing.T) {
	clk := &movingClock{now: time.Date(2026, 9, 14, 8, 0, 0, 0, time.UTC)}
	finder := &fakeAddressFinder{}
	svc, _ := newLookupFixture(t, clk, finder)
	missingOf := func(err error) []string {
		var coded *publicbooking.CodedError
		if !errors.As(err, &coded) {
			return nil
		}
		return coded.Missing
	}

	// Lo escrito no trae el número de la casa: ni se consulta al proveedor.
	_, err := svc.Lookup(context.Background(), confirmSlug, "Carrera 7, Bogotá")
	if codeOf(err) != publicbooking.CodeAddressIncomplete || !slices.Equal(missingOf(err), []string{"cross", "house"}) || finder.calls != 0 {
		t.Fatalf("texto incompleto: %v %v (llamadas %d)", err, missingOf(err), finder.calls)
	}

	// Lo escrito está completo, pero lo encontrado no llega a la casa.
	for _, found := range []string{"Cra. 7, Bogotá, Colombia", "Cl. 10 #5, Bogotá, Colombia", "Cl. 10 & Cra. 5, Bogotá, Colombia"} {
		finder.found = publicbooking.FoundAddress{Formatted: found}
		got, err := svc.Lookup(context.Background(), confirmSlug, testHomeAddress)
		if codeOf(err) != publicbooking.CodeAddressIncomplete || missingOf(err) != nil || got.Token != "" {
			t.Fatalf("%q: %v %+v", found, err, got)
		}
	}
}

func TestHomeAddressLookup_IsRateLimitedPerBusiness(t *testing.T) {
	clk := &movingClock{now: time.Date(2026, 9, 14, 8, 0, 0, 0, time.UTC)}
	finder := &fakeAddressFinder{found: publicbooking.FoundAddress{Formatted: "Cl. 10 #5-20, Bogotá"}}
	svc, _ := newLookupFixture(t, clk, finder)
	ctx := context.Background()

	lookup := func() error { _, err := svc.Lookup(ctx, confirmSlug, testHomeAddress); return err }
	for i := range 10 {
		if err := lookup(); err != nil {
			t.Fatalf("búsqueda %d: %v", i, err)
		}
	}
	err := lookup()
	appErr, ok := apperr.As(err)
	if !ok || appErr.Kind != apperr.KindRateLimited || appErr.RetryAfterSeconds != 60 || finder.calls != 10 {
		t.Fatalf("undécima: %v (llamadas %d)", err, finder.calls)
	}

	// El tope diario: 200 en total aunque se respeten las del minuto.
	for finder.calls < 200 {
		clk.now = clk.now.Add(time.Minute)
		for range 10 {
			if finder.calls == 200 {
				break
			}
			if err := lookup(); err != nil {
				t.Fatalf("búsqueda %d: %v", finder.calls, err)
			}
		}
	}
	clk.now = clk.now.Add(time.Minute)
	if err := lookup(); kindOf(err) != apperr.KindRateLimited || finder.calls != 200 {
		t.Fatalf("tope diario: %v (llamadas %d)", err, finder.calls)
	}
	clk.now = clk.now.Add(24 * time.Hour)
	if err := lookup(); err != nil {
		t.Fatalf("al día siguiente: %v", err)
	}
}

func nexosHomeFixture(t *testing.T, offers bool) (*publicbooking.ConfirmationService, *fakeNexosPort, *publicbooking.AddressTokens, *movingClock, publicbooking.ConfirmPublicAppointmentInput) {
	t.Helper()
	now, startsAt := nexosTimes()
	svc, profiles, _, port, _ := nexosConfirmFixture(now)
	profiles.profile.OffersHomeService = offers
	clk := &movingClock{now: now}
	tokens := testTokens(t, clk)
	svc.WithAddressTokens(tokens)
	return svc, port, tokens, clk, nexosInput(startsAt, "+573001234567", "", false)
}

func confirmHome(svc *publicbooking.ConfirmationService, in publicbooking.ConfirmPublicAppointmentInput) error {
	_, _, err := svc.ConfirmAppointment(context.Background(), in, idempotency.Key("k"), idempotency.Fingerprint("f"))
	return err
}

// La cita guarda el texto del cliente y el punto que salió de la búsqueda.
func TestNexosConfirm_HomeAddressComesFromTheLookupToken(t *testing.T) {
	svc, port, tokens, _, in := nexosHomeFixture(t, true)
	// El negocio de la prueba es el que resuelve el fixture de disponibilidad.
	companies, _, _, _, _, _ := newAvailabilityFixture(time.Now())
	token, _, err := tokens.Seal(companies.businessID, testHomeAddress, publicbooking.AddressPoint{Latitude: 4.65, Longitude: -74.06})
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	in.Nexos.Home = &publicbooking.NexosHomeRequest{Address: testHomeAddress, Token: token}

	if err := confirmHome(svc, in); err != nil {
		t.Fatalf("ConfirmAppointment: %v", err)
	}
	if port.homeAddress == nil || *port.homeAddress != testHomeAddress || *port.homeLatitude != 4.65 || *port.homeLongitude != -74.06 {
		t.Fatalf("domicilio guardado: %v", port.homeAddress)
	}
}

func TestNexosConfirm_WithoutHomeServiceStoresNoAddress(t *testing.T) {
	svc, port, _, _, in := nexosHomeFixture(t, true)
	if err := confirmHome(svc, in); err != nil {
		t.Fatalf("ConfirmAppointment: %v", err)
	}
	if port.created != 1 || port.homeAddress != nil || port.homeLatitude != nil {
		t.Fatalf("no debe guardar domicilio: %v", port.homeAddress)
	}
}

func TestNexosConfirm_SharedLocationNeedsAVerifiedPhoneInsideColombia(t *testing.T) {
	inside := publicbooking.AddressPoint{Latitude: 6.2, Longitude: -75.5}
	for name, tc := range map[string]struct {
		verified bool
		shared   *publicbooking.AddressPoint
		token    string
		ok       bool
	}{
		"verificado":             {true, &inside, "", true},
		"sin verificar":          {false, &inside, "", false},
		"fuera de Colombia":      {true, &publicbooking.AddressPoint{Latitude: 0, Longitude: 0}, "", false},
		"token y ubicación":      {true, &inside, "AAAA", false},
		"ni token ni ubicación":  {true, nil, "", false},
		"coordenadas inventadas": {false, nil, "4.6,-74.0", false},
	} {
		svc, port, _, _, in := nexosHomeFixture(t, true)
		in.Nexos.PhoneVerified = tc.verified
		in.Nexos.Home = &publicbooking.NexosHomeRequest{Address: testHomeAddress, Shared: tc.shared, Token: tc.token}
		err := confirmHome(svc, in)
		if tc.ok != (err == nil) || tc.ok != (port.created == 1) {
			t.Errorf("%s: err=%v creadas=%d", name, err, port.created)
		}
	}
}

// Quien solo comparte la ubicación no tiene que escribir nada.
func TestNexosConfirm_SharedLocationWithoutTextStoresAFixedOne(t *testing.T) {
	svc, port, _, _, in := nexosHomeFixture(t, true)
	in.Nexos.PhoneVerified = true
	in.Nexos.Home = &publicbooking.NexosHomeRequest{Shared: &publicbooking.AddressPoint{Latitude: 4.6, Longitude: -74}}
	if err := confirmHome(svc, in); err != nil {
		t.Fatalf("ConfirmAppointment: %v", err)
	}
	if port.homeAddress == nil || *port.homeAddress != "Ubicación compartida por WhatsApp" {
		t.Fatalf("dirección guardada: %v", port.homeAddress)
	}
}

func TestNexosConfirm_HomeServiceNotOfferedHasItsOwnCode(t *testing.T) {
	svc, port, _, _, in := nexosHomeFixture(t, false)
	in.Nexos.PhoneVerified = true
	in.Nexos.Home = &publicbooking.NexosHomeRequest{Address: testHomeAddress, Shared: &publicbooking.AddressPoint{Latitude: 4.6, Longitude: -74}}
	if err := confirmHome(svc, in); codeOf(err) != publicbooking.CodeHomeServiceNotOffered || port.created != 0 {
		t.Fatalf("err=%v creadas=%d", err, port.created)
	}
}

// Un token vencido no crea nada, pero el reintento de una cita ya creada responde con ella.
func TestNexosConfirm_ExpiredTokenRejectsButStillReplays(t *testing.T) {
	svc, port, tokens, clk, in := nexosHomeFixture(t, true)
	companies, _, _, _, _, _ := newAvailabilityFixture(time.Now())
	token, expires, _ := tokens.Seal(companies.businessID, testHomeAddress, publicbooking.AddressPoint{Latitude: 4.65, Longitude: -74.06})
	in.Nexos.Home = &publicbooking.NexosHomeRequest{Address: testHomeAddress, Token: token}
	clk.now = expires

	if err := confirmHome(svc, in); codeOf(err) != publicbooking.CodeAddressTokenExpired || port.created != 0 {
		t.Fatalf("err=%v creadas=%d", err, port.created)
	}

	port.replay = idempotency.Decision{Outcome: idempotency.OutcomeReplay}
	if err := confirmHome(svc, in); err != nil || port.created != 0 {
		t.Fatalf("replay: err=%v creadas=%d", err, port.created)
	}
}
