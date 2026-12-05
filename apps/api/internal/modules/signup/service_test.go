package signup_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"nava-agenda/internal/modules/signup"
	"nava-agenda/internal/platform/apperr"
)

type fakeRepo struct {
	valid   bool
	outcome signup.Outcome
	err     error
	got     []signup.RedeemInput
	checked []string
}

func (f *fakeRepo) IsValid(_ context.Context, h string) (bool, error) {
	f.checked = append(f.checked, h)
	return f.valid, f.err
}
func (f *fakeRepo) Redeem(_ context.Context, in signup.RedeemInput) (signup.Outcome, error) {
	f.got = append(f.got, in)
	return f.outcome, f.err
}

type fakeHasher struct{ err error }

func (h fakeHasher) Hash(p string) (string, error) { return "hash:" + p, h.err }

type fakeLimiter struct{ err error }

func (l fakeLimiter) Check(context.Context, string) error { return l.err }

func newService(repo *fakeRepo, lim fakeLimiter) *signup.Service {
	return signup.NewService(signup.Deps{
		Repo:   repo,
		Hasher: fakeHasher{},
		ValidatePassword: func(p, email string) error {
			if len(p) < 10 {
				return apperr.Validation("la contraseña debe tener al menos 10 caracteres")
			}
			return nil
		},
		ValidateLogo: func(declared string, data []byte) (string, error) {
			if declared != "image/png" {
				return "", apperr.Validation("el logo debe ser una imagen JPEG o PNG válida")
			}
			return declared, nil
		},
		Limiter: lim,
	})
}

func goodRequest(t *testing.T) signup.Request {
	t.Helper()
	token, err := signup.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	return signup.Request{
		Token: token, Email: " Dueno@Ejemplo.Test ", Phone: "+57 300 111 2233", FullName: "  Ana Pérez ",
		Password: "una-clave-larga", BusinessName: " Vibras ", CompanyName: " Vibras S.A.S. ", BrandAccent: "emerald",
	}
}

func TestToken_Has32BytesAndOnlyTheHashIsDerivable(t *testing.T) {
	a, _ := signup.NewToken()
	b, _ := signup.NewToken()
	if a == b || len(a) != 43 {
		t.Fatalf("el token debe ser aleatorio y de 43 caracteres base64url (32 bytes): %q", a)
	}
	h := signup.HashToken(a)
	if len(h) != 64 || strings.Contains(h, a) || h != signup.HashToken(a) {
		t.Fatalf("el hash debe ser SHA-256 hexadecimal estable: %q", h)
	}
}

func TestRegister_NormalizesAndHashesBeforeCallingTheRepository(t *testing.T) {
	repo := &fakeRepo{outcome: signup.OutcomeCreated}
	req := goodRequest(t)
	if err := newService(repo, fakeLimiter{}).Register(context.Background(), "1.2.3.4", req); err != nil {
		t.Fatalf("Register: %v", err)
	}
	in := repo.got[0]
	if in.Email != "dueno@ejemplo.test" || in.Phone != "+573001112233" || in.FullName != "Ana Pérez" ||
		in.BusinessName != "Vibras" || in.CompanyName != "Vibras S.A.S." || in.BrandAccent != "emerald" {
		t.Fatalf("datos normalizados = %+v", in)
	}
	if in.PasswordHash != "hash:una-clave-larga" || strings.Contains(in.TokenHash, req.Token) || len(in.TokenHash) != 64 {
		t.Fatalf("la contraseña va cifrada y el token solo como hash: %+v", in)
	}
}

func TestRegister_BusinessNameFallbacks(t *testing.T) {
	cases := []struct{ business, company, want string }{
		{"Vibras", "Otra", "Vibras"},
		{"", "Vibras S.A.S.", "Vibras S.A.S."},
		{"", "", "Negocio de Ana Pérez"},
	}
	for _, c := range cases {
		repo := &fakeRepo{outcome: signup.OutcomeCreated}
		req := goodRequest(t)
		req.BusinessName, req.CompanyName = c.business, c.company
		if err := newService(repo, fakeLimiter{}).Register(context.Background(), "ip", req); err != nil {
			t.Fatal(err)
		}
		if repo.got[0].BusinessName != c.want {
			t.Errorf("negocio %q/%q = %q, esperado %q", c.business, c.company, repo.got[0].BusinessName, c.want)
		}
	}
}

func TestRegister_DefaultsAccentAndRejectsOutsideThePalette(t *testing.T) {
	repo := &fakeRepo{outcome: signup.OutcomeCreated}
	req := goodRequest(t)
	req.BrandAccent = ""
	if err := newService(repo, fakeLimiter{}).Register(context.Background(), "ip", req); err != nil || repo.got[0].BrandAccent != "brass" {
		t.Fatalf("sin color rige Alba: %v %+v", err, repo.got)
	}
	req.BrandAccent = "magenta"
	assertKind(t, newService(repo, fakeLimiter{}).Register(context.Background(), "ip", req), apperr.KindValidation)
}

func TestRegister_ValidationNeverReachesTheRepository(t *testing.T) {
	mutations := map[string]func(*signup.Request){
		"correo":           func(r *signup.Request) { r.Email = "no-es-correo" },
		"teléfono":         func(r *signup.Request) { r.Phone = "3001112233" },
		"nombre vacío":     func(r *signup.Request) { r.FullName = "   " },
		"nombre largo":     func(r *signup.Request) { r.FullName = strings.Repeat("a", 121) },
		"negocio largo":    func(r *signup.Request) { r.BusinessName = strings.Repeat("a", 121) },
		"empresa larga":    func(r *signup.Request) { r.CompanyName = strings.Repeat("a", 81) },
		"contraseña corta": func(r *signup.Request) { r.Password = "corta" },
		"logo inválido": func(r *signup.Request) {
			r.Logo, r.LogoType = []byte("no es imagen"), "text/plain"
		},
	}
	for name, mutate := range mutations {
		repo := &fakeRepo{outcome: signup.OutcomeCreated}
		req := goodRequest(t)
		mutate(&req)
		assertKind(t, newService(repo, fakeLimiter{}).Register(context.Background(), "ip", req), apperr.KindValidation)
		if len(repo.got) != 0 {
			t.Errorf("%s: no debía llegar al repositorio", name)
		}
	}
}

func TestRegister_LogoTravelsWithItsValidatedType(t *testing.T) {
	repo := &fakeRepo{outcome: signup.OutcomeCreated}
	req := goodRequest(t)
	req.Logo, req.LogoType = []byte{1, 2, 3}, "image/png"
	if err := newService(repo, fakeLimiter{}).Register(context.Background(), "ip", req); err != nil {
		t.Fatal(err)
	}
	if repo.got[0].LogoType != "image/png" || len(repo.got[0].Logo) != 3 {
		t.Fatalf("logo = %+v", repo.got[0])
	}
}

func TestRegister_OutcomesMapToErrors(t *testing.T) {
	cases := map[signup.Outcome]apperr.Kind{
		signup.OutcomeInvalidLink: apperr.KindGone,
		signup.OutcomeEmailTaken:  apperr.KindConflict,
	}
	for outcome, kind := range cases {
		repo := &fakeRepo{outcome: outcome}
		assertKind(t, newService(repo, fakeLimiter{}).Register(context.Background(), "ip", goodRequest(t)), kind)
	}
	repo := &fakeRepo{err: errors.New("base caída")}
	assertKind(t, newService(repo, fakeLimiter{}).Register(context.Background(), "ip", goodRequest(t)), apperr.KindInternal)
	hasherFails := signup.NewService(signup.Deps{Repo: &fakeRepo{}, Hasher: fakeHasher{err: errors.New("x")},
		ValidatePassword: func(string, string) error { return nil }, ValidateLogo: nil, Limiter: fakeLimiter{}})
	assertKind(t, hasherFails.Register(context.Background(), "ip", goodRequest(t)), apperr.KindInternal)
}

func TestRegister_MalformedTokenIsGoneWithoutTouchingTheDatabase(t *testing.T) {
	repo := &fakeRepo{outcome: signup.OutcomeCreated}
	req := goodRequest(t)
	req.Token = "corto"
	assertKind(t, newService(repo, fakeLimiter{}).Register(context.Background(), "ip", req), apperr.KindGone)
	assertKind(t, newService(repo, fakeLimiter{}).Status(context.Background(), "corto"), apperr.KindGone)
	if len(repo.got) != 0 || len(repo.checked) != 0 {
		t.Fatal("un token mal formado no consulta la base")
	}
}

func TestStatus_ValidAndGone(t *testing.T) {
	token, _ := signup.NewToken()
	repo := &fakeRepo{valid: true}
	if err := newService(repo, fakeLimiter{}).Status(context.Background(), token); err != nil {
		t.Fatalf("vigente: %v", err)
	}
	if repo.checked[0] != signup.HashToken(token) {
		t.Fatal("se consulta por el hash, nunca por el token")
	}
	repo.valid = false
	assertKind(t, newService(repo, fakeLimiter{}).Status(context.Background(), token), apperr.KindGone)
	repo.err = errors.New("base caída")
	assertKind(t, newService(repo, fakeLimiter{}).Status(context.Background(), token), apperr.KindInternal)
}

func TestLimiterBlocksBeforeAnyWork(t *testing.T) {
	repo := &fakeRepo{valid: true, outcome: signup.OutcomeCreated}
	svc := newService(repo, fakeLimiter{err: apperr.RateLimited("espera", 30)})
	assertKind(t, svc.Register(context.Background(), "ip", goodRequest(t)), apperr.KindRateLimited)
	if len(repo.got) != 0 {
		t.Fatal("un límite superado no toca la base")
	}
	// La comprobación del enlace no cuenta contra el límite por IP.
	token, _ := signup.NewToken()
	if err := svc.Status(context.Background(), token); err != nil {
		t.Fatalf("Status no depende del límite: %v", err)
	}
}

func assertKind(t *testing.T, err error, want apperr.Kind) {
	t.Helper()
	got, ok := apperr.As(err)
	if !ok || got.Kind != want {
		t.Fatalf("error = %v, esperado %s", err, want)
	}
}
