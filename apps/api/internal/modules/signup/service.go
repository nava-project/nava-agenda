package signup

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"nava-agenda/internal/platform/apperr"
)

// TokenBytes es la entropía del token del enlace (≥ 32 bytes, DEC-199).
const TokenBytes = 32

const (
	maxEmailLen    = 254
	maxFullName    = 120
	maxBusinessLen = 120
	maxCompanyLen  = 80
)

// linkGoneMessage es el ÚNICO texto para un enlace inexistente, usado o vencido.
const linkGoneMessage = "Este enlace de registro ya no está disponible. Pide uno nuevo a quien te lo envió."

var (
	// Mismas formas que los CHECK de staff_user: el servidor rechaza antes que la base.
	emailShape = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)
	phoneE164  = regexp.MustCompile(`^\+[1-9][0-9]{7,14}$`)
	// 43 caracteres base64url sin relleno = 32 bytes.
	tokenShape = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
)

// brandAccents es la paleta cerrada de 6 colores (DEC-188); la tabla repite la lista en su CHECK.
var brandAccents = map[string]bool{
	"brass": true, "emerald": true, "sapphire": true, "ruby": true, "amethyst": true, "copper": true,
}

// Outcome es el resultado del consumo de la invitación.
type Outcome string

const (
	OutcomeCreated     Outcome = "created"
	OutcomeInvalidLink Outcome = "invalid_link"
	OutcomeEmailTaken  Outcome = "email_taken"
)

// RedeemInput son los datos ya validados y con la contraseña ya cifrada.
type RedeemInput struct {
	TokenHash    string
	Email        string
	Phone        string
	FullName     string
	PasswordHash string
	BusinessName string
	CompanyName  string
	BrandAccent  string
	LogoType     string
	Logo         []byte
}

// Repository es el puerto de persistencia. El consumo es atómico: crea todo o nada.
type Repository interface {
	IsValid(ctx context.Context, tokenHash string) (bool, error)
	Redeem(ctx context.Context, in RedeemInput) (Outcome, error)
}

// PasswordHasher cifra la contraseña (argon2id); la implementa el módulo auth y se cablea en main.
type PasswordHasher interface {
	Hash(password string) (string, error)
}

// Limiter cuenta intentos por IP y devuelve un error de apperr (RateLimited) si se superó.
type Limiter interface {
	Check(ctx context.Context, rawIP string) error
}

// Deps agrupa las dependencias del servicio.
type Deps struct {
	Repo   Repository
	Hasher PasswordHasher
	// ValidatePassword aplica la política vigente de contraseñas (DEC-063) y devuelve un
	// apperr.Validation con la regla que incumple.
	ValidatePassword func(password, email string) error
	// ValidateLogo comprueba por sus bytes que sea un JPEG o PNG válido y devuelve su tipo.
	ValidateLogo func(declaredType string, data []byte) (contentType string, err error)
	Limiter      Limiter
}

// Service es el caso de uso del registro por invitación.
type Service struct{ d Deps }

// NewService construye el servicio.
func NewService(d Deps) *Service { return &Service{d: d} }

// NewToken genera un token aleatorio de 32 bytes en base64url, para el comando interno.
func NewToken() (string, error) {
	b := make([]byte, TokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("signup: generar token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// HashToken es el SHA-256 en hexadecimal del token: lo único que se guarda.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Request es el formulario de registro. Logo es opcional.
type Request struct {
	Token        string
	Email        string
	Phone        string
	FullName     string
	Password     string
	BusinessName string
	CompanyName  string
	BrandAccent  string
	LogoType     string
	Logo         []byte
}

// Status dice si el enlace sigue vigente. Un token mal formado ni consulta la base. No pasa por
// el límite por IP: el token tiene 256 bits (adivinarlo no es viable) y la consulta es barata;
// el límite protege el envío, que es lo que cuesta (argon2id) y lo que crea cuentas.
func (s *Service) Status(ctx context.Context, token string) error {
	if !tokenShape.MatchString(token) {
		return apperr.Gone(linkGoneMessage)
	}
	ok, err := s.d.Repo.IsValid(ctx, HashToken(token))
	if err != nil {
		return apperr.Internal(err)
	}
	if !ok {
		return apperr.Gone(linkGoneMessage)
	}
	return nil
}

// Register valida el formulario y crea la cuenta y el negocio. El enlace se consume solo si todo
// sale bien; con un correo ya registrado el enlace sigue vigente.
func (s *Service) Register(ctx context.Context, rawIP string, req Request) error {
	if err := s.d.Limiter.Check(ctx, rawIP); err != nil {
		return err
	}
	if !tokenShape.MatchString(req.Token) {
		return apperr.Gone(linkGoneMessage)
	}
	in, err := s.normalize(req)
	if err != nil {
		return err
	}
	hash, err := s.d.Hasher.Hash(req.Password)
	if err != nil {
		return apperr.Internal(fmt.Errorf("signup: cifrar contraseña: %w", err))
	}
	in.PasswordHash = hash
	in.TokenHash = HashToken(req.Token)

	outcome, err := s.d.Repo.Redeem(ctx, in)
	if err != nil {
		return apperr.Internal(err)
	}
	switch outcome {
	case OutcomeCreated:
		return nil
	case OutcomeEmailTaken:
		return &apperr.Error{Kind: apperr.KindConflict, Message: "Ya existe una cuenta con ese correo. Usa otro correo o inicia sesión."}
	default:
		return apperr.Gone(linkGoneMessage)
	}
}

func (s *Service) normalize(req Request) (RedeemInput, error) {
	email := strings.ToLower(strings.TrimSpace(req.Email))
	name := strings.TrimSpace(req.FullName)
	business := strings.TrimSpace(req.BusinessName)
	company := strings.TrimSpace(req.CompanyName)
	phone := strings.ReplaceAll(strings.TrimSpace(req.Phone), " ", "")
	accent := strings.TrimSpace(req.BrandAccent)
	if accent == "" {
		accent = "brass"
	}

	switch {
	case email == "" || len(email) > maxEmailLen || !emailShape.MatchString(email):
		return RedeemInput{}, apperr.Validation("escribe un correo con formato válido")
	case !phoneE164.MatchString(phone):
		return RedeemInput{}, apperr.Validation("escribe el teléfono con indicativo, por ejemplo +573001234567")
	case name == "" || utf8.RuneCountInString(name) > maxFullName:
		return RedeemInput{}, apperr.Validation("escribe tu nombre (hasta 120 caracteres)")
	case utf8.RuneCountInString(business) > maxBusinessLen:
		return RedeemInput{}, apperr.Validation("el nombre del negocio no puede superar 120 caracteres")
	case utf8.RuneCountInString(company) > maxCompanyLen:
		return RedeemInput{}, apperr.Validation("el nombre de la empresa no puede superar 80 caracteres")
	case !brandAccents[accent]:
		return RedeemInput{}, apperr.Validation("el color elegido no está en la paleta")
	}
	if err := s.d.ValidatePassword(req.Password, email); err != nil {
		return RedeemInput{}, err
	}

	in := RedeemInput{Email: email, Phone: phone, FullName: name, CompanyName: company, BrandAccent: accent}
	// Nombre del negocio: el escrito; si no, el de la empresa; si no, «Negocio de <nombre>».
	switch {
	case business != "":
		in.BusinessName = business
	case company != "":
		in.BusinessName = company
	default:
		in.BusinessName = truncateRunes("Negocio de "+name, maxBusinessLen)
	}

	if len(req.Logo) > 0 {
		contentType, err := s.d.ValidateLogo(req.LogoType, req.Logo)
		if err != nil {
			return RedeemInput{}, err
		}
		in.LogoType, in.Logo = contentType, req.Logo
	}
	return in, nil
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}
