package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"nava-agenda/internal/modules/shops"
	"nava-agenda/internal/platform/database"
)

// LogoRepository implementa shops.LogoRepository sobre business_logo
// (20261204120000_create_business_logo.sql, DEC-195). Todo va dentro de una transacción
// tenant-aware: RLS ya limita la fila al negocio vigente y el filtro por business_id es
// defensa en profundidad.
type LogoRepository struct {
	db *database.DB
}

// NewLogoRepository construye el repositorio del logo.
func NewLogoRepository(db *database.DB) *LogoRepository { return &LogoRepository{db: db} }

var _ shops.LogoRepository = (*LogoRepository)(nil)

// Put hace upsert del logo; el trigger renueva updated_at, que es la versión pública.
func (r *LogoRepository) Put(ctx context.Context, businessID string, logo shops.Logo) (time.Time, error) {
	var updatedAt time.Time
	err := r.db.InTenantTx(ctx, database.BusinessID(businessID), func(ctx context.Context, q database.Queries) error {
		return q.QueryRow(ctx,
			`INSERT INTO business_logo (business_id, content_type, image)
			 VALUES ($1, $2, $3)
			 ON CONFLICT (business_id)
			 DO UPDATE SET content_type = EXCLUDED.content_type, image = EXCLUDED.image
			 RETURNING updated_at`,
			businessID, logo.ContentType, logo.Data,
		).Scan(&updatedAt)
	})
	if err != nil {
		return time.Time{}, fmt.Errorf("shops/postgres: put business logo: %w", err)
	}
	return updatedAt, nil
}

// Get lee el logo del negocio vigente.
func (r *LogoRepository) Get(ctx context.Context, businessID string) (shops.StoredLogo, bool, error) {
	var (
		logo  shops.StoredLogo
		found bool
	)
	err := r.db.InTenantTx(ctx, database.BusinessID(businessID), func(ctx context.Context, q database.Queries) error {
		err := q.QueryRow(ctx,
			`SELECT content_type, image, updated_at FROM business_logo WHERE business_id = $1`,
			businessID,
		).Scan(&logo.ContentType, &logo.Data, &logo.UpdatedAt)
		switch {
		case err == nil:
			found = true
		case errors.Is(err, pgx.ErrNoRows):
		default:
			return err
		}
		return nil
	})
	if err != nil {
		return shops.StoredLogo{}, false, fmt.Errorf("shops/postgres: get business logo: %w", err)
	}
	return logo, found, nil
}

// Delete quita el logo; sin fila no hace nada.
func (r *LogoRepository) Delete(ctx context.Context, businessID string) error {
	err := r.db.InTenantTx(ctx, database.BusinessID(businessID), func(ctx context.Context, q database.Queries) error {
		_, err := q.Exec(ctx, `DELETE FROM business_logo WHERE business_id = $1`, businessID)
		return err
	})
	if err != nil {
		return fmt.Errorf("shops/postgres: delete business logo: %w", err)
	}
	return nil
}
