package nexosaccess

import (
	"context"
	"fmt"
)

// BusinessResolver resuelve el slug público de un negocio a su identificador
// interno. Lo implementa el arranque con el mismo resolutor de la reserva pública.
type BusinessResolver interface {
	ResolveBusinessID(ctx context.Context, slug string) (businessID string, found bool, err error)
}

// LinkRepository dice si un negocio tiene a Nava Nexos habilitado.
type LinkRepository interface {
	IsEnabled(ctx context.Context, businessID string) (bool, error)
}

// Gate autoriza a Nexos para un negocio concreto. Un único secreto de servicio no
// basta: sin una fila habilitada en nexos_business_link el negocio es, para Nexos,
// uno que no existe.
type Gate struct {
	resolver BusinessResolver
	links    LinkRepository
}

// NewGate construye la puerta a partir de sus dos puertos.
func NewGate(resolver BusinessResolver, links LinkRepository) *Gate {
	return &Gate{resolver: resolver, links: links}
}

// Allowed responde si Nexos puede crear citas en el negocio de ese slug. Un slug
// desconocido, un negocio sin vínculo y uno con el vínculo apagado dan la misma
// respuesta (false), para que no se pueda averiguar cuáles negocios existen.
func (g *Gate) Allowed(ctx context.Context, slug string) (bool, error) {
	businessID, found, err := g.resolver.ResolveBusinessID(ctx, slug)
	if err != nil {
		return false, fmt.Errorf("nexosaccess: resolver negocio: %w", err)
	}
	if !found {
		return false, nil
	}
	enabled, err := g.links.IsEnabled(ctx, businessID)
	if err != nil {
		return false, fmt.Errorf("nexosaccess: leer vínculo de Nexos: %w", err)
	}
	return enabled, nil
}
