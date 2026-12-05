// Package postgres implementa los dos lados de la cola de avisos al cliente
// (HU-130, DEC-142): el Enqueuer, que la API usa dentro de la transacción del
// cambio, y el WorkerRepository, que el worker usa solo mediante funciones
// SECURITY DEFINER (DEC-040).
package postgres

import (
	"context"
	"fmt"

	"nava-agenda/internal/platform/database"
)

// Enqueuer implementa booking/postgres.NoticeHook con UNA sentencia: persiste el
// aviso dentro de la misma transacción que el cambio del turno. booking no
// importa este paquete: la raíz de composición lo inyecta.
//
// Hay como máximo un aviso `pending` por turno (índice único parcial): un cambio
// nuevo lo reemplaza (la cancelación sustituye a una reprogramación pendiente) y
// reinicia la espera de 60 segundos, de modo que dos cambios seguidos dan un solo
// correo (RN-REC-01).
type Enqueuer struct{}

// NewEnqueuer construye el encolador.
func NewEnqueuer() Enqueuer { return Enqueuer{} }

// state_at es el updated_at que el turno tiene tras el cambio, en esta misma
// transacción: identifica qué estado cubre cada aviso.
const enqueueSQL = `
INSERT INTO appointment_notice (business_id, appointment_id, kind, state_at, run_at)
SELECT a.business_id, a.id, $3, a.updated_at, now() + interval '60 seconds'
  FROM appointment a
 WHERE a.business_id = $1 AND a.id = $2
ON CONFLICT (appointment_id, (CASE WHEN kind IN ('reminder', 'reminder_whatsapp') THEN kind ELSE 'change' END)) WHERE status = 'pending'
DO UPDATE SET kind = EXCLUDED.kind, state_at = EXCLUDED.state_at, run_at = EXCLUDED.run_at`

// La anticipación es la que eligió el negocio (`business.reminder_lead_minutes`,
// DEC-174; 30 minutos por defecto, DEC-018), leída en esta misma transacción.
//
// El recordatorio guarda como state_at el instante del turno: si el turno cambia
// de hora, el recordatorio viejo ya no coincide y el worker lo descarta al enviar
// (RN-REC-01, RN-REC-03). No se programa si falta menos que la anticipación para
// el turno: no habría nada que recordar con antelación (un turno tomado "para ya").
// Un turno no confirmado no se programa. El índice único admite un recordatorio
// pendiente por turno: reprogramar lo actualiza (regenera) en vez de duplicarlo.
//
// Hay un recordatorio por canal (DEC-175): `reminder` (correo) siempre, y
// `reminder_whatsapp` solo si el cliente tiene teléfono. Cada uno tiene su fila,
// su intento y su causa de omisión; el worker vuelve a mirar el contacto al
// enviar.
const reminderSQL = `
INSERT INTO appointment_notice (business_id, appointment_id, kind, state_at, run_at)
SELECT a.business_id, a.id, k.kind, a.starts_at,
       a.starts_at - make_interval(mins => b.reminder_lead_minutes)
  FROM appointment a
  JOIN business b ON b.id = a.business_id
  JOIN customer cu ON cu.business_id = a.business_id AND cu.id = a.customer_id
 CROSS JOIN (VALUES ('reminder'), ('reminder_whatsapp')) AS k(kind)
 WHERE a.business_id = $1 AND a.id = $2
   AND a.status = 'confirmed'
   AND a.starts_at - make_interval(mins => b.reminder_lead_minutes) > now()
   AND (k.kind = 'reminder' OR cu.phone IS NOT NULL)
ON CONFLICT (appointment_id, (CASE WHEN kind IN ('reminder', 'reminder_whatsapp') THEN kind ELSE 'change' END)) WHERE status = 'pending'
DO UPDATE SET state_at = EXCLUDED.state_at, run_at = EXCLUDED.run_at`

// Al cambiar la anticipación (DEC-174) se mueven los recordatorios pendientes
// que siguen vigentes (cubren el inicio actual del turno) a la nueva hora. Uno
// cuya nueva hora ya pasó se deja como estaba: moverlo al pasado lo enviaría de
// inmediato, y quitarlo dejaría sin recordatorio un turno que ya lo tenía.
const reminderLeadChangedSQL = `
UPDATE appointment_notice n
   SET run_at = a.starts_at - make_interval(mins => b.reminder_lead_minutes)
  FROM appointment a, business b
 WHERE n.business_id = $1 AND n.kind IN ('reminder', 'reminder_whatsapp') AND n.status = 'pending'
   AND a.business_id = n.business_id AND a.id = n.appointment_id
   AND b.id = n.business_id
   AND n.state_at = a.starts_at
   AND a.starts_at - make_interval(mins => b.reminder_lead_minutes) > now()`

// ReminderLeadChanged implementa shops/postgres.ReminderLeadHook.
func (Enqueuer) ReminderLeadChanged(ctx context.Context, q database.Queries, businessID string) error {
	if _, err := q.Exec(ctx, reminderLeadChangedSQL, businessID); err != nil {
		return fmt.Errorf("appointmentnotice/postgres: reschedule reminders: %w", err)
	}
	return nil
}

// AppointmentReminderRequired implementa booking/postgres.NoticeHook. Programa el
// recordatorio al cliente (DEC-174) y, aparte, el aviso previo al profesional (DEC-198).
func (Enqueuer) AppointmentReminderRequired(ctx context.Context, q database.Queries, businessID, appointmentID string) error {
	if _, err := q.Exec(ctx, reminderSQL, businessID, appointmentID); err != nil {
		return fmt.Errorf("appointmentnotice/postgres: enqueue reminder: %w", err)
	}
	if _, err := q.Exec(ctx, professionalReminderSQL, businessID, appointmentID, nil); err != nil {
		return fmt.Errorf("appointmentnotice/postgres: enqueue professional reminder: %w", err)
	}
	return nil
}

// Avisos al profesional (DEC-198). Cada INSERT lee la preferencia VIGENTE en esta
// transacción (sin fila, la de fábrica: todo activo, 30 minutos) y no encola nada si el
// profesional no tiene el contacto de su canal (correo, teléfono o alguno de los dos) o apagó ese aviso: el worker vuelve a mirarlo al
// enviar, así que encolar de más nunca envía de más.
//
// El aviso previo guarda como state_at el instante del turno: si el turno cambia de hora,
// el de la hora vieja ya no coincide y se descarta al enviar (RN-REC-01, RN-REC-03). Un
// turno al que ya no le cabe la anticipación no se programa. El índice único admite uno
// pendiente por turno y clase: reprogramar lo regenera en vez de duplicarlo. $3 acota a
// un profesional cuando cambian sus preferencias (nil = solo el turno $2).
const professionalReminderSQL = `
INSERT INTO professional_notice (business_id, professional_id, appointment_id, kind, state_at, run_at)
SELECT a.business_id, a.professional_id, a.id, 'reminder', a.starts_at,
       a.starts_at - make_interval(mins => COALESCE(s.lead_minutes, 30))
  FROM appointment a
  JOIN professional p ON p.business_id = a.business_id AND p.id = a.professional_id
  LEFT JOIN professional_notice_setting s ON s.professional_id = p.id
 WHERE a.business_id = $1
   AND (a.id = $2::uuid OR a.professional_id = $3::uuid)
   AND a.status = 'confirmed'
   AND (CASE COALESCE(s.channel, 'email')
         WHEN 'email'    THEN p.notice_email IS NOT NULL
         WHEN 'whatsapp' THEN p.notice_phone IS NOT NULL
         ELSE p.notice_email IS NOT NULL OR p.notice_phone IS NOT NULL
       END)
   AND COALESCE(s.lead_enabled, true)
   AND a.starts_at - make_interval(mins => COALESCE(s.lead_minutes, 30)) > now()
ON CONFLICT (professional_id, appointment_id, kind) WHERE status = 'pending' AND appointment_id IS NOT NULL
DO UPDATE SET state_at = EXCLUDED.state_at, run_at = EXCLUDED.run_at`

// El aviso de evento sale enseguida: el profesional quiere enterarse ya.
const professionalEventSQL = `
INSERT INTO professional_notice (business_id, professional_id, appointment_id, kind, state_at, run_at)
SELECT a.business_id, a.professional_id, a.id, $3::text, now(), now()
  FROM appointment a
  JOIN professional p ON p.business_id = a.business_id AND p.id = a.professional_id
  LEFT JOIN professional_notice_setting s ON s.professional_id = p.id
 WHERE a.business_id = $1 AND a.id = $2
   AND (CASE COALESCE(s.channel, 'email')
         WHEN 'email'    THEN p.notice_email IS NOT NULL
         WHEN 'whatsapp' THEN p.notice_phone IS NOT NULL
         ELSE p.notice_email IS NOT NULL OR p.notice_phone IS NOT NULL
       END)
   AND CASE $3::text
         WHEN 'new'         THEN COALESCE(s.notify_new, true)
         WHEN 'cancelled'   THEN COALESCE(s.notify_cancelled, true)
         WHEN 'rescheduled' THEN COALESCE(s.notify_rescheduled, true)
         ELSE false
       END
ON CONFLICT (professional_id, appointment_id, kind) WHERE status = 'pending' AND appointment_id IS NOT NULL
DO UPDATE SET state_at = EXCLUDED.state_at, run_at = EXCLUDED.run_at`

// ProfessionalEventRequired encola el aviso al profesional por un cambio que HIZO EL
// CLIENTE (reserva, cancelación o cambio de hora); nunca por lo que hace el equipo desde
// el panel. kind es uno de noticetext.KindNew, KindCancelled o KindRescheduled.
func (Enqueuer) ProfessionalEventRequired(ctx context.Context, q database.Queries, businessID, appointmentID, kind string) error {
	if _, err := q.Exec(ctx, professionalEventSQL, businessID, appointmentID, kind); err != nil {
		return fmt.Errorf("appointmentnotice/postgres: enqueue professional event: %w", err)
	}
	return nil
}

// ProfessionalNoticeSettingsChanged regenera los avisos previos del profesional tras
// cambiar su correo, su anticipación o activarlos: los turnos futuros que no tenían
// aviso lo reciben y los pendientes se mueven a la hora nueva. Apagarlo no borra nada:
// el worker omite lo pendiente (`disabled`).
func (Enqueuer) ProfessionalNoticeSettingsChanged(ctx context.Context, q database.Queries, businessID, professionalID string) error {
	if _, err := q.Exec(ctx, professionalReminderSQL, businessID, nil, professionalID); err != nil {
		return fmt.Errorf("appointmentnotice/postgres: regenerate professional reminders: %w", err)
	}
	return nil
}

// AppointmentNoticeRequired implementa booking/postgres.NoticeHook.
func (Enqueuer) AppointmentNoticeRequired(ctx context.Context, q database.Queries, businessID, appointmentID, kind string) error {
	if _, err := q.Exec(ctx, enqueueSQL, businessID, appointmentID, kind); err != nil {
		return fmt.Errorf("appointmentnotice/postgres: enqueue: %w", err)
	}
	return nil
}
