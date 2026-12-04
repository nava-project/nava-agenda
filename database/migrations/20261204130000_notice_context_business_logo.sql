-- Propósito
--   Issue #878 (DEC-195). Los correos de aviso llevan el logo del negocio. A
--   `notice_context` se le agregan, al final del retorno, `public_slug` y
--   `logo_updated_at` (NULL sin logo): con ellos el worker arma la URL pública
--   versionada del logo (`GET /public/businesses/{slug}/logo?v=…`).
--
-- Seguridad
--   Sigue siendo SECURITY DEFINER con `search_path` vacío y exige el `claim_token`
--   vigente del aviso. El slug es público por definición y la fecha del logo no es
--   dato personal. Mismos permisos: solo `agenda_worker`.
--
-- Bloqueo y recuperación
--   DROP + CREATE de una función sin dependientes: no toca tablas. Recuperación:
--   reaplicar 20261204090000_notice_context_brand_accent.sql.

DROP FUNCTION public.notice_context(p_notice_id uuid, p_claim_token uuid);

CREATE FUNCTION public.notice_context(p_notice_id uuid, p_claim_token uuid)
 RETURNS TABLE(kind text, appointment_status text, starts_at timestamp with time zone, appointment_state_at timestamp with time zone, customer_email text, attendee_name text, service_name text, business_name text, business_timezone text, already_covered boolean, notice_state_at timestamp with time zone, customer_phone text, professional_name text, brand_accent text, public_slug text, logo_updated_at timestamp with time zone)
 LANGUAGE sql
 STABLE SECURITY DEFINER
 SET search_path TO ''
AS $function$
  SELECT n.kind, a.status, a.starts_at, a.updated_at,
         cu.email, a.attendee_name, a.service_name_snapshot, b.name, b.timezone,
         EXISTS (
           SELECT 1 FROM public.appointment_notice o
            WHERE o.business_id = n.business_id AND o.appointment_id = n.appointment_id
              AND o.id <> n.id AND o.status = 'sent'
              AND CASE WHEN n.kind IN ('reminder', 'reminder_whatsapp')
                       THEN o.kind = n.kind AND o.covers_state_at = n.state_at
                       ELSE o.kind NOT IN ('reminder', 'reminder_whatsapp')
                            AND o.covers_state_at >= n.state_at END
         ),
         n.state_at,
         cu.phone,
         br.full_name,
         b.brand_accent,
         b.public_slug,
         (SELECT l.updated_at FROM public.business_logo l WHERE l.business_id = b.id)
    FROM public.appointment_notice n
    JOIN public.appointment a ON a.business_id = n.business_id AND a.id = n.appointment_id
    JOIN public.customer cu ON cu.business_id = a.business_id AND cu.id = a.customer_id
    JOIN public.professional br ON br.business_id = a.business_id AND br.id = a.professional_id
    JOIN public.business b ON b.id = n.business_id
   WHERE n.id = p_notice_id AND n.claim_token = p_claim_token AND n.status = 'processing';
$function$;

REVOKE ALL ON FUNCTION public.notice_context(p_notice_id uuid, p_claim_token uuid) FROM PUBLIC;

GRANT EXECUTE ON FUNCTION public.notice_context(p_notice_id uuid, p_claim_token uuid) TO agenda_worker;

COMMENT ON FUNCTION public.notice_context(p_notice_id uuid, p_claim_token uuid) IS 'Datos mínimos para redactar y enviar UN aviso reclamado; exige su claim_token vigente, así que no sirve para leer citas arbitrarias. Incluye el correo, el teléfono y el nombre del cliente solo para ese envío (RN-DAT-02). notice_state_at es el estado que el aviso cubre: para un recordatorio, el instante del turno para el que se programó. brand_accent es la clave de color del negocio para el correo (DEC-194). public_slug y logo_updated_at arman la URL del logo en el correo (DEC-195). Exclusivo de agenda_worker.';
