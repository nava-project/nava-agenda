package postgres

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"

	"nava-agenda/internal/modules/appointmentnotice"
	"nava-agenda/internal/platform/database"
)

// ProfessionalWorkerRepository implementa appointmentnotice.ProfessionalStore contra las
// funciones SECURITY DEFINER concedidas solo a agenda_worker (DEC-040).
type ProfessionalWorkerRepository struct {
	db *database.DB
}

// NewProfessionalWorkerRepository construye el repositorio del worker.
func NewProfessionalWorkerRepository(db *database.DB) *ProfessionalWorkerRepository {
	return &ProfessionalWorkerRepository{db: db}
}

var _ appointmentnotice.ProfessionalStore = (*ProfessionalWorkerRepository)(nil)

// Claim implementa appointmentnotice.ProfessionalStore.
func (r *ProfessionalWorkerRepository) Claim(ctx context.Context, limit, leaseSeconds, maxAttempts int, now time.Time) ([]appointmentnotice.ProfessionalNotice, error) {
	var notices []appointmentnotice.ProfessionalNotice
	err := r.db.CallSecurityDefinerRows(ctx,
		`SELECT notice_id::text, claim_token::text, attempts FROM professional_notice_claim($1, $2, $3, $4)`,
		[]any{limit, leaseSeconds, maxAttempts, now},
		func(rows pgx.Rows) error {
			for rows.Next() {
				var n appointmentnotice.ProfessionalNotice
				if err := rows.Scan(&n.ID, &n.ClaimToken, &n.Attempts); err != nil {
					return err
				}
				notices = append(notices, n)
			}
			return nil
		})
	if err != nil {
		return nil, fmt.Errorf("appointmentnotice/postgres: claim professional notices: %w", err)
	}
	return notices, nil
}

// Context implementa appointmentnotice.ProfessionalStore.
func (r *ProfessionalWorkerRepository) Context(ctx context.Context, noticeID, claimToken string) (appointmentnotice.ProfessionalContext, bool, error) {
	var (
		c           appointmentnotice.ProfessionalContext
		localDate   *time.Time
		status      *string
		startsAt    *time.Time
		attendee    *string
		service     *string
		email       *string
		slug        *string
		logoVersion *time.Time
		tplSubject  *string
		tplBody     *string
		lead        int16
	)
	found := false
	err := r.db.CallSecurityDefinerRow(ctx,
		`SELECT kind, state_at, local_date, appointment_status, starts_at, attendee_name, service_name,
		        professional_name, recipient_email, business_name, business_timezone, brand_accent,
		        public_slug, logo_updated_at, enabled, lead_minutes, template_subject, template_body
		   FROM professional_notice_context($1::uuid, $2::uuid)`,
		[]any{noticeID, claimToken},
		func(row pgx.Row) error {
			err := row.Scan(&c.Kind, &c.StateAt, &localDate, &status, &startsAt, &attendee, &service,
				&c.ProfessionalName, &email, &c.BusinessName, &c.Timezone, &c.BrandAccent,
				&slug, &logoVersion, &c.Enabled, &lead, &tplSubject, &tplBody)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // la reclamación ya no es vigente
			}
			if err != nil {
				return err
			}
			found = true
			return nil
		})
	if err != nil {
		return appointmentnotice.ProfessionalContext{}, false, fmt.Errorf("appointmentnotice/postgres: professional notice context: %w", err)
	}
	if !found {
		return appointmentnotice.ProfessionalContext{}, false, nil
	}
	c.LeadMinutes = int(lead)
	if localDate != nil {
		c.LocalDate = *localDate
	}
	c.AppointmentStatus = deref(status)
	if startsAt != nil {
		c.StartsAt = *startsAt
	}
	c.AttendeeName, c.ServiceName, c.RecipientEmail = deref(attendee), deref(service), deref(email)
	c.TemplateSubject, c.TemplateBody = deref(tplSubject), deref(tplBody)
	if slug != nil && logoVersion != nil {
		c.LogoPath = "/api/v1/public/businesses/" + *slug + "/logo?v=" + url.QueryEscape(logoVersion.UTC().Format(time.RFC3339Nano))
	}
	return c, true, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// DigestItems implementa appointmentnotice.ProfessionalStore.
func (r *ProfessionalWorkerRepository) DigestItems(ctx context.Context, noticeID, claimToken string) ([]appointmentnotice.DigestItem, error) {
	var items []appointmentnotice.DigestItem
	err := r.db.CallSecurityDefinerRows(ctx,
		`SELECT starts_at, ends_at, service_name, attendee_name FROM professional_notice_digest_items($1::uuid, $2::uuid)`,
		[]any{noticeID, claimToken},
		func(rows pgx.Rows) error {
			for rows.Next() {
				var it appointmentnotice.DigestItem
				if err := rows.Scan(&it.StartsAt, &it.EndsAt, &it.ServiceName, &it.AttendeeName); err != nil {
					return err
				}
				items = append(items, it)
			}
			return nil
		})
	if err != nil {
		return nil, fmt.Errorf("appointmentnotice/postgres: professional digest items: %w", err)
	}
	return items, nil
}

// Finish implementa appointmentnotice.ProfessionalStore.
func (r *ProfessionalWorkerRepository) Finish(ctx context.Context, in appointmentnotice.ProfessionalFinishInput) (bool, error) {
	var ok bool
	err := r.db.CallSecurityDefinerRow(ctx,
		`SELECT professional_notice_finish($1::uuid, $2::uuid, $3, NULLIF($4, ''), NULLIF($5, 0), $6, $7)`,
		[]any{in.NoticeID, in.ClaimToken, in.Outcome, in.Code, in.RetrySeconds, in.MaxAttempts, in.Now},
		func(row pgx.Row) error { return row.Scan(&ok) })
	if err != nil {
		return false, fmt.Errorf("appointmentnotice/postgres: finish professional notice: %w", err)
	}
	return ok, nil
}

// Delivery implementa appointmentnotice.ProfessionalStore.
func (r *ProfessionalWorkerRepository) Delivery(ctx context.Context, noticeID, claimToken string) (appointmentnotice.ProfessionalDelivery, bool, error) {
	var (
		d     appointmentnotice.ProfessionalDelivery
		phone *string
	)
	found := false
	err := r.db.CallSecurityDefinerRow(ctx,
		`SELECT channel, recipient_phone, email_sent, whatsapp_sent
		   FROM professional_notice_delivery($1::uuid, $2::uuid)`,
		[]any{noticeID, claimToken},
		func(row pgx.Row) error {
			err := row.Scan(&d.Channel, &phone, &d.EmailSent, &d.WhatsAppSent)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // la reclamación ya no es vigente
			}
			if err != nil {
				return err
			}
			found = true
			return nil
		})
	if err != nil {
		return appointmentnotice.ProfessionalDelivery{}, false, fmt.Errorf("appointmentnotice/postgres: professional notice delivery: %w", err)
	}
	d.RecipientPhone = deref(phone)
	return d, found, nil
}

// ChannelSent implementa appointmentnotice.ProfessionalStore.
func (r *ProfessionalWorkerRepository) ChannelSent(ctx context.Context, noticeID, claimToken, channel string) error {
	err := r.db.CallSecurityDefinerRow(ctx,
		`SELECT professional_notice_channel_sent($1::uuid, $2::uuid, $3)`,
		[]any{noticeID, claimToken, channel},
		func(row pgx.Row) error { var ok bool; return row.Scan(&ok) })
	if err != nil {
		return fmt.Errorf("appointmentnotice/postgres: professional notice channel sent: %w", err)
	}
	return nil
}
