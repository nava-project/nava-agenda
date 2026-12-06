// Package postgres implementa signup.Repository contra las funciones SECURITY DEFINER de
// `signup_invite_*` y `signup_challenge_*` (DEC-199, DEC-201). Ninguna toca un tenant: el negocio
// aún no existe.
package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"nava-agenda/internal/modules/signup"
	"nava-agenda/internal/platform/database"
)

// Repository usa la conexión de la API (agenda_app): solo puede consultar, pedir códigos y consumir.
type Repository struct{ db *database.DB }

// New construye el repositorio.
func New(db *database.DB) *Repository { return &Repository{db: db} }

var _ signup.Repository = (*Repository)(nil)

// AccountType implementa signup.Repository.
func (r *Repository) AccountType(ctx context.Context, tokenHash string) (string, bool, error) {
	var t *string
	err := r.db.CallSecurityDefinerRow(ctx, `SELECT signup_invite_account_type($1)`, []any{tokenHash},
		func(row pgx.Row) error { return row.Scan(&t) })
	if err != nil {
		return "", false, fmt.Errorf("signup/postgres: account type: %w", err)
	}
	if t == nil {
		return "", false, nil
	}
	return *t, true, nil
}

// EmailTaken implementa signup.Repository.
func (r *Repository) EmailTaken(ctx context.Context, email string) (bool, error) {
	var taken bool
	err := r.db.CallSecurityDefinerRow(ctx, `SELECT signup_email_taken($1)`, []any{email},
		func(row pgx.Row) error { return row.Scan(&taken) })
	if err != nil {
		return false, fmt.Errorf("signup/postgres: email taken: %w", err)
	}
	return taken, nil
}

// RequestCode implementa signup.Repository.
func (r *Repository) RequestCode(ctx context.Context, in signup.CodeRequestInput) (signup.CodeOutcome, error) {
	var out signup.CodeOutcome
	err := r.db.CallSecurityDefinerRow(ctx,
		`SELECT outcome, retry_after FROM signup_challenge_request($1, $2, $3, $4, $5, $6, $7, $8)`,
		[]any{in.TokenHash, in.Channel, in.ContactHash, in.CodeHash, signup.CodeTTLSeconds,
			signup.CodeResendSeconds, signup.CodeContactLimit, signup.CodeContactWindowSecs},
		func(row pgx.Row) error { return row.Scan(&out.Result, &out.RetryAfterSeconds) })
	if err != nil {
		return signup.CodeOutcome{}, fmt.Errorf("signup/postgres: request code: %w", err)
	}
	return out, nil
}

// Redeem implementa signup.Repository.
func (r *Repository) Redeem(ctx context.Context, in signup.RedeemInput) (signup.Outcome, error) {
	var outcome string
	// Un logo ausente viaja como NULL, no como bytes vacíos.
	var logo, logoType any
	if len(in.Logo) > 0 {
		logo, logoType = in.Logo, in.LogoType
	}
	// La ubicación solo la lleva el independiente (DEC-202); con otra cuenta viaja como NULL y el
	// negocio nace como antes. Sin lugar tampoco hay dirección ni punto.
	var hasPlace, address, latitude, longitude any
	homeService := false
	if loc := in.Location; loc != nil {
		hasPlace, homeService = loc.HasPlace, loc.OffersHomeService
		if loc.HasPlace && loc.Address != nil {
			address = *loc.Address
			if loc.Point != nil {
				latitude, longitude = loc.Point.Latitude, loc.Point.Longitude
			}
		}
	}
	err := r.db.CallSecurityDefinerRow(ctx,
		`SELECT signup_invite_redeem($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16::numeric, $17::numeric, $18)`,
		[]any{in.TokenHash, in.Email, in.Phone, in.FullName, in.PasswordHash, in.BusinessName,
			in.BrandAccent, logoType, logo, in.Channel, in.ContactHash, in.CodeHash, signup.CodeMaxAttempts,
			hasPlace, address, latitude, longitude, homeService},
		func(row pgx.Row) error { return row.Scan(&outcome) })
	if err != nil {
		return "", fmt.Errorf("signup/postgres: redeem: %w", err)
	}
	return signup.Outcome(outcome), nil
}

// InviteRepository usa la conexión del worker (agenda_worker): solo puede crear invitaciones y
// purgar retos vencidos.
type InviteRepository struct{ db *database.DB }

// NewInviteRepository construye el repositorio del comando interno y del mantenimiento.
func NewInviteRepository(db *database.DB) *InviteRepository { return &InviteRepository{db: db} }

// Create guarda la invitación (solo el hash) con su tipo y devuelve cuándo vence.
func (r *InviteRepository) Create(ctx context.Context, tokenHash string, hours int, accountType string) (time.Time, error) {
	var expires time.Time
	err := r.db.CallSecurityDefinerRow(ctx, `SELECT signup_invite_create($1, $2, $3)`, []any{tokenHash, hours, accountType},
		func(row pgx.Row) error { return row.Scan(&expires) })
	if err != nil {
		return time.Time{}, fmt.Errorf("signup/postgres: create invite: %w", err)
	}
	return expires, nil
}

// PurgeExpiredChallenges borra en lote los códigos vencidos hace más de una hora.
func (r *InviteRepository) PurgeExpiredChallenges(ctx context.Context, limit int) (int, error) {
	var n int
	err := r.db.CallSecurityDefinerRow(ctx, `SELECT signup_challenge_purge_expired($1)`, []any{limit},
		func(row pgx.Row) error { return row.Scan(&n) })
	if err != nil {
		return 0, fmt.Errorf("signup/postgres: purge challenges: %w", err)
	}
	return n, nil
}
