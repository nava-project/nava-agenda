-- Propósito
--   DEC-206. La ficha de un cliente no cambia con datos sin verificar (DEC-205), así que
--   los avisos de una cita necesitan su propio contacto: el que se escribió al reservarla.
--   `appointment.notice_email` y `appointment.notice_phone` lo guardan.
--     - Los correos de aviso (`notice_context`) y la invitación de Google Calendar
--       (`gcal_job_context`) usan el de la cita y, si no hay, el de la ficha.
--     - WhatsApp sigue usando SOLO el teléfono de la ficha: es el que un canal verificó o
--       el que ya se usaba. `notice_phone` se guarda para que el negocio pueda contactar.
--     - La anonimización borra también el contacto de la cita.
--     - `appointment_anonymize_request` atiende la solicitud de un titular cuyo contacto
--       está en una cita colgada de la ficha de otra persona, sin tocar esa ficha.
--     - La retención diaria borra el contacto de las citas terminadas hace más del plazo
--       del negocio, aunque su cliente siga activo.
--
-- Reglas y decisiones
--   RN-DAT-01, RN-DAT-02, RN-DAT-03, RN-REC-01, DEC-205, DEC-206.
--
-- Clasificación de datos
--   Datos personales de contacto, con las mismas validaciones que `customer`.
--
-- Bloqueo, datos existentes y recuperación
--   Dos columnas anulables sin valor por defecto (solo cambia el catálogo) y sus CHECK,
--   que las filas existentes cumplen por ser NULL. Sin relleno: las citas anteriores
--   siguen avisando al contacto de la ficha. Las funciones existentes se reemplazan con la
--   misma firma, así que conservan dueño y permisos. Roll-forward (DEC-036).

ALTER TABLE appointment
  ADD COLUMN notice_email text,
  ADD COLUMN notice_phone text,
  ADD CONSTRAINT appointment_notice_email_ck CHECK (
    notice_email IS NULL OR (
      notice_email = lower(notice_email)
      AND notice_email = btrim(notice_email)
      AND notice_email !~ '\s'
      AND notice_email LIKE '_%@_%._%'
      AND char_length(notice_email) <= 254
    )
  ),
  ADD CONSTRAINT appointment_notice_phone_ck CHECK (
    notice_phone IS NULL OR notice_phone ~ '^\+[1-9][0-9]{7,14}$'
  );

COMMENT ON COLUMN appointment.notice_email IS
  'Correo escrito al reservar ESTA cita; los avisos lo usan antes que el de la ficha (DEC-206). '
  'NULL en citas del personal y en las anteriores. Dato personal: la anonimización lo borra.';
COMMENT ON COLUMN appointment.notice_phone IS
  'Teléfono escrito al reservar ESTA cita, para que el negocio contacte (DEC-206). No se usa para '
  'WhatsApp. Dato personal: la anonimización lo borra.';

CREATE OR REPLACE FUNCTION public.notice_context(p_notice_id uuid, p_claim_token uuid)
 RETURNS TABLE(kind text, appointment_status text, starts_at timestamp with time zone, appointment_state_at timestamp with time zone, customer_email text, attendee_name text, service_name text, business_name text, business_timezone text, already_covered boolean, notice_state_at timestamp with time zone, customer_phone text, professional_name text, brand_accent text, public_slug text, logo_updated_at timestamp with time zone)
 LANGUAGE sql
 STABLE SECURITY DEFINER
 SET search_path TO ''
AS $function$
  SELECT n.kind, a.status, a.starts_at, a.updated_at,
         coalesce(a.notice_email, cu.email), a.attendee_name, a.service_name_snapshot, b.name, b.timezone,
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

CREATE OR REPLACE FUNCTION public.gcal_job_context(p_job_id uuid, p_claim_token uuid)
 RETURNS TABLE(professional_id uuid, connection_status text, calendar_id text, reminder_minutes integer, token_ciphertext bytea, token_key_id text, business_timezone text, link_event_id text, link_generation integer, link_visible_hash text, resource_type text, resource_id uuid, resource_found boolean, professional_matches boolean, appt_status text, starts_at timestamp with time zone, ends_at timestamp with time zone, attendee_name text, service_name text, customer_email text, block_type text, block_source text, block_deleted boolean)
 LANGUAGE sql
 STABLE SECURITY DEFINER
 SET search_path TO ''
AS $function$
  SELECT c.professional_id, c.status, c.calendar_id, c.reminder_minutes, c.refresh_token_ciphertext, c.token_key_id,
         b.timezone,
         l.google_event_id, l.event_generation, l.visible_hash,
         j.resource_type, j.resource_id,
         (a.id IS NOT NULL OR t.id IS NOT NULL),
         COALESCE(a.professional_id, t.professional_id) = c.professional_id,
         a.status, COALESCE(a.starts_at, t.starts_at), COALESCE(a.ends_at, t.ends_at),
         a.attendee_name, a.service_name_snapshot, coalesce(a.notice_email, cu.email),
         t.block_type, t.source, (t.deleted_at IS NOT NULL)
    FROM public.google_calendar_sync_job j
    JOIN public.google_calendar_connection c
      ON c.business_id = j.business_id AND c.id = j.connection_id
    JOIN public.business b ON b.id = j.business_id
    LEFT JOIN public.google_calendar_event_link l
      ON l.connection_id = j.connection_id
     AND l.resource_type = j.resource_type AND l.resource_id = j.resource_id
    LEFT JOIN public.appointment a
      ON j.resource_type = 'appointment' AND a.business_id = j.business_id AND a.id = j.resource_id
    LEFT JOIN public.customer cu
      ON cu.business_id = a.business_id AND cu.id = a.customer_id
    LEFT JOIN public.time_block t
      ON j.resource_type = 'time_block' AND t.business_id = j.business_id AND t.id = j.resource_id
   WHERE j.id = p_job_id AND j.claim_token = p_claim_token AND j.status = 'processing';
$function$;

CREATE OR REPLACE FUNCTION public.customer_anonymize(
  p_business_id uuid,
  p_customer_id uuid,
  p_now         timestamptz
)
RETURNS boolean
LANGUAGE plpgsql
VOLATILE
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  -- Marcador único y literal: customer_anonymized_ck y appointment_home_service_ck
  -- lo exigen tal cual.
  v_placeholder constant text := 'Cliente anonimizado';
  v_claimed     integer;
BEGIN
  IF p_business_id IS NULL OR p_customer_id IS NULL OR p_now IS NULL THEN
    RAISE EXCEPTION 'customer_anonymize: ningún argumento admite NULL.';
  END IF;

  UPDATE public.customer
  SET full_name = v_placeholder,
      phone = NULL,
      email = NULL,
      anonymized_at = p_now
  WHERE business_id = p_business_id
    AND id = p_customer_id
    AND anonymized_at IS NULL;

  GET DIAGNOSTICS v_claimed = ROW_COUNT;
  IF v_claimed = 0 THEN
    RETURN false;  -- Ya anonimizado, o no existe: nada más que hacer.
  END IF;

  -- Persona atendida, nota, dirección del domicilio (DEC-049, DEC-185) y contacto
  -- de aviso de la cita (DEC-206). La modalidad del turno se conserva.
  UPDATE public.appointment
  SET attendee_name     = v_placeholder,
      customer_note     = NULL,
      service_address   = CASE WHEN is_home_service THEN v_placeholder END,
      service_latitude  = NULL,
      service_longitude = NULL,
      notice_email      = NULL,
      notice_phone      = NULL
  WHERE business_id = p_business_id
    AND customer_id = p_customer_id
    AND (attendee_name <> v_placeholder
         OR customer_note IS NOT NULL
         OR service_latitude IS NOT NULL
         OR notice_email IS NOT NULL
         OR notice_phone IS NOT NULL
         OR service_address IS DISTINCT FROM CASE WHEN is_home_service THEN v_placeholder END);

  -- El motivo de una transición puede ser texto libre personal: se redacta,
  -- nunca se borra la fila (RN-HIS-02).
  UPDATE public.appointment_history ah
  SET reason = v_placeholder
  FROM public.appointment a
  WHERE ah.business_id = p_business_id
    AND ah.appointment_id = a.id
    AND a.business_id = p_business_id
    AND a.customer_id = p_customer_id
    AND ah.reason IS NOT NULL
    AND ah.reason <> v_placeholder;

  -- Solo los campos que identifican (DEC-054 punto 3, ampliado por DEC-185 con
  -- la dirección). Un cambio de estado, hora o servicio se conserva íntegro.
  UPDATE public.appointment_history_change ahc
  SET previous_value = CASE WHEN ahc.previous_value IS NOT NULL THEN v_placeholder END,
      new_value      = CASE WHEN ahc.new_value      IS NOT NULL THEN v_placeholder END
  FROM public.appointment_history ah
  JOIN public.appointment a
    ON a.business_id = ah.business_id AND a.id = ah.appointment_id
  WHERE ahc.business_id = p_business_id
    AND ahc.history_id = ah.id
    AND a.business_id = p_business_id
    AND a.customer_id = p_customer_id
    AND ahc.field_name IN ('attendee_name', 'customer_note',
                           'service_address', 'service_latitude', 'service_longitude')
    AND (ahc.previous_value IS DISTINCT FROM CASE WHEN ahc.previous_value IS NOT NULL THEN v_placeholder END
         OR ahc.new_value IS DISTINCT FROM CASE WHEN ahc.new_value IS NOT NULL THEN v_placeholder END);

  -- El enlace público ya no abre nada de un cliente anonimizado.
  UPDATE public.appointment_access_token t
  SET revoked_at = p_now
  FROM public.appointment a
  WHERE t.business_id = p_business_id
    AND t.appointment_id = a.id
    AND a.business_id = p_business_id
    AND a.customer_id = p_customer_id
    AND t.revoked_at IS NULL;

  RETURN true;
END;
$$;

CREATE OR REPLACE FUNCTION public.customer_anonymize_expired(p_limit integer, p_now timestamptz)
RETURNS integer
LANGUAGE plpgsql
VOLATILE
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_due        record;
  v_businesses uuid[] := '{}';
BEGIN
  -- El contacto de una cita solo sirve para sus avisos: vence con ella, no con la
  -- última actividad del cliente (DEC-206). Sin p_now no se borra nada.
  UPDATE public.appointment a
  SET notice_email = NULL,
      notice_phone = NULL
  FROM public.business b
  WHERE b.id = a.business_id
    AND (a.notice_email IS NOT NULL OR a.notice_phone IS NOT NULL)
    AND a.ends_at < p_now - pg_catalog.make_interval(months => b.personal_data_retention_months);

  -- retention_claim_due_customers valida p_limit y p_now.
  FOR v_due IN
    SELECT d.customer_id, d.business_id
    FROM public.retention_claim_due_customers(p_limit, p_now) d
  LOOP
    IF public.customer_anonymize(v_due.business_id, v_due.customer_id, p_now) THEN
      v_businesses := v_businesses || v_due.business_id;
    END IF;
  END LOOP;

  INSERT INTO public.customer_anonymization_run (business_id, reason, customers_anonymized, ran_at)
  SELECT b.business_id, 'expired', count(*)::integer, p_now
  FROM pg_catalog.unnest(v_businesses) AS b (business_id)
  GROUP BY b.business_id;

  RETURN pg_catalog.cardinality(v_businesses);
END;
$$;

-- Solicitud del titular sobre UNA cita (DEC-206): su contacto está en una cita que
-- cuelga de la ficha de otra persona. Redacta lo personal de esa cita y deja la ficha y
-- sus demás citas como estaban. Solo la ejecuta el operador.
CREATE FUNCTION public.appointment_anonymize_request(
  p_business_id    uuid,
  p_appointment_id uuid,
  p_now            timestamptz
)
RETURNS boolean
LANGUAGE plpgsql
VOLATILE
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_placeholder constant text := 'Cliente anonimizado';
  v_claimed     integer;
BEGIN
  IF p_business_id IS NULL OR p_appointment_id IS NULL OR p_now IS NULL THEN
    RAISE EXCEPTION 'appointment_anonymize_request: ningún argumento admite NULL.';
  END IF;

  UPDATE public.appointment
  SET attendee_name     = v_placeholder,
      customer_note     = NULL,
      service_address   = CASE WHEN is_home_service THEN v_placeholder END,
      service_latitude  = NULL,
      service_longitude = NULL,
      notice_email      = NULL,
      notice_phone      = NULL
  WHERE business_id = p_business_id
    AND id = p_appointment_id
    AND (attendee_name <> v_placeholder OR notice_email IS NOT NULL OR notice_phone IS NOT NULL);

  GET DIAGNOSTICS v_claimed = ROW_COUNT;
  IF v_claimed = 0 THEN
    RETURN false;
  END IF;

  UPDATE public.appointment_history
  SET reason = v_placeholder
  WHERE business_id = p_business_id
    AND appointment_id = p_appointment_id
    AND reason IS NOT NULL
    AND reason <> v_placeholder;

  UPDATE public.appointment_history_change ahc
  SET previous_value = CASE WHEN ahc.previous_value IS NOT NULL THEN v_placeholder END,
      new_value      = CASE WHEN ahc.new_value      IS NOT NULL THEN v_placeholder END
  FROM public.appointment_history ah
  WHERE ahc.business_id = p_business_id
    AND ahc.history_id = ah.id
    AND ah.business_id = p_business_id
    AND ah.appointment_id = p_appointment_id
    AND ahc.field_name IN ('attendee_name', 'customer_note',
                           'service_address', 'service_latitude', 'service_longitude');

  UPDATE public.appointment_access_token
  SET revoked_at = p_now
  WHERE business_id = p_business_id
    AND appointment_id = p_appointment_id
    AND revoked_at IS NULL;

  -- Sin su contacto, un aviso pendiente iría a la ficha ajena: no se envía.
  UPDATE public.appointment_notice
  SET status = 'skipped', outcome_code = 'anonymized', finished_at = p_now
  WHERE business_id = p_business_id
    AND appointment_id = p_appointment_id
    AND status = 'pending';

  -- La evidencia cuenta solicitudes; aquí, una.
  INSERT INTO public.customer_anonymization_run (business_id, reason, customers_anonymized, ran_at)
  VALUES (p_business_id, 'request', 1, p_now);
  RETURN true;
END;
$$;

REVOKE ALL ON FUNCTION public.appointment_anonymize_request(uuid, uuid, timestamptz) FROM PUBLIC;

COMMENT ON FUNCTION public.appointment_anonymize_request(uuid, uuid, timestamptz) IS
  'Solicitud de eliminación sobre una sola cita (DEC-206): persona atendida, nota, domicilio, '
  'contacto de aviso, historial personal, enlace y avisos pendientes. No toca la ficha. Solo la '
  'ejecuta el operador; devuelve false si no había nada que borrar.';
