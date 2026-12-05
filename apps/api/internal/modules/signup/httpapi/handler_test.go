package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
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
	valid   bool
	outcome signup.Outcome
	got     []signup.RedeemInput
}

func (r *repo) IsValid(context.Context, string) (bool, error) { return r.valid, nil }
func (r *repo) Redeem(_ context.Context, in signup.RedeemInput) (signup.Outcome, error) {
	r.got = append(r.got, in)
	return r.outcome, nil
}

type hasher struct{}

func (hasher) Hash(p string) (string, error) { return "h:" + p, nil }

type limiter struct{ err error }

func (l limiter) Check(context.Context, string) error { return l.err }

func newRouter(r *repo, lim limiter) http.Handler {
	svc := signup.NewService(signup.Deps{
		Repo: r, Hasher: hasher{}, Limiter: lim,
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
	mux.Post("/api/v1/public/signup/{token}", h.Register)
	return mux
}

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
		"password": "una-clave-larga", "businessName": "Vibras", "brandAccent": "emerald",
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
	r := &repo{outcome: signup.OutcomeCreated}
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
		{"contraseña corta", signup.OutcomeCreated, func(f map[string]string) { f["password"] = "corta" }, limiter{}, http.StatusUnprocessableEntity, "validation-error"},
		{"límite por IP", signup.OutcomeCreated, nil, limiter{err: apperr.RateLimited("espera", 42)}, http.StatusTooManyRequests, "rate-limited"},
	}
	for _, c := range cases {
		fields := goodFields()
		if c.mutate != nil {
			c.mutate(fields)
		}
		rec := post(newRouter(&repo{outcome: c.outcome}, c.lim), token(t), fields, nil, t)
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

func TestStatus_204WhenValidAnd410WhenNot(t *testing.T) {
	get := func(r *repo, tk string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		newRouter(r, limiter{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/public/signup/"+tk, nil))
		return rec
	}
	if rec := get(&repo{valid: true}, token(t)); rec.Code != http.StatusNoContent {
		t.Fatalf("vigente = %d", rec.Code)
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"usado o vencido": get(&repo{valid: false}, token(t)),
		"mal formado":     get(&repo{valid: true}, "corto"),
	} {
		if rec.Code != http.StatusGone || code(t, rec) != "link-gone" {
			t.Errorf("%s = %d %s", name, rec.Code, rec.Body.String())
		}
	}
}
