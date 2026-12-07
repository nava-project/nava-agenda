package nexosaccess_test

import (
	"strconv"
	"testing"
	"time"

	"nava-agenda/internal/modules/nexosaccess"
)

var (
	secret = []byte("nexos-secret-de-prueba-0123456789abcdef")
	now    = time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	path   = "/api/v1/integrations/nexos/businesses/barberia-demo/appointments"
	body   = []byte(`{"serviceId":"s"}`)
)

func ts(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }

func TestVerifyAcceptsAFreshSignature(t *testing.T) {
	stamp := ts(now)
	sig := nexosaccess.Sign(secret, stamp, "POST", path, "key-1", body)
	if err := nexosaccess.Verify(secret, now, stamp, sig, "POST", path, "key-1", body); err != nil {
		t.Fatalf("firma válida rechazada: %v", err)
	}
}

func TestVerifyRejectsAnyTamperedPart(t *testing.T) {
	stamp := ts(now)
	sig := nexosaccess.Sign(secret, stamp, "POST", path, "key-1", body)
	cases := map[string]func() error{
		"cuerpo distinto": func() error {
			return nexosaccess.Verify(secret, now, stamp, sig, "POST", path, "key-1", []byte(`{"serviceId":"x"}`))
		},
		"otra ruta (otro negocio)": func() error {
			return nexosaccess.Verify(secret, now, stamp, sig, "POST", path+"x", "key-1", body)
		},
		"otra clave de idempotencia": func() error {
			return nexosaccess.Verify(secret, now, stamp, sig, "POST", path, "key-2", body)
		},
		"otro método": func() error {
			return nexosaccess.Verify(secret, now, stamp, sig, "PUT", path, "key-1", body)
		},
		"otro secreto": func() error {
			return nexosaccess.Verify([]byte("otro-secreto-de-prueba-0123456789abcdef"), now, stamp, sig, "POST", path, "key-1", body)
		},
		"marca de tiempo cambiada": func() error {
			return nexosaccess.Verify(secret, now, ts(now.Add(time.Second)), sig, "POST", path, "key-1", body)
		},
		"sin esquema sha256=": func() error {
			return nexosaccess.Verify(secret, now, stamp, sig[len("sha256="):], "POST", path, "key-1", body)
		},
		"firma vacía":   func() error { return nexosaccess.Verify(secret, now, stamp, "", "POST", path, "key-1", body) },
		"sin marca":     func() error { return nexosaccess.Verify(secret, now, "", sig, "POST", path, "key-1", body) },
		"marca no num.": func() error { return nexosaccess.Verify(secret, now, "ayer", sig, "POST", path, "key-1", body) },
		"secreto vacío": func() error { return nexosaccess.Verify(nil, now, stamp, sig, "POST", path, "key-1", body) },
	}
	for name, run := range cases {
		if err := run(); err != nexosaccess.ErrInvalidSignature {
			t.Errorf("%s: err = %v, quería ErrInvalidSignature", name, err)
		}
	}
}

// Contra la repetición: una llamada capturada deja de servir pasados 300 s, en
// cualquier dirección, aunque la firma sea auténtica.
func TestVerifyEnforcesTheReplayWindow(t *testing.T) {
	for _, tc := range []struct {
		name string
		skew time.Duration
		ok   bool
	}{
		{"justo ahora", 0, true},
		{"4 min en el pasado", -4 * time.Minute, true},
		{"límite 300 s", -300 * time.Second, true},
		{"301 s en el pasado", -301 * time.Second, false},
		{"1 h en el pasado", -time.Hour, false},
		{"301 s en el futuro", 301 * time.Second, false},
	} {
		stamp := ts(now.Add(tc.skew))
		sig := nexosaccess.Sign(secret, stamp, "POST", path, "key-1", body)
		err := nexosaccess.Verify(secret, now, stamp, sig, "POST", path, "key-1", body)
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v, ok esperado = %v", tc.name, err, tc.ok)
		}
	}
}
