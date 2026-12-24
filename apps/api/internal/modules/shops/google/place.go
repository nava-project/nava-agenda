package google

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"

	"nava-agenda/internal/modules/shops"
)

// Place es una dirección encontrada, con su ciudad.
type Place struct {
	Formatted string
	City      string
	Point     shops.Coordinates
}

// placeBiasDegrees es la mitad del lado de la zona a la que se inclina la
// búsqueda (unos 30 km). Es un sesgo, no un filtro.
const placeBiasDegrees = 0.27

type placeResponse struct {
	Status  string `json:"status"`
	Results []struct {
		PartialMatch     bool   `json:"partial_match"`
		FormattedAddress string `json:"formatted_address"`
		Components       []struct {
			LongName string   `json:"long_name"`
			Types    []string `json:"types"`
		} `json:"address_components"`
		Geometry struct {
			Location struct {
				Lat float64 `json:"lat"`
				Lng float64 `json:"lng"`
			} `json:"location"`
			LocationType string `json:"location_type"`
		} `json:"geometry"`
	} `json:"results"`
}

// FindPlace busca en Colombia la dirección de un domicilio (#915), con sesgo
// hacia near. A diferencia de Geocode (ubicación del negocio), además exige un
// único resultado: con varios no se sabe cuál es la casa del cliente. La
// dirección y la clave nunca se registran.
func (g *Geocoder) FindPlace(ctx context.Context, address string, near *shops.Coordinates) (Place, error) {
	if g.apiKey == "" {
		g.logger.Warn("shops.place.sin_clave")
		return Place{}, shops.ErrGeocoderUnavailable
	}
	query := url.Values{}
	query.Set("address", address)
	query.Set("components", "country:CO")
	query.Set("language", "es")
	if near != nil {
		query.Set("bounds", fmt.Sprintf("%f,%f|%f,%f",
			near.Latitude-placeBiasDegrees, near.Longitude-placeBiasDegrees,
			near.Latitude+placeBiasDegrees, near.Longitude+placeBiasDegrees))
	}
	query.Set("key", g.apiKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.url+"?"+query.Encode(), nil)
	if err != nil {
		return Place{}, shops.ErrGeocoderUnavailable
	}
	resp, err := g.http.Do(req)
	if err != nil {
		g.logger.Warn("shops.place.red", "error_kind", classifyTransportError(err))
		return Place{}, shops.ErrGeocoderUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		g.logger.Warn("shops.place.http", "status", resp.StatusCode)
		return Place{}, shops.ErrGeocoderUnavailable
	}
	var body placeResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&body); err != nil {
		g.logger.Warn("shops.place.cuerpo_invalido")
		return Place{}, shops.ErrGeocoderUnavailable
	}
	switch body.Status {
	case "OK":
	case "ZERO_RESULTS":
		return Place{}, shops.ErrAddressUnresolvable
	default:
		g.logger.Warn("shops.place.estado", "status", body.Status)
		return Place{}, shops.ErrGeocoderUnavailable
	}
	if len(body.Results) != 1 {
		return Place{}, shops.ErrAddressUnresolvable
	}
	best := body.Results[0]
	if best.PartialMatch || best.Geometry.LocationType == "APPROXIMATE" {
		return Place{}, shops.ErrAddressUnresolvable
	}
	city := ""
	for _, wanted := range []string{"locality", "administrative_area_level_2", "administrative_area_level_1"} {
		for _, part := range best.Components {
			if city == "" && slices.Contains(part.Types, wanted) {
				city = part.LongName
			}
		}
	}
	return Place{
		Formatted: best.FormattedAddress,
		City:      city,
		Point:     shops.Coordinates{Latitude: best.Geometry.Location.Lat, Longitude: best.Geometry.Location.Lng},
	}, nil
}

// FindPlace del proveedor simulado (local y test sin clave): mismas reglas que su
// Geocode, siempre en Bogotá.
func (s Simulated) FindPlace(ctx context.Context, address string, _ *shops.Coordinates) (Place, error) {
	point, err := s.Geocode(ctx, address)
	if err != nil {
		return Place{}, err
	}
	return Place{Formatted: address + ", Bogotá, Colombia", City: "Bogotá", Point: point}, nil
}
