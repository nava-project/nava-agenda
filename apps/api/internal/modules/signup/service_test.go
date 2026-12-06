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
	accountType string // vacío = invitación no vigente
	outcome     signup.Outcome
	code        signup.CodeOutcome
	taken       bool
	err         error
	got         []signup.RedeemInput
	requested   []signup.CodeRequestInput
	checked     []string
}

func (f *fakeRepo) AccountType(_ context.Context, h string) (string, bool, error) {
	f.checked = append(f.checked, h)
	return f.accountType, f.accountType != "", f.err
}
func (f *fakeRepo) EmailTaken(context.Context, string) (bool, error) { return f.taken, f.err }
func (f *fakeRepo) RequestCode(_ context.Context, in signup.CodeRequestInput) (signup.CodeOutcome, error) {
	f.requested = append(f.requested, in)
	if f.code.Result == "" {
		return signup.CodeOutcome{Result: "created"}, f.err
	}
	return f.code, f.err
}
func (f *fakeRepo) Redeem(_ context.Context, in signup.RedeemInput) (signup.Outcome, error) {
	f.got = append(f.got, in)
	return f.outcome, f.err
}

type fakeHasher struct{ err error }

func (h fakeHasher) Hash(p string) (string, error) { return "hash:" + p, h.err }

type fakeLimiter struct{ err error }

func (l fakeLimiter) Check(context.Context, string) error { return l.err }

type sentCode struct{ channel, destination, code string }

type fakeSender struct {
	sent []sentCode
	err  error
}

func (s *fakeSender) SendCode(_ context.Context, channel, destination, code string) error {
	if s.err != nil {
		return s.err
	}
	s.sent = append(s.sent, sentCode{channel, destination, code})
	return nil
}

type harness struct {
	repo   *fakeRepo
	sender *fakeSender
	svc    *signup.Service
}

func newHarness(repo *fakeRepo, lim fakeLimiter, whatsapp bool) harness {
	sender := &fakeSender{}
	return harness{repo: repo, sender: sender, svc: signup.NewService(signup.Deps{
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
		Limiter:           lim,
		CodeLimiter:       lim,
		Sender:            sender,
		Secret:            []byte("secreto-de-prueba"),
		WhatsAppAvailable: whatsapp,
	})}
}

func newService(repo *fakeRepo, lim fakeLimiter) *signup.Service {
	return newHarness(repo, lim, true).svc
}

func goodRequest(t *testing.T) signup.Request {
	t.Helper()
	token, err := signup.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	return signup.Request{
		Token: token, Email: " Dueno@Ejemplo.Test ", Phone: "+57 300 111 2233", FullName: "  Ana Pérez ",
		Password: "una-clave-larga", PasswordConfirmation: "una-clave-larga", BusinessName: " Vibras ",
		BrandAccent: "emerald", Channel: "email", Code: "482913",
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
	repo := &fakeRepo{accountType: "empresa", outcome: signup.OutcomeCreated}
	req := goodRequest(t)
	if err := newService(repo, fakeLimiter{}).Register(context.Background(), "1.2.3.4", req); err != nil {
		t.Fatalf("Register: %v", err)
	}
	in := repo.got[0]
	if in.Email != "dueno@ejemplo.test" || in.Phone != "+573001112233" || in.FullName != "Ana Pérez" ||
		in.BusinessName != "Vibras" || in.BrandAccent != "emerald" || in.Channel != "email" {
		t.Fatalf("datos normalizados = %+v", in)
	}
	if in.PasswordHash != "hash:una-clave-larga" || strings.Contains(in.TokenHash, req.Token) || len(in.TokenHash) != 64 {
		t.Fatalf("la contraseña va cifrada y el token solo como hash: %+v", in)
	}
	// El contacto y el código viajan como HMAC, nunca en claro.
	for _, h := range []string{in.ContactHash, in.CodeHash} {
		if len(h) != 64 || strings.Contains(h, "482913") || strings.Contains(h, "ejemplo") {
			t.Fatalf("el contacto y el código van como HMAC de 64 hex: %q", h)
		}
	}
}

func TestRegister_BusinessNameFallsBackToThePersonsName(t *testing.T) {
	cases := []struct{ business, want string }{
		{"Vibras", "Vibras"},
		{"   ", "Negocio de Ana Pérez"},
		{"", "Negocio de Ana Pérez"},
	}
	for _, c := range cases {
		repo := &fakeRepo{accountType: "empresa", outcome: signup.OutcomeCreated}
		req := goodRequest(t)
		req.BusinessName = c.business
		if err := newService(repo, fakeLimiter{}).Register(context.Background(), "ip", req); err != nil {
			t.Fatal(err)
		}
		if repo.got[0].BusinessName != c.want {
			t.Errorf("negocio %q = %q, esperado %q", c.business, repo.got[0].BusinessName, c.want)
		}
	}
}

func TestRegister_DefaultsAccentAndRejectsOutsideThePalette(t *testing.T) {
	repo := &fakeRepo{accountType: "empresa", outcome: signup.OutcomeCreated}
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
		"correo":              func(r *signup.Request) { r.Email = "no-es-correo" },
		"teléfono":            func(r *signup.Request) { r.Phone = "3001112233" },
		"nombre vacío":        func(r *signup.Request) { r.FullName = "   " },
		"nombre largo":        func(r *signup.Request) { r.FullName = strings.Repeat("a", 121) },
		"negocio largo":       func(r *signup.Request) { r.BusinessName = strings.Repeat("a", 121) },
		"contraseña corta":    func(r *signup.Request) { r.Password, r.PasswordConfirmation = "corta", "corta" },
		"no coinciden":        func(r *signup.Request) { r.PasswordConfirmation = "otra-clave-larga" },
		"sin confirmación":    func(r *signup.Request) { r.PasswordConfirmation = "" },
		"canal desconocido":   func(r *signup.Request) { r.Channel = "sms" },
		"sin canal":           func(r *signup.Request) { r.Channel = "" },
		"código corto":        func(r *signup.Request) { r.Code = "12345" },
		"código con letras":   func(r *signup.Request) { r.Code = "12a456" },
		"código vacío":        func(r *signup.Request) { r.Code = "" },
		"logo inválido":       func(r *signup.Request) { r.Logo, r.LogoType = []byte("no es imagen"), "text/plain" },
		"sin teléfono":        func(r *signup.Request) { r.Phone = "" },
		"correo muy largo":    func(r *signup.Request) { r.Email = strings.Repeat("a", 250) + "@e.co" },
		"teléfono sin indica": func(r *signup.Request) { r.Phone = "+0123456789" },
	}
	for name, mutate := range mutations {
		repo := &fakeRepo{accountType: "empresa", outcome: signup.OutcomeCreated}
		req := goodRequest(t)
		mutate(&req)
		assertKind(t, newService(repo, fakeLimiter{}).Register(context.Background(), "ip", req), apperr.KindValidation)
		if len(repo.got) != 0 {
			t.Errorf("%s: no debía llegar al repositorio", name)
		}
	}
}

func TestRegister_LogoTravelsWithItsValidatedType(t *testing.T) {
	repo := &fakeRepo{accountType: "empresa", outcome: signup.OutcomeCreated}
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
		signup.OutcomeCodeWrong:   apperr.KindCodeWrong,
		signup.OutcomeCodeExpired: apperr.KindCodeExpired,
		signup.OutcomeCodeLocked:  apperr.KindCodeLocked,
	}
	for outcome, kind := range cases {
		repo := &fakeRepo{accountType: "empresa", outcome: outcome}
		assertKind(t, newService(repo, fakeLimiter{}).Register(context.Background(), "ip", goodRequest(t)), kind)
	}
	repo := &fakeRepo{accountType: "empresa", err: errors.New("base caída")}
	assertKind(t, newService(repo, fakeLimiter{}).Register(context.Background(), "ip", goodRequest(t)), apperr.KindInternal)
	hasherFails := signup.NewService(signup.Deps{Repo: &fakeRepo{accountType: "empresa"}, Hasher: fakeHasher{err: errors.New("x")},
		ValidatePassword: func(string, string) error { return nil }, ValidateLogo: nil, Limiter: fakeLimiter{}})
	assertKind(t, hasherFails.Register(context.Background(), "ip", goodRequest(t)), apperr.KindInternal)
}

func TestRegister_CodeIsBoundToTheChannelAndTheContact(t *testing.T) {
	hash := func(mutate func(*signup.Request)) signup.RedeemInput {
		repo := &fakeRepo{accountType: "empresa", outcome: signup.OutcomeCreated}
		req := goodRequest(t)
		req.Token = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		mutate(&req)
		if err := newService(repo, fakeLimiter{}).Register(context.Background(), "ip", req); err != nil {
			t.Fatal(err)
		}
		return repo.got[0]
	}
	base := hash(func(*signup.Request) {})
	if again := hash(func(*signup.Request) {}); again.CodeHash != base.CodeHash || again.ContactHash != base.ContactHash {
		t.Fatal("el HMAC es estable para los mismos datos")
	}
	other := hash(func(r *signup.Request) { r.Code = "000000" })
	if other.CodeHash == base.CodeHash || other.ContactHash != base.ContactHash {
		t.Fatal("otro código cambia el HMAC del código y no el del contacto")
	}
	wa := hash(func(r *signup.Request) { r.Channel = "whatsapp" })
	if wa.CodeHash == base.CodeHash || wa.ContactHash == base.ContactHash {
		t.Fatal("el código del correo no sirve para WhatsApp")
	}
	otherMail := hash(func(r *signup.Request) { r.Email = "otro@ejemplo.test" })
	if otherMail.ContactHash == base.ContactHash {
		t.Fatal("el código es de un correo concreto")
	}
}

func TestRegister_MalformedTokenIsGoneWithoutTouchingTheDatabase(t *testing.T) {
	repo := &fakeRepo{accountType: "empresa", outcome: signup.OutcomeCreated}
	req := goodRequest(t)
	req.Token = "corto"
	assertKind(t, newService(repo, fakeLimiter{}).Register(context.Background(), "ip", req), apperr.KindGone)
	_, err := newService(repo, fakeLimiter{}).Status(context.Background(), "corto")
	assertKind(t, err, apperr.KindGone)
	if len(repo.got) != 0 || len(repo.checked) != 0 {
		t.Fatal("un token mal formado no consulta la base")
	}
}

func TestStatus_ReportsTheTypeAndTheChannels(t *testing.T) {
	token, _ := signup.NewToken()
	repo := &fakeRepo{accountType: "independiente"}
	info, err := newHarness(repo, fakeLimiter{}, true).svc.Status(context.Background(), token)
	if err != nil || info.AccountType != "independiente" || len(info.Channels) != 2 || info.Channels[1] != "whatsapp" {
		t.Fatalf("vigente con WhatsApp: %+v %v", info, err)
	}
	if repo.checked[0] != signup.HashToken(token) {
		t.Fatal("se consulta por el hash, nunca por el token")
	}
	info, err = newHarness(repo, fakeLimiter{}, false).svc.Status(context.Background(), token)
	if err != nil || len(info.Channels) != 1 || info.Channels[0] != "email" {
		t.Fatalf("sin WhatsApp solo se ofrece el correo: %+v %v", info, err)
	}
	repo.accountType = ""
	_, err = newService(repo, fakeLimiter{}).Status(context.Background(), token)
	assertKind(t, err, apperr.KindGone)
	repo.err = errors.New("base caída")
	_, err = newService(repo, fakeLimiter{}).Status(context.Background(), token)
	assertKind(t, err, apperr.KindInternal)
}

func TestSendCode_SendsASixDigitCodeByTheChosenChannelAndStoresOnlyHashes(t *testing.T) {
	for _, tc := range []struct{ channel, destination string }{
		{"email", "dueno@ejemplo.test"},
		{"whatsapp", "+573001112233"},
	} {
		repo := &fakeRepo{accountType: "empresa"}
		h := newHarness(repo, fakeLimiter{}, true)
		req := goodRequest(t)
		req.Channel = tc.channel
		sent, err := h.svc.SendCode(context.Background(), "ip", req)
		if err != nil {
			t.Fatalf("%s: SendCode: %v", tc.channel, err)
		}
		if sent.ExpiresInSeconds != 600 || sent.ResendInSeconds != 60 {
			t.Fatalf("vigencia y espera = %+v", sent)
		}
		if len(h.sender.sent) != 1 || h.sender.sent[0].channel != tc.channel || h.sender.sent[0].destination != tc.destination {
			t.Fatalf("%s: se envió %+v", tc.channel, h.sender.sent)
		}
		code := h.sender.sent[0].code
		if len(code) != 6 || strings.Trim(code, "0123456789") != "" {
			t.Fatalf("el código son 6 dígitos: %q", code)
		}
		got := repo.requested[0]
		for _, v := range []string{got.ContactHash, got.CodeHash, got.TokenHash} {
			if len(v) != 64 || strings.Contains(v, code) {
				t.Fatalf("solo hashes de 64 hex llegan a la base: %q", v)
			}
		}
		// El mismo código que se envió abre el registro: los HMAC coinciden con los de Register.
		repo.outcome = signup.OutcomeCreated
		req.Code = code
		if err := h.svc.Register(context.Background(), "ip", req); err != nil {
			t.Fatal(err)
		}
		if repo.got[0].CodeHash != got.CodeHash || repo.got[0].ContactHash != got.ContactHash {
			t.Fatalf("%s: el HMAC del envío y el del registro deben coincidir", tc.channel)
		}
	}
}

func TestSendCode_RefusesBeforeSendingAnything(t *testing.T) {
	type tc struct {
		name   string
		repo   *fakeRepo
		lim    fakeLimiter
		mutate func(*signup.Request)
		wa     bool
		kind   apperr.Kind
	}
	valid := func() *fakeRepo { return &fakeRepo{accountType: "empresa"} }
	cases := []tc{
		{"enlace no vigente", &fakeRepo{}, fakeLimiter{}, func(*signup.Request) {}, true, apperr.KindGone},
		{"token mal formado", valid(), fakeLimiter{}, func(r *signup.Request) { r.Token = "corto" }, true, apperr.KindGone},
		{"el correo ya tiene cuenta", &fakeRepo{accountType: "empresa", taken: true}, fakeLimiter{}, func(*signup.Request) {}, true, apperr.KindConflict},
		{"contraseñas distintas", valid(), fakeLimiter{}, func(r *signup.Request) { r.PasswordConfirmation = "otra" }, true, apperr.KindValidation},
		{"WhatsApp no disponible", valid(), fakeLimiter{}, func(r *signup.Request) { r.Channel = "whatsapp" }, false, apperr.KindValidation},
		{"límite por IP", valid(), fakeLimiter{err: apperr.RateLimited("espera", 30)}, func(*signup.Request) {}, true, apperr.KindRateLimited},
		{"reenvío demasiado pronto", &fakeRepo{accountType: "empresa", code: signup.CodeOutcome{Result: "cooldown", RetryAfterSeconds: 42}}, fakeLimiter{}, func(*signup.Request) {}, true, apperr.KindRateLimited},
		{"tope por contacto", &fakeRepo{accountType: "empresa", code: signup.CodeOutcome{Result: "contact_limit", RetryAfterSeconds: 600}}, fakeLimiter{}, func(*signup.Request) {}, true, apperr.KindRateLimited},
		{"invitación gastada entre medias", &fakeRepo{accountType: "empresa", code: signup.CodeOutcome{Result: "invalid_link"}}, fakeLimiter{}, func(*signup.Request) {}, true, apperr.KindGone},
	}
	for _, c := range cases {
		h := newHarness(c.repo, c.lim, c.wa)
		req := goodRequest(t)
		c.mutate(&req)
		_, err := h.svc.SendCode(context.Background(), "ip", req)
		assertKind(t, err, c.kind)
		if len(h.sender.sent) != 0 {
			t.Errorf("%s: no debía enviar nada", c.name)
		}
	}
}

func TestSendCode_ReportsTheWaitWhenResendingTooSoon(t *testing.T) {
	repo := &fakeRepo{accountType: "empresa", code: signup.CodeOutcome{Result: "cooldown", RetryAfterSeconds: 42}}
	_, err := newService(repo, fakeLimiter{}).SendCode(context.Background(), "ip", goodRequest(t))
	appErr, ok := apperr.As(err)
	if !ok || appErr.Kind != apperr.KindRateLimited || appErr.RetryAfterSeconds != 42 {
		t.Fatalf("error = %+v", err)
	}
}

func TestSendCode_ProviderFailureIs503AndDoesNotLeak(t *testing.T) {
	repo := &fakeRepo{accountType: "empresa"}
	h := newHarness(repo, fakeLimiter{}, true)
	h.sender.err = errors.New("falló el envío a dueno@ejemplo.test con 482913")
	_, err := h.svc.SendCode(context.Background(), "ip", goodRequest(t))
	assertKind(t, err, apperr.KindUnavailable)
	if strings.Contains(err.Error(), "dueno@ejemplo.test") || strings.Contains(err.Error(), "482913") {
		t.Fatalf("el error no puede incluir el destino ni el código: %v", err)
	}
}

func TestLimiterBlocksBeforeAnyWork(t *testing.T) {
	repo := &fakeRepo{accountType: "empresa", outcome: signup.OutcomeCreated}
	svc := newService(repo, fakeLimiter{err: apperr.RateLimited("espera", 30)})
	assertKind(t, svc.Register(context.Background(), "ip", goodRequest(t)), apperr.KindRateLimited)
	if len(repo.got) != 0 {
		t.Fatal("un límite superado no toca la base")
	}
	// La comprobación del enlace no cuenta contra el límite por IP.
	token, _ := signup.NewToken()
	if _, err := svc.Status(context.Background(), token); err != nil {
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
