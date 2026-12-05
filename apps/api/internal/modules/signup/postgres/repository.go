// Package postgres implementa signup.Repository contra las funciones SECURITY DEFINER de
// `signup_invite_*` (DEC-199). Ninguna toca un tenant: el negocio aún no existe.
package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"nava-agenda/internal/modules/signup"
	"nava-agenda/internal/platform/database"
)

// Repository usa la conexión de la API (agenda_app): solo puede consultar y consumir.
type Repository struct{ db *database.DB }

// New construye el repositorio.
func New(db *database.DB) *Repository { return &Repository{db: db} }

var _ signup.Repository = (*Repository)(nil)

// IsValid implementa signup.Repository.
func (r *Repository) IsValid(ctx context.Context, tokenHash string) (bool, error) {
	var ok bool
	err := r.db.CallSecurityDefinerRow(ctx, `SELECT signup_invite_is_valid($1)`, []any{tokenHash},
		func(row pgx.Row) error { return row.Scan(&ok) })
	if err != nil {
		return false, fmt.Errorf("signup/postgres: is valid: %w", err)
	}
	return ok, nil
}

// Redeem implementa signup.Repository.
func (r *Repository) Redeem(ctx context.Context, in signup.RedeemInput) (signup.Outcome, error) {
	var outcome string
	// Un logo ausente viaja como NULL, no como bytes vacíos.
	var logo, logoType any
	if len(in.Logo) > 0 {
		logo, logoType = in.Logo, in.LogoType
	}
	var company any
	if in.CompanyName != "" {
		company = in.CompanyName
	}
	err := r.db.CallSecurityDefinerRow(ctx,
		`SELECT signup_invite_redeem($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		[]any{in.TokenHash, in.Email, in.Phone, in.FullName, in.PasswordHash, in.BusinessName,
			company, in.BrandAccent, logoType, logo},
		func(row pgx.Row) error { return row.Scan(&outcome) })
	if err != nil {
		return "", fmt.Errorf("signup/postgres: redeem: %w", err)
	}
	return signup.Outcome(outcome), nil
}

// InviteRepository usa la conexión del worker (agenda_worker): solo puede crear invitaciones.
type InviteRepository struct{ db *database.DB }

// NewInviteRepository construye el repositorio del comando interno.
func NewInviteRepository(db *database.DB) *InviteRepository { return &InviteRepository{db: db} }

// Create guarda la invitación (solo el hash) y devuelve cuándo vence.
func (r *InviteRepository) Create(ctx context.Context, tokenHash string, hours int) (time.Time, error) {
	var expires time.Time
	err := r.db.CallSecurityDefinerRow(ctx, `SELECT signup_invite_create($1, $2)`, []any{tokenHash, hours},
		func(row pgx.Row) error { return row.Scan(&expires) })
	if err != nil {
		return time.Time{}, fmt.Errorf("signup/postgres: create invite: %w", err)
	}
	return expires, nil
}
