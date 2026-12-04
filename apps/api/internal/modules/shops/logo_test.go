package shops

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
	"time"

	"nava-agenda/internal/platform/apperr"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.White)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func jpegOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func kindOf(err error) apperr.Kind {
	var e *apperr.Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

func TestValidateLogo(t *testing.T) {
	cases := []struct {
		name     string
		declared string
		data     []byte
		ok       bool
	}{
		{"png ancho válido", LogoContentTypePNG, pngOf(t, 400, 120), true},
		{"jpeg válido", LogoContentTypeJPEG, jpegOf(t, 200, 200), true},
		{"vacío", LogoContentTypePNG, nil, false},
		{"tipo declarado no coincide con los bytes", LogoContentTypeJPEG, pngOf(t, 64, 64), false},
		{"texto que dice ser png", LogoContentTypePNG, []byte("<svg onload=alert(1)>"), false},
		{"demasiado pequeño", LogoContentTypePNG, pngOf(t, 16, 16), false},
		{"demasiado grande por lado", LogoContentTypePNG, pngOf(t, 2000, 100), false},
		{"más de 512 KiB", LogoContentTypePNG, append(pngOf(t, 64, 64), make([]byte, MaxLogoBytes)...), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ValidateLogo(c.declared, c.data)
			if (err == nil) != c.ok {
				t.Fatalf("ok=%v, err=%v", c.ok, err)
			}
			if err != nil && kindOf(err) != apperr.KindValidation {
				t.Fatalf("debe ser un error de validación, fue %v", err)
			}
		})
	}
}

type fakeLogoRepo struct {
	logo  StoredLogo
	found bool
	puts  int
}

func (f *fakeLogoRepo) Put(_ context.Context, _ string, l Logo) (time.Time, error) {
	f.puts++
	f.logo = StoredLogo{ContentType: l.ContentType, Data: l.Data, UpdatedAt: time.Unix(1, 0)}
	f.found = true
	return f.logo.UpdatedAt, nil
}
func (f *fakeLogoRepo) Get(context.Context, string) (StoredLogo, bool, error) {
	return f.logo, f.found, nil
}
func (f *fakeLogoRepo) Delete(context.Context, string) error { f.found = false; return nil }

func TestLogoService_SetGetRemove(t *testing.T) {
	repo := &fakeLogoRepo{}
	s := NewLogoService(repo)
	ctx := context.Background()

	if _, err := s.Get(ctx, "b"); kindOf(err) != apperr.KindNotFound {
		t.Fatalf("sin logo debe ser NotFound, fue %v", err)
	}
	if _, err := s.Set(ctx, "b", LogoContentTypePNG, []byte("no es una imagen")); err == nil || repo.puts != 0 {
		t.Fatalf("una entrada inválida no debe llegar al repositorio (puts=%d, err=%v)", repo.puts, err)
	}
	if _, err := s.Set(ctx, "b", LogoContentTypePNG, pngOf(t, 100, 100)); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get(ctx, "b"); err != nil || got.ContentType != LogoContentTypePNG {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if err := s.Remove(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(ctx, "b"); err != nil {
		t.Fatalf("quitar dos veces debe ser idempotente: %v", err)
	}
}
