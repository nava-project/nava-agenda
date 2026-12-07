// Package postgres lee nexos_business_link con el rol de la API, dentro de la
// transacción del negocio: RLS solo deja ver la fila de ese negocio.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"nava-agenda/internal/platform/database"
)

// LinkRepository implementa nexosaccess.LinkRepository.
type LinkRepository struct {
	db *database.DB
}

// NewLinkRepository construye el repositorio.
func NewLinkRepository(db *database.DB) *LinkRepository { return &LinkRepository{db: db} }

// IsEnabled dice si el negocio tiene una fila habilitada.
func (r *LinkRepository) IsEnabled(ctx context.Context, businessID string) (bool, error) {
	shop, err := database.ValidBusinessID(businessID)
	if err != nil {
		return false, fmt.Errorf("nexosaccess/postgres: %w", err)
	}
	var enabled bool
	err = r.db.InTenantTx(ctx, shop, func(ctx context.Context, q database.Queries) error {
		return q.QueryRow(ctx,
			`SELECT enabled FROM nexos_business_link WHERE business_id = $1`, businessID,
		).Scan(&enabled)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("nexosaccess/postgres: leer vínculo: %w", err)
	}
	return enabled, nil
}
