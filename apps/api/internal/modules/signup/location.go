package signup

import (
	"context"
	"errors"
	"math"
	"strings"
	"unicode/utf8"

	"nava-agenda/internal/platform/apperr"
)

// MaxAddressLength es el largo máximo de la dirección, igual que business_address_ck: el servicio no
// inventa un límite más laxo que la base (mismo valor que shops.MaxAddressLength).
const MaxAddressLength = 200

// Point es un punto geográfico en grados decimales.
type Point struct {
	Latitude  float64
	Longitude float64
}

var (
	// ErrAddressUnresolvable: la dirección no se pudo ubicar con precisión suficiente.
	ErrAddressUnresolvable = errors.New("signup: la dirección no se pudo geocodificar")
	// ErrGeocoderUnavailable: la consulta falló por una causa ajena a la dirección (credencial, cuota, red).
	ErrGeocoderUnavailable = errors.New("signup: el geocodificador no está disponible")
)

// Geocoder resuelve una dirección en texto a un punto. Lo implementa un adaptador sobre el de shops
// (cmd/api) para no importar un módulo desde otro. Se llama una sola vez, al pedir el código.
type Geocoder interface {
	Geocode(ctx context.Context, address string) (Point, error)
}

// Location es lo que el independiente dice de su lugar de atención (DEC-202). Solo la lleva una cuenta
// de tipo independiente; en la de empresa es nil y el negocio nace como antes.
type Location struct {
	// HasPlace: tiene un lugar donde atiende que quiere mostrar. Es la respuesta Sí/No.
	HasPlace bool
	// Address y Point solo existen con HasPlace; Point puede faltar si la dirección no se ubicó.
	Address *string
	Point   *Point
	// OffersHomeService es el interruptor de domicilio (DEC-131), independiente del lugar.
	OffersHomeService bool
}

// locationFor valida y completa la ubicación pedida según el tipo de cuenta. Con una dirección sin
// punto la geocodifica (una vez); con un punto ya resuelto —una sugerencia elegida, un pin movido o
// el que devolvió el envío del código— no consulta nada. Devuelve el punto para que el cliente lo
// conserve y no se geocodifique otra vez al verificar.
func (s *Service) locationFor(ctx context.Context, accountType string, req Request) (*Location, error) {
	if accountType != AccountIndependiente {
		if req.HasPhysicalLocation != nil || strings.TrimSpace(req.Address) != "" ||
			req.Latitude != nil || req.Longitude != nil || req.OffersHomeService {
			return nil, apperr.Validation("la ubicación solo se pide a quien trabaja por su cuenta")
		}
		return nil, nil
	}
	if req.HasPhysicalLocation == nil {
		return nil, apperr.Validation("elige si tienes un lugar donde atiendes que quieras mostrar")
	}
	loc := &Location{HasPlace: *req.HasPhysicalLocation, OffersHomeService: req.OffersHomeService}
	if !loc.HasPlace {
		// Sin lugar no se guarda dirección ni punto aunque el formulario los conserve escritos.
		return loc, nil
	}

	address := strings.Join(strings.Fields(req.Address), " ")
	switch {
	case address == "":
		return nil, apperr.Validation("escribe la dirección de tu lugar de atención")
	case utf8.RuneCountInString(address) > MaxAddressLength:
		return nil, apperr.Validation("la dirección no puede superar 200 caracteres")
	case (req.Latitude == nil) != (req.Longitude == nil):
		return nil, apperr.Validation("latitude y longitude se envían juntas o ninguna")
	}
	loc.Address = &address

	if req.Latitude != nil {
		lat, lng := *req.Latitude, *req.Longitude
		if math.IsNaN(lat) || math.IsNaN(lng) || math.Abs(lat) > 90 || math.Abs(lng) > 180 {
			return nil, apperr.Validation("latitude debe estar entre -90 y 90 y longitude entre -180 y 180")
		}
		loc.Point = &Point{Latitude: lat, Longitude: lng}
		return loc, nil
	}

	if s.d.Geocoder == nil {
		return nil, errGeocoderUnavailable()
	}
	point, err := s.d.Geocoder.Geocode(ctx, address)
	switch {
	case err == nil:
		loc.Point = &point
		return loc, nil
	case errors.Is(err, ErrAddressUnresolvable):
		return nil, apperr.Validation("no pudimos ubicar esa dirección en el mapa; escríbela completa (calle, número y ciudad)")
	case errors.Is(err, ErrGeocoderUnavailable):
		return nil, errGeocoderUnavailable()
	default:
		return nil, apperr.Internal(err)
	}
}

func errGeocoderUnavailable() error {
	return apperr.Validation("no pudimos verificar la dirección en este momento; inténtalo de nuevo en unos minutos")
}
