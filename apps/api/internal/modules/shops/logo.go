package shops

import (
	"bytes"
	"context"
	"fmt"
	"image"
	// Registran los decodificadores que image.DecodeConfig reconoce; solo se lee la
	// cabecera, nunca se decodifican los píxeles.
	_ "image/jpeg"
	_ "image/png"
	"time"

	"nava-agenda/internal/platform/apperr"
)

// Límites del logo del negocio (DEC-195). MaxLogoBytes coincide con
// business_logo_image_size_ck: el servicio no inventa un límite más laxo que la base.
// Un logo no es cuadrado, así que se acota cada lado y no la proporción. SVG y WebP
// quedan fuera a propósito (el SVG puede llevar scripts; el WebP no tiene decodificador
// en la biblioteca estándar).
const (
	MaxLogoBytes = 512 * 1024
	MinLogoSide  = 32
	MaxLogoSide  = 1024
)

// Tipos de contenido admitidos, iguales a business_logo_content_type_ck.
const (
	LogoContentTypeJPEG = "image/jpeg"
	LogoContentTypePNG  = "image/png"
)

// Logo es un logo ya validado, listo para persistirse.
type Logo struct {
	ContentType string
	Data        []byte
}

// StoredLogo es el logo persistido de un negocio. UpdatedAt sirve de versión: la API lo
// expone como `logoUpdatedAt` y como ETag.
type StoredLogo struct {
	ContentType string
	Data        []byte
	UpdatedAt   time.Time
}

// LogoRepository es el puerto de persistencia del logo. El núcleo no importa pgx.
type LogoRepository interface {
	// Put guarda o reemplaza el logo de businessID y devuelve su nueva versión.
	Put(ctx context.Context, businessID string, logo Logo) (updatedAt time.Time, err error)
	// Get lee el logo de businessID; found=false si no tiene.
	Get(ctx context.Context, businessID string) (logo StoredLogo, found bool, err error)
	// Delete quita el logo; es idempotente.
	Delete(ctx context.Context, businessID string) error
}

// ValidateLogo comprueba que data sea de verdad una imagen JPEG o PNG dentro de los
// límites y que coincida con el tipo declarado. El formato se decide por los bytes, nunca
// por la cabecera ni la extensión.
func ValidateLogo(declaredType string, data []byte) (Logo, error) {
	switch {
	case len(data) == 0:
		return Logo{}, apperr.Validation("el logo es obligatorio")
	case len(data) > MaxLogoBytes:
		return Logo{}, apperr.Validation("el logo excede el tamaño máximo de 512 KiB")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Logo{}, errLogoFormat()
	}
	var contentType string
	switch format {
	case "jpeg":
		contentType = LogoContentTypeJPEG
	case "png":
		contentType = LogoContentTypePNG
	default:
		return Logo{}, errLogoFormat()
	}
	if declaredType != contentType {
		return Logo{}, errLogoFormat()
	}
	if cfg.Width < MinLogoSide || cfg.Height < MinLogoSide ||
		cfg.Width > MaxLogoSide || cfg.Height > MaxLogoSide {
		return Logo{}, apperr.Validation("el logo debe medir entre 32 y 1024 píxeles por lado")
	}
	return Logo{ContentType: contentType, Data: data}, nil
}

func errLogoFormat() error {
	return apperr.Validation("el logo debe ser una imagen JPEG o PNG válida")
}

// LogoService es el caso de uso del logo del negocio.
type LogoService struct{ repo LogoRepository }

// NewLogoService construye el servicio.
func NewLogoService(repo LogoRepository) *LogoService { return &LogoService{repo: repo} }

// Set valida y guarda el logo; devuelve su versión (`logoUpdatedAt`).
func (s *LogoService) Set(ctx context.Context, businessID, declaredType string, data []byte) (time.Time, error) {
	if err := ctx.Err(); err != nil {
		return time.Time{}, apperr.Internal(fmt.Errorf("shops: contexto cancelado antes de guardar el logo: %w", err))
	}
	logo, err := ValidateLogo(declaredType, data)
	if err != nil {
		return time.Time{}, err
	}
	updatedAt, err := s.repo.Put(ctx, businessID, logo)
	if err != nil {
		return time.Time{}, apperr.Internal(fmt.Errorf("shops: guardar logo: %w", err))
	}
	return updatedAt, nil
}

// Get lee el logo; un negocio sin logo es NotFound.
func (s *LogoService) Get(ctx context.Context, businessID string) (StoredLogo, error) {
	if err := ctx.Err(); err != nil {
		return StoredLogo{}, apperr.Internal(fmt.Errorf("shops: contexto cancelado antes de leer el logo: %w", err))
	}
	logo, found, err := s.repo.Get(ctx, businessID)
	if err != nil {
		return StoredLogo{}, apperr.Internal(fmt.Errorf("shops: leer logo: %w", err))
	}
	if !found {
		return StoredLogo{}, apperr.NotFound("el negocio no tiene logo")
	}
	return logo, nil
}

// Remove quita el logo; quitar uno inexistente no es un error.
func (s *LogoService) Remove(ctx context.Context, businessID string) error {
	if err := ctx.Err(); err != nil {
		return apperr.Internal(fmt.Errorf("shops: contexto cancelado antes de quitar el logo: %w", err))
	}
	if err := s.repo.Delete(ctx, businessID); err != nil {
		return apperr.Internal(fmt.Errorf("shops: quitar logo: %w", err))
	}
	return nil
}
