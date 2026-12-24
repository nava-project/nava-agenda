package publicbooking

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/clock"
)

// Domicilio desde Nava Nexos (#915). El chat no tiene mapa: Agenda busca la
// dirección, devuelve lo que encontró para que el cliente lo vea antes de decir
// que sí, y entrega el punto dentro de un token opaco. La cita nunca recibe
// coordenadas sueltas, así que un dato inventado por el modelo no se guarda.
// La dirección y el token son datos personales (RN-DAT-02): ningún log, error ni
// mensaje los incluye.

// Códigos estables del `code` del Problem, para que Nexos decida qué decir sin
// leer texto.
const (
	CodeHomeServiceNotOffered    = "home-service-not-offered"
	CodeAddressNotFound          = "address-not-found"
	CodeAddressIncomplete        = "address-incomplete"
	CodeAddressLookupUnavailable = "address-lookup-unavailable"
	CodeAddressTokenInvalid      = "address-token-invalid"
	CodeAddressTokenExpired      = "address-token-expired"
)

// CodedError añade un código estable a un rechazo.
type CodedError struct {
	Cause error
	Code  string
	// Missing son los números de la placa que el cliente no escribió.
	Missing []string
}

func (e *CodedError) Error() string { return e.Cause.Error() }
func (e *CodedError) Unwrap() error { return e.Cause }

func errNexosHomeNotOffered() error {
	return &CodedError{Code: CodeHomeServiceNotOffered, Cause: errHomeServiceNotOffered()}
}

func errAddressNotFound() error {
	return &CodedError{Code: CodeAddressNotFound, Cause: apperr.Validation("no se encontró una única dirección precisa; pide barrio y ciudad")}
}

// errAddressIncomplete: sin missing, lo escrito está completo y es la dirección
// encontrada la que no llega a la casa.
func errAddressIncomplete(missing []string) error {
	detail := "falta parte de la placa: pide el número de la vía, del cruce o de la casa"
	if len(missing) == 0 {
		detail = "no se encontró la casa exacta; pide barrio y ciudad o la ubicación compartida"
	}
	return &CodedError{Code: CodeAddressIncomplete, Cause: apperr.Validation(detail), Missing: missing}
}

func errAddressLookupUnavailable() error {
	return &CodedError{Code: CodeAddressLookupUnavailable, Cause: apperr.Unavailable("no se pueden buscar direcciones en este momento")}
}

func errAddressTokenInvalid() error {
	return &CodedError{Code: CodeAddressTokenInvalid, Cause: apperr.Validation("el token no corresponde a esta dirección; búscala otra vez")}
}

func errAddressTokenExpired() error {
	return &CodedError{Code: CodeAddressTokenExpired, Cause: apperr.Validation("la búsqueda de la dirección venció; búscala otra vez")}
}

// AddressPoint es un punto geográfico en grados decimales.
type AddressPoint struct {
	Latitude  float64
	Longitude float64
}

// FoundAddress es la dirección que encontró el proveedor.
type FoundAddress struct {
	Formatted string
	City      string
	Point     AddressPoint
}

// Errores del puerto HomeAddressFinder.
var (
	// ErrHomeAddressNotFound: no hay un resultado único y preciso.
	ErrHomeAddressNotFound = errors.New("publicbooking: dirección no encontrada")
	// ErrHomeAddressLookupUnavailable: no se pudo consultar (sin clave, cuota, red).
	ErrHomeAddressLookupUnavailable = errors.New("publicbooking: búsqueda de direcciones no disponible")
)

// HomeAddressFinder busca una dirección en Colombia. near, si no es nil, solo
// inclina los resultados hacia ese punto: no descarta los de otra ciudad.
type HomeAddressFinder interface {
	FindHomeAddress(ctx context.Context, address string, near *AddressPoint) (FoundAddress, error)
}

// addressTokenValidity es lo que vale una búsqueda.
const addressTokenValidity = 24 * time.Hour

// addressTokenPayload: vencimiento, latitud y longitud, 8 bytes cada uno.
const addressTokenPayload = 24

// AddressTokens sella el punto encontrado. El token va cifrado (no se puede leer
// ni fabricar fuera del servidor) y atado al negocio y al texto buscado: no sirve
// en otro negocio ni con otra dirección.
type AddressTokens struct {
	aead  cipher.AEAD
	clock clock.Clock
}

// NewAddressTokens deriva de secret una clave propia para estos tokens.
func NewAddressTokens(secret []byte, clk clock.Clock) (*AddressTokens, error) {
	if len(secret) == 0 {
		return nil, errors.New("publicbooking: falta el secreto de los tokens de dirección")
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("nava-agenda/nexos-home-address/v1"))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, fmt.Errorf("publicbooking: cifrador de tokens de dirección: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("publicbooking: modo de tokens de dirección: %w", err)
	}
	return &AddressTokens{aead: aead, clock: clk}, nil
}

// Seal devuelve el token de point para address en ese negocio y su vencimiento.
func (t *AddressTokens) Seal(businessID, address string, point AddressPoint) (string, time.Time, error) {
	expiresAt := t.clock.Now().Add(addressTokenValidity).UTC().Truncate(time.Second)
	payload := make([]byte, addressTokenPayload)
	binary.BigEndian.PutUint64(payload[0:], uint64(expiresAt.Unix()))
	binary.BigEndian.PutUint64(payload[8:], math.Float64bits(point.Latitude))
	binary.BigEndian.PutUint64(payload[16:], math.Float64bits(point.Longitude))

	nonce := make([]byte, t.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", time.Time{}, fmt.Errorf("publicbooking: azar para el token de dirección: %w", err)
	}
	sealed := t.aead.Seal(nonce, nonce, payload, addressBinding(businessID, address))
	return base64.RawURLEncoding.EncodeToString(sealed), expiresAt, nil
}

// Open devuelve el punto sellado si el token es de ese negocio y esa dirección y
// sigue vigente.
func (t *AddressTokens) Open(businessID, address, token string) (AddressPoint, error) {
	sealed, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(sealed) < t.aead.NonceSize() {
		return AddressPoint{}, errAddressTokenInvalid()
	}
	nonce, ciphertext := sealed[:t.aead.NonceSize()], sealed[t.aead.NonceSize():]
	payload, err := t.aead.Open(nil, nonce, ciphertext, addressBinding(businessID, address))
	if err != nil || len(payload) != addressTokenPayload {
		return AddressPoint{}, errAddressTokenInvalid()
	}
	if t.clock.Now().Unix() >= int64(binary.BigEndian.Uint64(payload[0:])) {
		return AddressPoint{}, errAddressTokenExpired()
	}
	return AddressPoint{
		Latitude:  math.Float64frombits(binary.BigEndian.Uint64(payload[8:])),
		Longitude: math.Float64frombits(binary.BigEndian.Uint64(payload[16:])),
	}, nil
}

func addressBinding(businessID, address string) []byte {
	return []byte(businessID + "\x00" + collapseSpaces(address))
}

func collapseSpaces(s string) string { return strings.Join(strings.Fields(s), " ") }

// Límite de búsquedas por negocio: cada una cuesta una consulta al proveedor.
const (
	addressLookupsPerMinute = 10
	addressLookupsPerDay    = 200
)

// lookupLimiter cuenta las búsquedas de cada negocio en memoria del proceso: se
// reinicia con él y cada instancia cuenta las suyas.
type lookupLimiter struct {
	mu    sync.Mutex
	clock clock.Clock
	seen  map[string][]time.Time
}

// allow registra una búsqueda; si no cabe, devuelve los segundos a esperar.
func (l *lookupLimiter) allow(businessID string) (retryAfterSeconds int, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock.Now()
	kept := l.seen[businessID][:0]
	for _, at := range l.seen[businessID] {
		if now.Sub(at) < 24*time.Hour {
			kept = append(kept, at)
		}
	}
	l.seen[businessID] = kept

	lastMinute := 0
	for _, at := range kept {
		if now.Sub(at) < time.Minute {
			lastMinute++
		}
	}
	var free time.Time
	switch {
	case len(kept) >= addressLookupsPerDay:
		free = kept[len(kept)-addressLookupsPerDay].Add(24 * time.Hour)
	case lastMinute >= addressLookupsPerMinute:
		free = kept[len(kept)-addressLookupsPerMinute].Add(time.Minute)
	default:
		l.seen[businessID] = append(kept, now)
		return 0, true
	}
	return max(1, int(math.Ceil(free.Sub(now).Seconds()))), false
}

// HomeAddressLookup es lo que Nexos recibe de una búsqueda. No lleva
// coordenadas: viajan solo dentro del token.
type HomeAddressLookup struct {
	Formatted string
	City      string
	Token     string
	ExpiresAt time.Time
	// PlateDiffers avisa que la placa encontrada no es la que pidió el cliente.
	PlateDiffers bool
}

// HomeAddressService busca direcciones a domicilio para un negocio.
type HomeAddressService struct {
	profiles  Repository
	companies AvailabilityRepository
	finder    HomeAddressFinder
	tokens    *AddressTokens
	limiter   *lookupLimiter
}

// NewHomeAddressService construye el caso de uso. finder nil (sin clave en un
// ambiente real) responde que la búsqueda no está disponible.
func NewHomeAddressService(profiles Repository, companies AvailabilityRepository, finder HomeAddressFinder, tokens *AddressTokens, clk clock.Clock) *HomeAddressService {
	return &HomeAddressService{
		profiles:  profiles,
		companies: companies,
		finder:    finder,
		tokens:    tokens,
		limiter:   &lookupLimiter{clock: clk, seen: map[string][]time.Time{}},
	}
}

// Lookup busca address para el negocio de slug.
func (s *HomeAddressService) Lookup(ctx context.Context, slug, address string) (HomeAddressLookup, error) {
	slug = strings.TrimSpace(slug)
	if slug == "" || len(slug) > MaxSlugLength {
		return HomeAddressLookup{}, errBusinessNotPublic()
	}
	profile, found, err := s.profiles.ResolveBySlug(ctx, slug)
	if err != nil {
		return HomeAddressLookup{}, apperr.Internal(fmt.Errorf("publicbooking: resolver perfil para buscar dirección: %w", err))
	}
	if !found {
		return HomeAddressLookup{}, errBusinessNotPublic()
	}
	if !profile.OffersHomeService {
		return HomeAddressLookup{}, errNexosHomeNotOffered()
	}
	businessID, found, err := s.companies.ResolveBusinessID(ctx, slug)
	if err != nil {
		return HomeAddressLookup{}, apperr.Internal(fmt.Errorf("publicbooking: resolver negocio para buscar dirección: %w", err))
	}
	if !found {
		return HomeAddressLookup{}, errBusinessNotPublic()
	}

	address = collapseSpaces(address)
	if address == "" || utf8.RuneCountInString(address) > HomeServiceMaxAddressLength {
		return HomeAddressLookup{}, apperr.Validation("la dirección debe tener entre 1 y 200 caracteres")
	}
	// Antes de buscar: una placa incompleta no gasta una consulta ni el tope.
	if missing := missingPlateParts(address); len(missing) > 0 {
		return HomeAddressLookup{}, errAddressIncomplete(missing)
	}
	if s.finder == nil {
		return HomeAddressLookup{}, errAddressLookupUnavailable()
	}
	if retryAfter, ok := s.limiter.allow(businessID); !ok {
		return HomeAddressLookup{}, apperr.RateLimited("demasiadas búsquedas de dirección; espera antes de intentarlo otra vez", retryAfter)
	}

	var near *AddressPoint
	if profile.Location != nil {
		near = &AddressPoint{Latitude: profile.Location.Latitude, Longitude: profile.Location.Longitude}
	}
	place, err := s.finder.FindHomeAddress(ctx, address, near)
	switch {
	case errors.Is(err, ErrHomeAddressNotFound):
		return HomeAddressLookup{}, errAddressNotFound()
	case errors.Is(err, ErrHomeAddressLookupUnavailable):
		return HomeAddressLookup{}, errAddressLookupUnavailable()
	case err != nil:
		return HomeAddressLookup{}, apperr.Internal(fmt.Errorf("publicbooking: buscar dirección: %w", err))
	}

	if len(missingPlateParts(place.Formatted)) > 0 {
		return HomeAddressLookup{}, errAddressIncomplete(nil)
	}

	token, expiresAt, err := s.tokens.Seal(businessID, address, place.Point)
	if err != nil {
		return HomeAddressLookup{}, apperr.Internal(err)
	}
	return HomeAddressLookup{Formatted: place.Formatted, City: place.City, Token: token, ExpiresAt: expiresAt,
		PlateDiffers: plateDiffers(address, place.Formatted)}, nil
}

// NexosHomeRequest es el domicilio de una cita de Nexos: la dirección que escribió
// el cliente y la prueba del punto, que es exactamente una de dos.
type NexosHomeRequest struct {
	Address string
	// Token es el de la búsqueda previa (HomeAddressService.Lookup).
	Token string
	// Shared es la ubicación que el cliente compartió por WhatsApp.
	Shared *AddressPoint
}

// Caja que contiene Colombia, para descartar una ubicación compartida sin sentido.
const (
	colombiaMinLat, colombiaMaxLat = -4.3, 13.5
	colombiaMinLng, colombiaMaxLng = -82.0, -66.8
)

// sharedLocationText es la dirección cuando el cliente solo compartió su ubicación.
const sharedLocationText = "Ubicación compartida por WhatsApp"

// resolveNexosHome convierte la petición en el domicilio que se guarda.
func (s *ConfirmationService) resolveNexosHome(businessID string, nexos *NexosRequest) (HomeService, error) {
	home := nexos.Home
	if (home.Token == "") == (home.Shared == nil) {
		return HomeService{}, apperr.Validation("homeService lleva addressToken o sharedLocation, uno de los dos")
	}
	var point AddressPoint
	address := home.Address
	if home.Shared != nil {
		// Sin texto del cliente se guarda el aviso, como hace el mapa de la web (DEC-138).
		if strings.TrimSpace(address) == "" {
			address = sharedLocationText
		}
		// Compartir ubicación solo existe en el canal que verifica el teléfono.
		if !nexos.PhoneVerified {
			return HomeService{}, apperr.Validation("sharedLocation solo se acepta con customer.phoneVerified")
		}
		point = *home.Shared
		if point.Latitude < colombiaMinLat || point.Latitude > colombiaMaxLat ||
			point.Longitude < colombiaMinLng || point.Longitude > colombiaMaxLng {
			return HomeService{}, apperr.Validation("la ubicación compartida no está en Colombia")
		}
	} else {
		if s.addressTokens == nil {
			return HomeService{}, apperr.Internal(errors.New("publicbooking: tokens de dirección sin configurar"))
		}
		opened, err := s.addressTokens.Open(businessID, address, home.Token)
		if err != nil {
			return HomeService{}, err
		}
		point = opened
	}
	return NormalizeHomeService(HomeServiceInput{Address: address, Latitude: point.Latitude, Longitude: point.Longitude})
}
