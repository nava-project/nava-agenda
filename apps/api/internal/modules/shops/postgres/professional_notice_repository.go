package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"nava-agenda/internal/modules/shops"
	"nava-agenda/internal/platform/database"
	"nava-agenda/internal/platform/noticetext"
)

// ProfessionalNoticeHook regenera los avisos previos pendientes del profesional cuando cambian
// su correo o sus preferencias (DEC-198), dentro de la misma transacción. shops no conoce la
// cola: la raíz de composición inyecta el encolador de appointmentnotice. Si devuelve un
// error, el cambio completo se revierte.
type ProfessionalNoticeHook interface {
	ProfessionalNoticeSettingsChanged(ctx context.Context, q database.Queries, businessID, professionalID string) error
}

// ProfessionalNoticeRepository implementa shops.ProfessionalNoticeRepository sobre
// `professional.notice_email` y `notice_phone`, `professional_notice_setting` y `professional_notice_template`
// (migración 20261205090000_create_professional_notice.sql), en transacciones tenant-aware.
type ProfessionalNoticeRepository struct {
	db   *database.DB
	hook ProfessionalNoticeHook
}

// NewProfessionalNoticeRepository construye el repositorio. hook puede ser nil (pruebas sin
// cola): entonces solo se guardan las preferencias.
func NewProfessionalNoticeRepository(db *database.DB, hook ProfessionalNoticeHook) *ProfessionalNoticeRepository {
	return &ProfessionalNoticeRepository{db: db, hook: hook}
}

var _ shops.ProfessionalNoticeRepository = (*ProfessionalNoticeRepository)(nil)

// Las filas ausentes rinden los valores de fábrica con COALESCE: la misma regla que aplican
// el encolador y el worker.
const professionalNoticeSelect = `
SELECT p.id::text, p.full_name, COALESCE(p.notice_email, ''), COALESCE(p.notice_phone, ''), COALESCE(s.channel, 'email'),
       COALESCE(s.notify_new, true), COALESCE(s.notify_cancelled, true), COALESCE(s.notify_rescheduled, true),
       COALESCE(s.digest_enabled, true), to_char(COALESCE(s.digest_time, time '07:00'), 'HH24:MI'),
       COALESCE(s.lead_enabled, true), COALESCE(s.lead_minutes, 30::smallint)
  FROM professional p
  LEFT JOIN professional_notice_setting s ON s.professional_id = p.id`

func scanProfessionalNotice(row pgx.Row) (shops.ProfessionalNoticeSetting, error) {
	var s shops.ProfessionalNoticeSetting
	var lead int16
	err := row.Scan(&s.ProfessionalID, &s.ProfessionalName, &s.NoticeEmail, &s.NoticePhone, &s.Channel,
		&s.NotifyNew, &s.NotifyCancelled, &s.NotifyRescheduled,
		&s.DigestEnabled, &s.DigestTime, &s.LeadEnabled, &lead)
	s.LeadMinutes = int(lead)
	return s, err
}

// List implementa shops.ProfessionalNoticeRepository.
func (r *ProfessionalNoticeRepository) List(ctx context.Context, businessID string) ([]shops.ProfessionalNoticeSetting, error) {
	items := []shops.ProfessionalNoticeSetting{}
	err := r.db.InTenantTx(ctx, database.BusinessID(businessID), func(ctx context.Context, q database.Queries) error {
		rows, err := q.Query(ctx, professionalNoticeSelect+` WHERE p.business_id = $1 ORDER BY p.full_name, p.id`, businessID)
		if err != nil {
			return fmt.Errorf("select professional notices: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			s, err := scanProfessionalNotice(rows)
			if err != nil {
				return fmt.Errorf("scan professional notice: %w", err)
			}
			items = append(items, s)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("shops/postgres: list professional notices: %w", err)
	}
	return items, nil
}

// Upsert implementa shops.ProfessionalNoticeRepository. El correo y las preferencias se
// guardan juntos y los avisos previos pendientes se regeneran en la misma transacción.
func (r *ProfessionalNoticeRepository) Upsert(ctx context.Context, businessID, professionalID string, in shops.ProfessionalNoticeInput) (shops.ProfessionalNoticeSetting, bool, error) {
	var (
		saved shops.ProfessionalNoticeSetting
		found bool
	)
	err := r.db.InTenantTx(ctx, database.BusinessID(businessID), func(ctx context.Context, q database.Queries) error {
		tag, err := q.Exec(ctx,
			`UPDATE professional SET notice_email = NULLIF($3, ''),
			        notice_phone = CASE WHEN $4 THEN notice_phone ELSE NULLIF($5, '') END
			  WHERE business_id = $1 AND id = $2`,
			businessID, professionalID, in.NoticeEmail, in.LeaveWhatsApp, in.NoticePhone)
		if err != nil {
			return fmt.Errorf("update notice email: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil // no existe en el negocio: cero escritura
		}
		if _, err := q.Exec(ctx,
			`INSERT INTO professional_notice_setting
			        (business_id, professional_id, notify_new, notify_cancelled, notify_rescheduled,
			         digest_enabled, digest_time, lead_enabled, lead_minutes, channel)
			 VALUES ($1, $2, $3, $4, $5, $6, $7::time, $8, $9, COALESCE(NULLIF($10, ''), 'email'))
			 ON CONFLICT (professional_id) DO UPDATE
			    SET notify_new = EXCLUDED.notify_new, notify_cancelled = EXCLUDED.notify_cancelled,
			        notify_rescheduled = EXCLUDED.notify_rescheduled, digest_enabled = EXCLUDED.digest_enabled,
			        digest_time = EXCLUDED.digest_time, lead_enabled = EXCLUDED.lead_enabled,
			        lead_minutes = EXCLUDED.lead_minutes,
			        channel = CASE WHEN $11 THEN professional_notice_setting.channel ELSE EXCLUDED.channel END`,
			businessID, professionalID, in.NotifyNew, in.NotifyCancelled, in.NotifyRescheduled,
			in.DigestEnabled, in.DigestTime, in.LeadEnabled, in.LeadMinutes, in.Channel, in.LeaveWhatsApp); err != nil {
			return fmt.Errorf("upsert notice setting: %w", err)
		}
		if r.hook != nil {
			if err := r.hook.ProfessionalNoticeSettingsChanged(ctx, q, businessID, professionalID); err != nil {
				return fmt.Errorf("regenerar avisos previos: %w", err)
			}
		}
		saved, err = scanProfessionalNotice(q.QueryRow(ctx, professionalNoticeSelect+` WHERE p.business_id = $1 AND p.id = $2`, businessID, professionalID))
		if err != nil {
			return fmt.Errorf("reread professional notice: %w", err)
		}
		found = true
		return nil
	})
	if err != nil {
		return shops.ProfessionalNoticeSetting{}, false, fmt.Errorf("shops/postgres: upsert professional notice: %w", err)
	}
	return saved, found, nil
}

// ListTemplates implementa shops.ProfessionalNoticeRepository.
func (r *ProfessionalNoticeRepository) ListTemplates(ctx context.Context, businessID string) (map[noticetext.Kind]noticetext.Template, error) {
	out := map[noticetext.Kind]noticetext.Template{}
	err := r.db.InTenantTx(ctx, database.BusinessID(businessID), func(ctx context.Context, q database.Queries) error {
		rows, err := q.Query(ctx, `SELECT kind, subject, body FROM professional_notice_template WHERE business_id = $1`, businessID)
		if err != nil {
			return fmt.Errorf("select templates: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var kind string
			var t noticetext.Template
			if err := rows.Scan(&kind, &t.Subject, &t.Body); err != nil {
				return fmt.Errorf("scan template: %w", err)
			}
			out[noticetext.Kind(kind)] = t
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("shops/postgres: list professional notice templates: %w", err)
	}
	return out, nil
}

// UpsertTemplate implementa shops.ProfessionalNoticeRepository.
func (r *ProfessionalNoticeRepository) UpsertTemplate(ctx context.Context, businessID string, kind noticetext.Kind, t noticetext.Template) error {
	err := r.db.InTenantTx(ctx, database.BusinessID(businessID), func(ctx context.Context, q database.Queries) error {
		_, err := q.Exec(ctx,
			`INSERT INTO professional_notice_template (business_id, kind, subject, body) VALUES ($1, $2, $3, $4)
			 ON CONFLICT (business_id, kind) DO UPDATE SET subject = EXCLUDED.subject, body = EXCLUDED.body`,
			businessID, string(kind), t.Subject, t.Body)
		return err
	})
	if err != nil {
		return fmt.Errorf("shops/postgres: upsert professional notice template: %w", err)
	}
	return nil
}

// DeleteTemplate implementa shops.ProfessionalNoticeRepository.
func (r *ProfessionalNoticeRepository) DeleteTemplate(ctx context.Context, businessID string, kind noticetext.Kind) error {
	err := r.db.InTenantTx(ctx, database.BusinessID(businessID), func(ctx context.Context, q database.Queries) error {
		_, err := q.Exec(ctx, `DELETE FROM professional_notice_template WHERE business_id = $1 AND kind = $2`, businessID, string(kind))
		return err
	})
	if err != nil {
		return fmt.Errorf("shops/postgres: delete professional notice template: %w", err)
	}
	return nil
}
