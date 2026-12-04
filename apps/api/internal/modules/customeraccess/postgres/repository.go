// Package postgres es el adaptador de persistencia de
// customeraccess.Repository sobre database.DB (mismo criterio de
// independencia que publicbooking/postgres: el núcleo de customeraccess no
// importa este paquete ni pgx).
package postgres

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"

	"nava-agenda/internal/modules/customeraccess"
	"nava-agenda/internal/platform/database"
)

// Repository implementa customeraccess.Repository sobre database.DB.
type Repository struct {
	db *database.DB
}

// New construye el repositorio.
func New(db *database.DB) *Repository {
	return &Repository{db: db}
}

var _ customeraccess.Repository = (*Repository)(nil)

// ResolveAppointmentByTokenHash implementa customeraccess.Repository en dos
// pasos, exactamente el patrón ya establecido por
// publicbooking.Repository.ResolveBySlug (public_resolve_business_by_slug,
// HU-090, database.DB.ResolveTenant): primero resuelve el hash a un
// identificador de negocio SIN contexto de tenant, mediante la función
// SECURITY DEFINER estrecha public_resolve_appointment_token_tenant (que
// responde igual -NULL- a un hash inexistente, vencido o revocado,
// CA-098-02); si resuelve, abre una transacción tenant-aware normal
// (InTenantTx) sobre ESE identificador para leer la proyección mínima ya
// protegida por RLS, exigiendo de nuevo el mismo hash vigente -defensa en
// profundidad frente a una revocación ocurrida entre ambos pasos, sin
// necesitar ningún privilegio adicional sobre appointment/professional/
// business.
func (r *Repository) ResolveAppointmentByTokenHash(ctx context.Context, tokenHash string) (customeraccess.AppointmentView, bool, error) {
	businessID, found, err := r.db.ResolveTenant(ctx,
		`SELECT public_resolve_appointment_token_tenant($1)`,
		tokenHash,
	)
	if err != nil {
		return customeraccess.AppointmentView{}, false, fmt.Errorf("customeraccess/postgres: resolve tenant by token: %w", err)
	}
	if !found {
		return customeraccess.AppointmentView{}, false, nil
	}

	var view customeraccess.AppointmentView
	var (
		reviewRating    *int
		reviewComment   *string
		reviewCreatedAt *time.Time
		slug            *string
		logoVersion     *time.Time
		professionalID  string
		photoVersion    *time.Time
	)
	viewFound := false
	err = r.db.InTenantTx(ctx, businessID, func(ctx context.Context, q database.Queries) error {
		err := q.QueryRow(ctx,
			`SELECT bs.name, bs.timezone,
			        ap.attendee_name, ap.service_name_snapshot, ap.duration_minutes_snapshot,
			        br.full_name, br.id, ap.starts_at, ap.ends_at, ap.status,
			        bs.cancellation_deadline_minutes, bs.late_cancellation_client_allowed,
			        bs.late_cancellation_reason_required,
			        bs.business_term, bs.business_term_gender,
			        bs.professional_term, bs.professional_term_plural, bs.professional_term_gender,
			        bs.brand_accent, bs.public_slug,
			        (SELECT l.updated_at FROM business_logo l WHERE l.business_id = bs.id),
			        (SELECT ph.updated_at FROM professional_photo ph
			          WHERE ph.business_id = br.business_id AND ph.professional_id = br.id),
			        rv.rating, rv.comment, rv.created_at,
			        bs.contact_email, bs.contact_phone, ap.id, ap.updated_at,
			        (SELECT count(*)
			           FROM appointment_history h
			          WHERE h.business_id = ap.business_id
			            AND h.appointment_id = ap.id
			            AND h.event_type = 'appointment_rescheduled'
			            AND h.actor_type = 'customer'),
			        bs.client_reschedule_limit, bs.client_cancellation_allowed, bs.client_cancellation_limit,
			        (SELECT count(*)
			           FROM appointment c
			          WHERE c.business_id = ap.business_id
			            AND c.customer_id = ap.customer_id
			            AND c.status = 'cancelled_by_customer'
			            AND c.resolved_at > now() - make_interval(days => 30))
			   FROM appointment_access_token t
			   JOIN appointment ap ON ap.business_id = t.business_id AND ap.id = t.appointment_id
			   JOIN business bs ON bs.id = t.business_id
			   JOIN professional br    ON br.business_id = t.business_id AND br.id = ap.professional_id
			   LEFT JOIN professional_review rv ON rv.business_id = t.business_id AND rv.appointment_id = ap.id
			  WHERE t.token_hash = $1
			    AND t.revoked_at IS NULL
			    AND (t.expires_at IS NULL OR t.expires_at > now())`,
			tokenHash,
		).Scan(
			&view.BusinessName, &view.Timezone,
			&view.AttendeeName, &view.ServiceName, &view.DurationMinutes,
			&view.ProfessionalName, &professionalID, &view.StartsAt, &view.EndsAt, &view.Status,
			&view.CancellationDeadlineMinutes, &view.LateCancellationClientAllowed,
			&view.LateCancellationReasonRequired,
			&view.Vocabulary.BusinessTerm, &view.Vocabulary.BusinessTermGender,
			&view.Vocabulary.ProfessionalTerm, &view.Vocabulary.ProfessionalTermPlural,
			&view.Vocabulary.ProfessionalTermGender,
			&view.BrandAccent, &slug, &logoVersion, &photoVersion,
			&reviewRating, &reviewComment, &reviewCreatedAt,
			&view.BusinessContactEmail, &view.BusinessContactPhone, &view.AppointmentID, &view.UpdatedAt,
			&view.CustomerReschedules,
			&view.SelfService.RescheduleLimit, &view.SelfService.CancellationAllowed,
			&view.SelfService.CancellationLimit, &view.SelfService.RecentCancellations,
		)
		switch {
		case err == nil:
			viewFound = true
			if slug != nil && logoVersion != nil {
				path := publicLogoPath(*slug, *logoVersion)
				view.LogoPath = &path
			}
			// Sin enlace público no hay a dónde reservar de nuevo ni cómo servir la foto (se sirve por slug).
			view.BusinessSlug = slug
			if slug != nil && photoVersion != nil {
				path := publicProfessionalPhotoPath(*slug, professionalID, *photoVersion)
				view.ProfessionalPhotoPath = &path
			}
			if reviewRating != nil && reviewCreatedAt != nil {
				view.Review = &customeraccess.ReviewView{Rating: *reviewRating, Comment: reviewComment, CreatedAt: *reviewCreatedAt}
			}
			view.CanReview = view.Status == "completed" && view.Review == nil
		case errors.Is(err, pgx.ErrNoRows):
			// viewFound queda false: defensivo (la función SECURITY
			// DEFINER ya confirmó la fila vigente en la misma sentencia
			// SQL que esta transacción re-lee; una revocación entre ambas
			// solo podría venir de HU-099 o de un futuro worker de
			// anonimización -CA-098-02 exige responder igual, no un error).
		default:
			return fmt.Errorf("select appointment by token: %w", err)
		}
		return nil
	})
	if err != nil {
		return customeraccess.AppointmentView{}, false, fmt.Errorf("customeraccess/postgres: read appointment view: %w", err)
	}
	return view, viewFound, nil
}

// ResolveCancellationTarget implementa customeraccess.Repository para HU-099
// y HU-104
// con los mismos dos pasos que ResolveAppointmentByTokenHash: primero la
// función SECURITY DEFINER estrecha (responde igual a un hash inexistente,
// vencido o revocado) y después, ya dentro del tenant, la cita a la que ese
// hash vigente da acceso. Devuelve solo identificadores internos para que
// booking ejecute T5; nunca llegan al cliente.
func (r *Repository) ResolveCancellationTarget(ctx context.Context, tokenHash string) (customeraccess.CancellationTarget, bool, error) {
	businessID, found, err := r.db.ResolveTenant(ctx,
		`SELECT public_resolve_appointment_token_tenant($1)`,
		tokenHash,
	)
	if err != nil {
		return customeraccess.CancellationTarget{}, false, fmt.Errorf("customeraccess/postgres: resolve tenant by token: %w", err)
	}
	if !found {
		return customeraccess.CancellationTarget{}, false, nil
	}

	target := customeraccess.CancellationTarget{BusinessID: string(businessID)}
	targetFound := false
	err = r.db.InTenantTx(ctx, businessID, func(ctx context.Context, q database.Queries) error {
		err := q.QueryRow(ctx,
			`SELECT t.appointment_id, bs.timezone
			   FROM appointment_access_token t
			   JOIN business bs ON bs.id = t.business_id
			  WHERE t.token_hash = $1
			    AND t.revoked_at IS NULL
			    AND (t.expires_at IS NULL OR t.expires_at > now())`,
			tokenHash,
		).Scan(&target.AppointmentID, &target.Timezone)
		switch {
		case err == nil:
			targetFound = true
		case errors.Is(err, pgx.ErrNoRows):
			// Revocado entre ambos pasos: se responde igual que un token
			// inexistente (CA-098-02).
		default:
			return fmt.Errorf("select cancellation target: %w", err)
		}
		return nil
	})
	if err != nil {
		return customeraccess.CancellationTarget{}, false, fmt.Errorf("customeraccess/postgres: read cancellation target: %w", err)
	}
	return target, targetFound, nil
}

// publicLogoPath arma la ruta pública del logo (DEC-195), con la versión como parámetro `v`
// para que la caché del navegador nunca sirva uno anterior. El slug es [a-z0-9-] por
// business_public_slug_ck, así que no necesita escape.
func publicProfessionalPhotoPath(slug, professionalID string, version time.Time) string {
	return "/api/v1/public/businesses/" + slug + "/professionals/" + url.PathEscape(professionalID) +
		"/photo?v=" + url.QueryEscape(version.UTC().Format(time.RFC3339Nano))
}

func publicLogoPath(slug string, version time.Time) string {
	return "/api/v1/public/businesses/" + slug + "/logo?v=" + url.QueryEscape(version.UTC().Format(time.RFC3339Nano))
}
