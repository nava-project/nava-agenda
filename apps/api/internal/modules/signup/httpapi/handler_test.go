package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"nava-agenda/internal/modules/signup"
	signuphttpapi "nava-agenda/internal/modules/signup/httpapi"
	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/clientip"
	"nava-agenda/internal/platform/httpserver"
)

type repo struct {
	accountType string
	outcome     signup.Outcome
	code        signup.CodeOutcome
	taken       bool
	got         []signup.RedeemInput
	requested   []signup.CodeRequestInput
}

func (r *repo) AccountType(context.Context, string) (string, bool, error) {
	return r.accountType, r.accountType != "", nil
}
func (r *repo) EmailTaken(context.Context, string) (bool, error) { return r.taken, nil }
func (r *repo) RequestCode(_ context.Context, in signup.CodeRequestInput) (signup.CodeOutcome, error) {
	r.requested = append(r.requested, in)
	if r.code.Result == "" {
		return signup.CodeOutcome{Result: "created"}, nil
	}
	return r.code, nil
}
func (r *repo) Redeem(_ context.Context, in signup.RedeemInput) (signup.Outcome, error) {
	r.got = append(r.got, in)
	return r.outcome, nil
}

type hasher struct{}

func (hasher) Hash(p string) (string, error) { return "h:" + p, nil }

type limiter struct{ err error }

func (l limiter) Check(context.Context, string) error { return l.err }

type sender struct {
	channels []string
	err      error
}

func (s *sender) SendCode(_ context.Context, channel, _, _ string) error {
	if s.err != nil {
		return s.err
	}
	s.channels = append(s.channels, channel)
	return nil
}

func newRouterWith(r *repo, lim limiter, snd *sender, whatsapp bool) http.Handler {
	svc := signup.NewService(signup.Deps{
		Repo: r, Hasher: hasher{}, Limiter: lim, CodeLimiter: lim, Sender: snd, Secret: []byte("s"), WhatsAppAvailable: whatsapp,
		ValidatePassword: func(p, _ string) error {
			if len(p) < 10 {
				return apperr.Validation("la contraseña debe tener al menos 10 caracteres")
			}
			return nil
		},
		ValidateLogo: func(declared string, _ []byte) (string, error) { return declared, nil },
	})
	trusted, _ := clientip.ParseTrustedProxies(nil)
	h := signuphttpapi.NewHandler(svc, trusted)
	mux, _ := httpserver.NewRouter(slog.New(slog.DiscardHandler))
	mux.Get("/api/v1/public/signup/{token}", h.Status)
	mux.Post("/api/v1/public/signup/{token}/code", h.SendCode)
	mux.Post("/api/v1/public/signup/{token}", h.Register)
	return mux
}

func newRouter(r *repo, lim limiter) http.Handler { return newRouterWith(r, lim, &sender{}, true) }

func form(t *testing.T, fields map[string]string, logo []byte) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for k, v := range fields {
		_ = w.WriteField(k, v)
	}
	if logo != nil {
		hdr := textproto.MIMEHeader{}
		hdr.Set("Content-Disposition", `form-data; name="logo"; filename="logo.png"`)
		hdr.Set("Content-Type", "image/png")
		part, _ := w.CreatePart(hdr)
		_, _ = part.Write(logo)
	}
	_ = w.Close()
	return &body, w.FormDataContentType()
}

func goodFields() map[string]string {
	return map[string]string{
		"email": "dueno@ejemplo.test", "phone": "+573001112233", "fullName": "Ana Pérez",
		"password": "una-clave-larga", "passwordConfirmation": "una-clave-larga", "businessName": "Vibras",
		"brandAccent": "emerald", "channel": "email", "code": "482913",
	}
}

func post(h http.Handler, token string, fields map[string]string, logo []byte, t *testing.T) *httptest.ResponseRecorder {
	body, ct := form(t, fields, logo)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/public/signup/"+token, body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func token(t *testing.T) string {
	t.Helper()
	tk, err := signup.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func code(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var p struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	return p.Code
}

func TestRegister_CreatedWithLogoReturns201(t *testing.T) {
	r := &repo{accountType: "empresa", outcome: signup.OutcomeCreated}
	rec := post(newRouter(r, limiter{}), token(t), goodFields(), []byte("png-bytes"), t)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), "created") {
		t.Fatalf("respuesta = %d %s", rec.Code, rec.Body.String())
	}
	if len(r.got) != 1 || r.got[0].LogoType != "image/png" || string(r.got[0].Logo) != "png-bytes" || r.got[0].BusinessName != "Vibras" {
		t.Fatalf("datos = %+v", r.got)
	}
	if strings.Contains(rec.Body.String(), "una-clave-larga") {
		t.Fatal("la respuesta nunca devuelve la contraseña")
	}
}

func TestRegister_ProblemCodes(t *testing.T) {
	cases := []struct {
		name    string
		outcome signup.Outcome
		mutate  func(map[string]string)
		lim     limiter
		status  int
		code    string
	}{
		{"enlace usado, vencido o inexistente", signup.OutcomeInvalidLink, nil, limiter{}, http.StatusGone, "link-gone"},
		{"correo ya registrado", signup.OutcomeEmailTaken, nil, limiter{}, http.StatusConflict, "conflict"},
		{"código erróneo", signup.OutcomeCodeWrong, nil, limiter{}, http.StatusUnprocessableEntity, "code-wrong"},
		{"código vencido", signup.OutcomeCodeExpired, nil, limiter{}, http.StatusUnprocessableEntity, "code-expired"},
		{"intentos agotados", signup.OutcomeCodeLocked, nil, limiter{}, http.StatusUnprocessableEntity, "code-locked"},
		{"contraseña corta", signup.OutcomeCreated, func(f map[string]string) { f["password"], f["passwordConfirmation"] = "corta", "corta" }, limiter{}, http.StatusUnprocessableEntity, "validation-error"},
		{"contraseñas distintas", signup.OutcomeCreated, func(f map[string]string) { f["passwordConfirmation"] = "otra-clave-larga" }, limiter{}, http.StatusUnprocessableEntity, "validation-error"},
		{"sin código", signup.OutcomeCreated, func(f map[string]string) { delete(f, "code") }, limiter{}, http.StatusUnprocessableEntity, "validation-error"},
		{"límite por IP", signup.OutcomeCreated, nil, limiter{err: apperr.RateLimited("espera", 42)}, http.StatusTooManyRequests, "rate-limited"},
	}
	for _, c := range cases {
		fields := goodFields()
		if c.mutate != nil {
			c.mutate(fields)
		}
		rec := post(newRouter(&repo{accountType: "empresa", outcome: c.outcome}, c.lim), token(t), fields, nil, t)
		if rec.Code != c.status || code(t, rec) != c.code {
			t.Errorf("%s: %d %q (esperado %d %q) %s", c.name, rec.Code, code(t, rec), c.status, c.code, rec.Body.String())
		}
		if c.status == http.StatusTooManyRequests && rec.Header().Get("Retry-After") != "42" {
			t.Errorf("%s: falta Retry-After", c.name)
		}
	}
}

func TestRegister_NotMultipartIsInvalid(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/public/signup/"+token(t), strings.NewReader(`{"email":"a@b.co"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	newRouter(&repo{}, limiter{}).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("un cuerpo que no es multipart es un 400, dio %d", rec.Code)
	}
}

func TestRegister_CompanyNameIsNoLongerAField(t *testing.T) {
	r := &repo{accountType: "empresa", outcome: signup.OutcomeCreated}
	fields := goodFields()
	fields["companyName"] = "Vibras S.A.S."
	if rec := post(newRouter(r, limiter{}), token(t), fields, nil, t); rec.Code != http.StatusCreated {
		t.Fatalf("un campo desconocido en el multipart se ignora: %d", rec.Code)
	}
	if r.got[0].BusinessName != "Vibras" {
		t.Fatalf("«Empresa» ya no influye en el negocio: %+v", r.got[0])
	}
}

func sendCode(h http.Handler, tk string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/public/signup/"+tk+"/code", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

const goodCodeBody = `{"email":"dueno@ejemplo.test","phone":"+573001112233","fullName":"Ana Pérez","password":"una-clave-larga",` +
	`"passwordConfirmation":"una-clave-larga","businessName":"Vibras","brandAccent":"emerald","channel":"email"}`

func TestSendCode_Returns200WithLifetimeAndResendWait(t *testing.T) {
	snd := &sender{}
	r := &repo{accountType: "empresa"}
	rec := sendCode(newRouterWith(r, limiter{}, snd, true), token(t), goodCodeBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("respuesta = %d %s", rec.Code, rec.Body.String())
	}
	var body signuphttpapi.SendCodeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.ExpiresInSeconds != 600 || body.ResendInSeconds != 60 {
		t.Fatalf("cuerpo = %s %v", rec.Body.String(), err)
	}
	if len(snd.channels) != 1 || snd.channels[0] != "email" || len(r.got) != 0 {
		t.Fatalf("se envía el código y NO se crea nada: %v %v", snd.channels, r.got)
	}
	for _, secret := range []string{"una-clave-larga", "dueno@ejemplo.test"} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Fatalf("la respuesta no devuelve %q", secret)
		}
	}
}

func TestSendCode_ProblemCodes(t *testing.T) {
	cases := []struct {
		name   string
		repo   *repo
		lim    limiter
		snd    *sender
		wa     bool
		body   string
		status int
		code   string
	}{
		{"enlace no vigente", &repo{}, limiter{}, &sender{}, true, goodCodeBody, http.StatusGone, "link-gone"},
		{"correo ya registrado", &repo{accountType: "empresa", taken: true}, limiter{}, &sender{}, true, goodCodeBody, http.StatusConflict, "conflict"},
		{"reenvío demasiado pronto", &repo{accountType: "empresa", code: signup.CodeOutcome{Result: "cooldown", RetryAfterSeconds: 42}}, limiter{}, &sender{}, true, goodCodeBody, http.StatusTooManyRequests, "rate-limited"},
		{"límite por IP", &repo{accountType: "empresa"}, limiter{err: apperr.RateLimited("espera", 42)}, &sender{}, true, goodCodeBody, http.StatusTooManyRequests, "rate-limited"},
		{"WhatsApp sin configurar", &repo{accountType: "empresa"}, limiter{}, &sender{}, false, strings.Replace(goodCodeBody, `"email"}`, `"whatsapp"}`, 1), http.StatusUnprocessableEntity, "validation-error"},
		{"el proveedor falla", &repo{accountType: "empresa"}, limiter{}, &sender{err: errors.New("caído")}, true, goodCodeBody, http.StatusServiceUnavailable, "service-unavailable"},
		{"contraseñas distintas", &repo{accountType: "empresa"}, limiter{}, &sender{}, true, strings.Replace(goodCodeBody, `"passwordConfirmation":"una-clave-larga"`, `"passwordConfirmation":"otra"`, 1), http.StatusUnprocessableEntity, "validation-error"},
		{"campo desconocido", &repo{accountType: "empresa"}, limiter{}, &sender{}, true, strings.Replace(goodCodeBody, `"channel"`, `"companyName":"x","channel"`, 1), http.StatusBadRequest, "invalid-request"},
		{"no es JSON", &repo{accountType: "empresa"}, limiter{}, &sender{}, true, "no-json", http.StatusBadRequest, "invalid-request"},
	}
	for _, c := range cases {
		rec := sendCode(newRouterWith(c.repo, c.lim, c.snd, c.wa), token(t), c.body)
		if rec.Code != c.status || code(t, rec) != c.code {
			t.Errorf("%s: %d %q (esperado %d %q) %s", c.name, rec.Code, code(t, rec), c.status, c.code, rec.Body.String())
		}
		if c.status == http.StatusTooManyRequests && rec.Header().Get("Retry-After") != "42" {
			t.Errorf("%s: falta Retry-After", c.name)
		}
		if len(c.snd.channels) != 0 {
			t.Errorf("%s: no debía enviar", c.name)
		}
	}
}

func TestStatus_ReportsTypeAndChannelsWhenValidAnd410WhenNot(t *testing.T) {
	get := func(r *repo, tk string, wa bool) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		newRouterWith(r, limiter{}, &sender{}, wa).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/public/signup/"+tk, nil))
		return rec
	}
	rec := get(&repo{accountType: "independiente"}, token(t), true)
	var body signuphttpapi.StatusResponse
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil ||
		body.AccountType != "independiente" || len(body.Channels) != 2 {
		t.Fatalf("vigente con WhatsApp = %d %s", rec.Code, rec.Body.String())
	}
	rec = get(&repo{accountType: "empresa"}, token(t), false)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || len(body.Channels) != 1 || body.Channels[0] != "email" {
		t.Fatalf("sin WhatsApp solo correo = %d %s", rec.Code, rec.Body.String())
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"usado o vencido": get(&repo{}, token(t), true),
		"mal formado":     get(&repo{accountType: "empresa"}, "corto", true),
	} {
		if rec.Code != http.StatusGone || code(t, rec) != "link-gone" {
			t.Errorf("%s = %d %s", name, rec.Code, rec.Body.String())
		}
	}
}
