package httpapi_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"nava-agenda/internal/modules/nexosaccess"
	"nava-agenda/internal/modules/nexosaccess/httpapi"
)

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

const (
	testSecret = "nexos-secret-de-prueba-0123456789abcdef"
	testPath   = "/api/v1/integrations/nexos/businesses/barberia-demo/appointments"
)

var testNow = time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)

func signedRequest(body string, mutate func(*http.Request)) *http.Request {
	ts := strconv.FormatInt(testNow.Unix(), 10)
	req := httptest.NewRequest(http.MethodPost, testPath, strings.NewReader(body))
	req.Header.Set("Idempotency-Key", "k-1")
	req.Header.Set(httpapi.TimestampHeader, ts)
	req.Header.Set(httpapi.SignatureHeader, nexosaccess.Sign([]byte(testSecret), ts, http.MethodPost, testPath, "k-1", []byte(body)))
	if mutate != nil {
		mutate(req)
	}
	return req
}

func serve(req *http.Request) (*httptest.ResponseRecorder, string, bool) {
	var seen string
	var called bool
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		b, _ := io.ReadAll(r.Body)
		seen = string(b)
		w.WriteHeader(http.StatusNoContent)
	})
	rec := httptest.NewRecorder()
	httpapi.RequireSignature(testSecret, fixedClock{testNow})(next).ServeHTTP(rec, req)
	return rec, seen, called
}

func TestRequireSignature_PassesAValidCallAndLeavesTheBodyIntact(t *testing.T) {
	rec, seen, called := serve(signedRequest(`{"a":1}`, nil))
	if rec.Code != http.StatusNoContent || !called {
		t.Fatalf("una llamada firmada debe pasar (code %d)", rec.Code)
	}
	if seen != `{"a":1}` {
		t.Fatalf("el handler debe poder leer el cuerpo completo (leyó %q)", seen)
	}
}

func TestRequireSignature_AnyFailureIsTheSameUniform401(t *testing.T) {
	cases := map[string]func(*http.Request){
		"sin firma":      func(r *http.Request) { r.Header.Del(httpapi.SignatureHeader) },
		"sin marca":      func(r *http.Request) { r.Header.Del(httpapi.TimestampHeader) },
		"sin clave":      func(r *http.Request) { r.Header.Del("Idempotency-Key") },
		"firma alterada": func(r *http.Request) { r.Header.Set(httpapi.SignatureHeader, "sha256=00") },
		"marca vencida": func(r *http.Request) {
			r.Header.Set(httpapi.TimestampHeader, strconv.FormatInt(testNow.Add(-time.Hour).Unix(), 10))
		},
	}
	var reference string
	for name, mutate := range cases {
		rec, _, called := serve(signedRequest(`{"a":1}`, mutate))
		if rec.Code != http.StatusUnauthorized || called {
			t.Fatalf("%s: esperaba 401 sin llegar al handler (code %d, called %v)", name, rec.Code, called)
		}
		var body struct{ Detail string }
		_ = strings.NewReader(rec.Body.String())
		detail := rec.Body.String()
		if i := strings.Index(detail, `"detail":"`); i >= 0 {
			body.Detail = detail[i : i+40]
		}
		if reference == "" {
			reference = body.Detail
		} else if body.Detail != reference {
			t.Fatalf("%s: el 401 debe ser idéntico sea cual sea el motivo", name)
		}
	}
}

func TestRequireSignature_EmptySecretRejectsEverything(t *testing.T) {
	rec := httptest.NewRecorder()
	called := false
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })
	httpapi.RequireSignature("", fixedClock{testNow})(next).ServeHTTP(rec, signedRequest(`{}`, nil))
	if rec.Code != http.StatusUnauthorized || called {
		t.Fatalf("sin secreto debe rechazar todo (code %d, called %v)", rec.Code, called)
	}
}
