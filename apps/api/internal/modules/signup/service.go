package signup

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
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
)

// Parámetros del código de verificación (DEC-201): los de DEC-178 para el código de acceso del cliente.
const (
	CodeTTLSeconds        = 600
	CodeMaxAttempts       = 5
	CodeResendSeconds     = 60
	CodeContactLimit      = 3
	CodeContactWindowSecs = 900
)

// Tipos de cuenta que puede crear una invitación (DEC-134, DEC-201).
const (
	AccountEmpresa       = "empresa"
	AccountIndependiente = "independiente"
)

// Canales del código.
const (
	ChannelEmail    = "email"
	ChannelWhatsApp = "whatsapp"
)

// linkGoneMessage es el ÚNICO texto para un enlace inexistente, usado o vencido.
const linkGoneMessage = "Este enlace de registro ya no está disponible. Pide uno nuevo a quien te lo envió."

var (
	// Mismas formas que los CHECK de staff_user: el servidor rechaza antes que la base.
	emailShape = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)
	phoneE164  = regexp.MustCompile(`^\+[1-9][0-9]{7,14}$`)
	// 43 caracteres base64url sin relleno = 32 bytes.
	tokenShape = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	codeShape  = regexp.MustCompile(`^[0-9]{6}$`)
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
	OutcomeCodeExpired Outcome = "code_expired"
	OutcomeCodeWrong   Outcome = "code_wrong"
	OutcomeCodeLocked  Outcome = "code_locked"
)

// RedeemInput son los datos ya validados y con la contraseña ya cifrada. ContactHash y CodeHash
// son HMAC: la base solo los compara (DEC-062).
type RedeemInput struct {
	TokenHash    string
	Email        string
	Phone        string
	FullName     string
	PasswordHash string
	BusinessName string
	BrandAccent  string
	LogoType     string
	Logo         []byte
	Channel      string
	ContactHash  string
	CodeHash     string
	// Location es la ubicación del independiente (DEC-202); nil para la cuenta de empresa.
	Location *Location
}

// CodeRequestInput es la solicitud de un código ya con sus HMAC.
type CodeRequestInput struct {
	TokenHash   string
	Channel     string
	ContactHash string
	CodeHash    string
}

// CodeOutcome es el resultado de registrar la solicitud de un código.
type CodeOutcome struct {
	// Result es created, invalid_link, cooldown o contact_limit.
	Result string
	// RetryAfterSeconds acompaña cooldown y contact_limit.
	RetryAfterSeconds int
}

// Repository es el puerto de persistencia. El consumo es atómico: crea todo o nada.
type Repository interface {
	// AccountType devuelve el tipo de la invitación vigente; ok=false si no existe, está usada o venció.
	AccountType(ctx context.Context, tokenHash string) (accountType string, ok bool, err error)
	EmailTaken(ctx context.Context, email string) (bool, error)
	RequestCode(ctx context.Context, in CodeRequestInput) (CodeOutcome, error)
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

// CodeSender entrega el código por el canal elegido. destination es el correo o el teléfono E.164.
// El error devuelto nunca incluye el destino ni el código (RN-DAT-02).
type CodeSender interface {
	SendCode(ctx context.Context, channel, destination, code string) error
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
	// Limiter acota el envío del formulario y CodeLimiter el pedido de códigos; ambos por IP y
	// con contadores aparte.
	Limiter     Limiter
	CodeLimiter Limiter
	// Sender entrega los códigos; Secret es el secreto de despliegue con el que se firman (DEC-062).
	Sender CodeSender
	Secret []byte
	// WhatsAppAvailable dice si el despliegue puede enviar el código por WhatsApp.
	WhatsAppAvailable bool
	// Geocoder ubica la dirección del independiente al pedir el código (DEC-202). Nil = no disponible.
	Geocoder Geocoder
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

// ValidAccountType dice si es un tipo que una invitación puede llevar.
func ValidAccountType(t string) bool { return t == AccountEmpresa || t == AccountIndependiente }

// Info es lo que la pantalla necesita saber de una invitación vigente.
type Info struct {
	AccountType string
	Channels    []string
}

// Status dice si el enlace sigue vigente y de qué tipo es. Un token mal formado ni consulta la base.
// No pasa por el límite por IP: el token tiene 256 bits (adivinarlo no es viable) y la consulta es
// barata; el límite protege el envío, que es lo que cuesta (argon2id) y lo que crea cuentas.
func (s *Service) Status(ctx context.Context, token string) (Info, error) {
	if !tokenShape.MatchString(token) {
		return Info{}, apperr.Gone(linkGoneMessage)
	}
	t, ok, err := s.d.Repo.AccountType(ctx, HashToken(token))
	if err != nil {
		return Info{}, apperr.Internal(err)
	}
	if !ok {
		return Info{}, apperr.Gone(linkGoneMessage)
	}
	return Info{AccountType: t, Channels: s.channels()}, nil
}

func (s *Service) channels() []string {
	if s.d.WhatsAppAvailable {
		return []string{ChannelEmail, ChannelWhatsApp}
	}
	return []string{ChannelEmail}
}

// Request es el formulario de registro. Logo es opcional. En el envío del código solo se usan los
// campos de texto; en el registro, además, Code y el logo.
type Request struct {
	Token                string
	Email                string
	Phone                string
	FullName             string
	Password             string
	PasswordConfirmation string
	BusinessName         string
	BrandAccent          string
	LogoType             string
	Logo                 []byte
	// Channel es el canal elegido para el código: email o whatsapp.
	Channel string
	// Code son los 6 dígitos que la persona recibió.
	Code string

	// Ubicación del independiente (DEC-202). HasPhysicalLocation nil = no se respondió; la cuenta de
	// empresa no los envía. Latitude y Longitude, si vienen, van juntas (punto ya resuelto).
	HasPhysicalLocation *bool
	Address             string
	Latitude            *float64
	Longitude           *float64
	OffersHomeService   bool
}

// CodeSent dice cuánto vale el código y cuándo se puede pedir otro.
type CodeSent struct {
	ExpiresInSeconds int
	ResendInSeconds  int
	// Point es el punto de la dirección del independiente, ya resuelto: el cliente lo reenvía al
	// verificar y no se geocodifica otra vez (DEC-202). Nil sin dirección.
	Point *Point
}

// SendCode valida el formulario, registra la solicitud y entrega un código de 6 dígitos al contacto
// elegido. No crea nada ni gasta la invitación (DEC-201). Un código nuevo invalida el anterior.
func (s *Service) SendCode(ctx context.Context, rawIP string, req Request) (CodeSent, error) {
	if err := s.d.CodeLimiter.Check(ctx, rawIP); err != nil {
		return CodeSent{}, err
	}
	if !tokenShape.MatchString(req.Token) {
		return CodeSent{}, apperr.Gone(linkGoneMessage)
	}
	tokenHash := HashToken(req.Token)
	accountType, ok, err := s.d.Repo.AccountType(ctx, tokenHash)
	if err != nil {
		return CodeSent{}, apperr.Internal(err)
	}
	if !ok {
		return CodeSent{}, apperr.Gone(linkGoneMessage)
	}
	in, err := s.normalize(req)
	if err != nil {
		return CodeSent{}, err
	}
	// La dirección se valida y se ubica AQUÍ, antes de enviar el código: así una dirección que no se
	// puede ubicar se corrige en su campo sin gastar el código ni la espera de reenvío.
	location, err := s.locationFor(ctx, accountType, req)
	if err != nil {
		return CodeSent{}, err
	}
	if req.Channel == ChannelWhatsApp && !s.d.WhatsAppAvailable {
		return CodeSent{}, apperr.Validation("el código por WhatsApp no está disponible: elige el correo")
	}
	taken, err := s.d.Repo.EmailTaken(ctx, in.Email)
	if err != nil {
		return CodeSent{}, apperr.Internal(err)
	}
	if taken {
		return CodeSent{}, errEmailTaken()
	}

	code, err := newCode()
	if err != nil {
		return CodeSent{}, apperr.Internal(err)
	}
	destination := in.destination(req.Channel)
	outcome, err := s.d.Repo.RequestCode(ctx, CodeRequestInput{
		TokenHash:   tokenHash,
		Channel:     req.Channel,
		ContactHash: s.contactHash(tokenHash, req.Channel, destination),
		CodeHash:    s.codeHash(tokenHash, req.Channel, destination, code),
	})
	if err != nil {
		return CodeSent{}, apperr.Internal(err)
	}
	switch outcome.Result {
	case "created":
	case "cooldown":
		return CodeSent{}, apperr.RateLimited("Espera un momento antes de pedir otro código.", outcome.RetryAfterSeconds)
	case "contact_limit":
		return CodeSent{}, apperr.RateLimited("Pediste demasiados códigos. Espera unos minutos e inténtalo de nuevo.", outcome.RetryAfterSeconds)
	default:
		return CodeSent{}, apperr.Gone(linkGoneMessage)
	}
	if err := s.d.Sender.SendCode(ctx, req.Channel, destination, code); err != nil {
		return CodeSent{}, apperr.Unavailable("No pudimos enviar el código. Inténtalo de nuevo en un momento.")
	}
	sent := CodeSent{ExpiresInSeconds: CodeTTLSeconds, ResendInSeconds: CodeResendSeconds}
	if location != nil {
		sent.Point = location.Point
	}
	return sent, nil
}

// Register valida el formulario y el código y, solo entonces, crea la cuenta y el negocio y gasta el
// enlace. Con un código erróneo, vencido o agotado, o con un correo ya registrado, el enlace sigue
// vigente.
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
	if !codeShape.MatchString(strings.TrimSpace(req.Code)) {
		return apperr.Validation("escribe el código de 6 dígitos")
	}
	accountType, ok, err := s.d.Repo.AccountType(ctx, HashToken(req.Token))
	if err != nil {
		return apperr.Internal(err)
	}
	if !ok {
		return apperr.Gone(linkGoneMessage)
	}
	// Normalmente el cliente ya trae el punto que devolvió el envío del código; solo si falta se
	// geocodifica otra vez.
	in.Location, err = s.locationFor(ctx, accountType, req)
	if err != nil {
		return err
	}
	if len(req.Logo) > 0 {
		contentType, err := s.d.ValidateLogo(req.LogoType, req.Logo)
		if err != nil {
			return err
		}
		in.LogoType, in.Logo = contentType, req.Logo
	}
	hash, err := s.d.Hasher.Hash(req.Password)
	if err != nil {
		return apperr.Internal(fmt.Errorf("signup: cifrar contraseña: %w", err))
	}
	in.PasswordHash = hash
	in.TokenHash = HashToken(req.Token)
	in.Channel = req.Channel
	destination := in.destination(req.Channel)
	in.ContactHash = s.contactHash(in.TokenHash, req.Channel, destination)
	in.CodeHash = s.codeHash(in.TokenHash, req.Channel, destination, strings.TrimSpace(req.Code))

	outcome, err := s.d.Repo.Redeem(ctx, in.RedeemInput)
	if err != nil {
		return apperr.Internal(err)
	}
	switch outcome {
	case OutcomeCreated:
		return nil
	case OutcomeEmailTaken:
		return errEmailTaken()
	case OutcomeCodeWrong:
		return apperr.CodeWrong("El código no es correcto. Revísalo e inténtalo de nuevo.")
	case OutcomeCodeLocked:
		return apperr.CodeLocked("Agotaste los intentos con ese código. Pide uno nuevo.")
	case OutcomeCodeExpired:
		return apperr.CodeExpired("El código venció o no es válido. Pide uno nuevo.")
	default:
		return apperr.Gone(linkGoneMessage)
	}
}

func errEmailTaken() error {
	return &apperr.Error{Kind: apperr.KindConflict, Message: "Ya existe una cuenta con ese correo. Usa otro correo o inicia sesión."}
}

// normalized es el formulario validado y con la forma que espera la base.
type normalized struct{ RedeemInput }

func (n normalized) destination(channel string) string {
	if channel == ChannelWhatsApp {
		return n.Phone
	}
	return n.Email
}

func (s *Service) normalize(req Request) (normalized, error) {
	email := strings.ToLower(strings.TrimSpace(req.Email))
	name := strings.TrimSpace(req.FullName)
	business := strings.TrimSpace(req.BusinessName)
	phone := strings.ReplaceAll(strings.TrimSpace(req.Phone), " ", "")
	accent := strings.TrimSpace(req.BrandAccent)
	if accent == "" {
		accent = "brass"
	}

	switch {
	case email == "" || len(email) > maxEmailLen || !emailShape.MatchString(email):
		return normalized{}, apperr.Validation("escribe un correo con formato válido")
	case !phoneE164.MatchString(phone):
		return normalized{}, apperr.Validation("escribe el teléfono con indicativo, por ejemplo +573001234567")
	case name == "" || utf8.RuneCountInString(name) > maxFullName:
		return normalized{}, apperr.Validation("escribe tu nombre (hasta 120 caracteres)")
	case utf8.RuneCountInString(business) > maxBusinessLen:
		return normalized{}, apperr.Validation("el nombre del negocio no puede superar 120 caracteres")
	case !brandAccents[accent]:
		return normalized{}, apperr.Validation("el color elegido no está en la paleta")
	case req.Channel != ChannelEmail && req.Channel != ChannelWhatsApp:
		return normalized{}, apperr.Validation("elige si recibes el código por correo o por WhatsApp")
	case req.Password != req.PasswordConfirmation:
		return normalized{}, apperr.Validation("las contraseñas no coinciden")
	}
	if err := s.d.ValidatePassword(req.Password, email); err != nil {
		return normalized{}, err
	}

	in := RedeemInput{Email: email, Phone: phone, FullName: name, BrandAccent: accent}
	// Nombre del negocio: el escrito; si no, «Negocio de <nombre>».
	if business != "" {
		in.BusinessName = business
	} else {
		in.BusinessName = truncateRunes("Negocio de "+name, maxBusinessLen)
	}
	return normalized{in}, nil
}

// newCode genera 6 dígitos con distribución uniforme (crypto/rand, DEC-064).
func newCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", fmt.Errorf("signup: generar código: %w", err)
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// contactHash y codeHash firman con el secreto de despliegue (DEC-062): el contacto y el código nunca
// se guardan en claro, y un código no sirve en otra invitación, otro canal ni otro contacto.
func (s *Service) contactHash(tokenHash, channel, destination string) string {
	return s.mac("signup-contact", tokenHash, channel, destination)
}

func (s *Service) codeHash(tokenHash, channel, destination, code string) string {
	return s.mac("signup-code", tokenHash, channel, destination, code)
}

func (s *Service) mac(parts ...string) string {
	m := hmac.New(sha256.New, s.d.Secret)
	m.Write([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(m.Sum(nil))
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}
