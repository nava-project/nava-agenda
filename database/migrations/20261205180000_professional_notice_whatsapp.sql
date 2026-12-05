-- Propósito
--   Issue #891 (DEC-200): WhatsApp como segundo canal de los avisos al profesional
--   (DEC-198). Agrega:
--     1. `professional.notice_phone`: teléfono (E.164, sin verificar) al que se avisa.
--     2. `professional_notice_setting.channel`: 'email' (por omisión), 'whatsapp' o 'both'.
--     3. `professional_notice.email_sent_at` y `whatsapp_sent_at`: qué canal ya salió, para
--        que el reintento de «ambos» no repita el que sí llegó.
--     4. `professional_notice_delivery` y `professional_notice_channel_sent` (worker).
--     5. El reclamo programa el resumen de quien tiene el contacto de SU canal, y la
--        evidencia del intento dice el canal de la preferencia.
--   La bandera que enciende WhatsApp vive en la configuración del API y del worker, no aquí:
--   con ella apagada nada cambia (todos los profesionales siguen en 'email').
--
-- Compatibilidad con un despliegue en curso
--   No se cambia la firma ni el resultado de `professional_notice_context` ni de
--   `professional_notice_finish`: el worker anterior sigue funcionando entre la migración y el
--   reinicio. `claim` y `finish` se reemplazan con la MISMA firma.
--
-- Reglas y decisiones
--   RN-REC-01..04, RN-DAT-02 (la cola y la evidencia no guardan teléfono), DEC-040, DEC-198, DEC-200.
--
-- Clasificación de datos
--   `notice_phone` es dato personal (teléfono). Solo viaja hasta el envío.
--
-- Riesgo y recuperación
--   Columnas nuevas con valor por omisión: sin reescritura de tablas grandes. Roll-forward.

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM information_schema.tables
    WHERE table_schema = 'public' AND table_name = 'professional_notice'
  ) THEN
    RAISE EXCEPTION 'Esta migración depende de professional_notice (DEC-198); debe existir antes.';
  END IF;
  IF EXISTS (
    SELECT 1 FROM information_schema.columns
    WHERE table_schema = 'public' AND table_name = 'professional' AND column_name = 'notice_phone'
  ) THEN
    RAISE EXCEPTION 'professional.notice_phone ya existe: esta migración no puede aplicarse dos veces.';
  END IF;
END
$$;

-- ---------------------------------------------------------------------------
-- 1. Teléfono de avisos y canal
-- ---------------------------------------------------------------------------

ALTER TABLE professional
  ADD COLUMN notice_phone text,
  ADD CONSTRAINT professional_notice_phone_ck CHECK (
    notice_phone IS NULL OR notice_phone ~ '^\+[1-9][0-9]{7,14}$'
  );

COMMENT ON COLUMN professional.notice_phone IS
  'Teléfono (E.164, sin verificar) al que se avisa por WhatsApp cuando el canal de professional_notice_setting '
  'incluye WhatsApp (DEC-200). Dato personal. Nulo = sin avisos por WhatsApp.';

GRANT UPDATE (notice_phone) ON TABLE professional TO agenda_app;

ALTER TABLE professional_notice_setting
  ADD COLUMN channel text NOT NULL DEFAULT 'email',
  ADD CONSTRAINT professional_notice_setting_channel_ck CHECK (channel IN ('email', 'whatsapp', 'both'));

COMMENT ON COLUMN professional_notice_setting.channel IS
  'Por dónde recibe sus avisos: correo (por omisión), WhatsApp o ambos (DEC-200). WhatsApp solo se ofrece y '
  'se envía con la bandera APP_PROFESSIONAL_NOTICE_WHATSAPP_ENABLED encendida.';

-- La evidencia del intento puede decir «ambos».
ALTER TABLE professional_notice_attempt DROP CONSTRAINT professional_notice_attempt_channel_ck;
ALTER TABLE professional_notice_attempt
  ADD CONSTRAINT professional_notice_attempt_channel_ck CHECK (channel IN ('email', 'whatsapp', 'both'));

ALTER TABLE professional_notice
  ADD COLUMN email_sent_at    timestamptz,
  ADD COLUMN whatsapp_sent_at timestamptz;

COMMENT ON COLUMN professional_notice.email_sent_at IS
  'Cuándo salió el correo de este aviso; el reintento de «ambos» no lo repite. Solo lo escribe el worker.';
COMMENT ON COLUMN professional_notice.whatsapp_sent_at IS
  'Cuándo salió el WhatsApp de este aviso; el reintento de «ambos» no lo repite. Solo lo escribe el worker.';

-- ---------------------------------------------------------------------------
-- 2. Funciones del worker
-- ---------------------------------------------------------------------------

CREATE OR REPLACE FUNCTION professional_notice_claim(
  p_limit         integer,
  p_lease_seconds integer,
  p_max_attempts  integer,
  p_now           timestamptz DEFAULT pg_catalog.now()
)
RETURNS TABLE (notice_id uuid, claim_token uuid, attempts integer)
LANGUAGE plpgsql
VOLATILE
SECURITY DEFINER
SET search_path = ''
AS $$
#variable_conflict use_column
BEGIN
  IF p_limit IS NULL OR p_limit < 1 OR p_limit > 100 THEN
    RAISE EXCEPTION 'professional_notice_claim: p_limit fuera de rango (1-100).';
  END IF;
  IF p_lease_seconds IS NULL OR p_lease_seconds < 10 OR p_lease_seconds > 3600 THEN
    RAISE EXCEPTION 'professional_notice_claim: p_lease_seconds fuera de rango (10-3600).';
  END IF;
  IF p_max_attempts IS NULL OR p_max_attempts < 1 OR p_max_attempts > 20 THEN
    RAISE EXCEPTION 'professional_notice_claim: p_max_attempts fuera de rango (1-20).';
  END IF;

  INSERT INTO public.professional_notice
         (business_id, professional_id, kind, state_at, local_date, run_at)
  SELECT p.business_id, p.id, 'digest', p_now,
         (p_now AT TIME ZONE b.timezone)::date, p_now
    FROM public.professional p
    JOIN public.business b ON b.id = p.business_id
    LEFT JOIN public.professional_notice_setting s ON s.professional_id = p.id
   WHERE (CASE COALESCE(s.channel, 'email')
            WHEN 'email'    THEN p.notice_email IS NOT NULL
            WHEN 'whatsapp' THEN p.notice_phone IS NOT NULL
            ELSE p.notice_email IS NOT NULL OR p.notice_phone IS NOT NULL
          END)
     AND COALESCE(s.digest_enabled, true)
     AND (
       date_part('hour',   (p_now AT TIME ZONE b.timezone)::time) * 60
       + date_part('minute', (p_now AT TIME ZONE b.timezone)::time)
     ) BETWEEN
       (date_part('hour', COALESCE(s.digest_time, time '07:00')) * 60
        + date_part('minute', COALESCE(s.digest_time, time '07:00')))
       AND
       (date_part('hour', COALESCE(s.digest_time, time '07:00')) * 60
        + date_part('minute', COALESCE(s.digest_time, time '07:00')) + 180)
  ON CONFLICT (professional_id, local_date) WHERE kind = 'digest' DO NOTHING;

  UPDATE public.professional_notice n
     SET status = 'failed', claim_token = NULL, lease_expires_at = NULL,
         outcome_code = 'lease_expired', finished_at = p_now
   WHERE n.status = 'processing' AND n.lease_expires_at <= p_now AND n.attempts >= p_max_attempts;

  RETURN QUERY
  WITH due AS (
    SELECT n.id
      FROM public.professional_notice n
     WHERE (n.status = 'pending' AND n.run_at <= p_now)
        OR (n.status = 'processing' AND n.lease_expires_at <= p_now)
     ORDER BY n.run_at, n.created_at
     LIMIT p_limit
       FOR UPDATE OF n SKIP LOCKED
  )
  UPDATE public.professional_notice n
     SET status = 'processing',
         claim_token = pg_catalog.gen_random_uuid(),
         lease_expires_at = p_now + pg_catalog.make_interval(secs => p_lease_seconds),
         attempts = n.attempts + 1,
         updated_at = p_now
    FROM due
   WHERE n.id = due.id
  RETURNING n.id, n.claim_token, n.attempts;
END;
$$;

-- Datos de entrega de UN aviso reclamado (canal, teléfono y qué canal ya salió). Aparte de
-- `professional_notice_context` para no cambiar su resultado mientras corre el worker anterior.
CREATE FUNCTION professional_notice_delivery(p_notice_id uuid, p_claim_token uuid)
RETURNS TABLE (
  channel         text,
  recipient_phone text,
  email_sent      boolean,
  whatsapp_sent   boolean
)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT COALESCE(s.channel, 'email'), p.notice_phone,
         n.email_sent_at IS NOT NULL, n.whatsapp_sent_at IS NOT NULL
    FROM public.professional_notice n
    JOIN public.professional p ON p.business_id = n.business_id AND p.id = n.professional_id
    LEFT JOIN public.professional_notice_setting s ON s.professional_id = n.professional_id
   WHERE n.id = p_notice_id AND n.claim_token = p_claim_token AND n.status = 'processing';
$$;

REVOKE ALL     ON FUNCTION professional_notice_delivery(uuid, uuid) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION professional_notice_delivery(uuid, uuid) TO agenda_worker;

COMMENT ON FUNCTION professional_notice_delivery(uuid, uuid) IS
  'Canal, teléfono y canales ya enviados de UN aviso reclamado; exige su claim_token vigente. El teléfono '
  'solo se lee para ese envío (RN-DAT-02). Exclusivo de agenda_worker.';

-- Marca un canal como enviado en cuanto sale, para que un reintento no lo repita.
CREATE FUNCTION professional_notice_channel_sent(
  p_notice_id   uuid,
  p_claim_token uuid,
  p_channel     text,
  p_now         timestamptz DEFAULT pg_catalog.now()
)
RETURNS boolean
LANGUAGE plpgsql
VOLATILE
SECURITY DEFINER
SET search_path = ''
AS $$
BEGIN
  IF p_channel NOT IN ('email', 'whatsapp') THEN
    RAISE EXCEPTION 'professional_notice_channel_sent: canal inválido %.', p_channel;
  END IF;
  UPDATE public.professional_notice
     SET email_sent_at    = CASE WHEN p_channel = 'email'    THEN COALESCE(email_sent_at, p_now)    ELSE email_sent_at END,
         whatsapp_sent_at = CASE WHEN p_channel = 'whatsapp' THEN COALESCE(whatsapp_sent_at, p_now) ELSE whatsapp_sent_at END
   WHERE id = p_notice_id AND claim_token = p_claim_token AND status = 'processing';
  RETURN FOUND;
END;
$$;

REVOKE ALL     ON FUNCTION professional_notice_channel_sent(uuid, uuid, text, timestamptz) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION professional_notice_channel_sent(uuid, uuid, text, timestamptz) TO agenda_worker;

COMMENT ON FUNCTION professional_notice_channel_sent(uuid, uuid, text, timestamptz) IS
  'Marca el correo o el WhatsApp de un aviso reclamado como enviado; exige su claim_token vigente. '
  'Exclusivo de agenda_worker.';

CREATE OR REPLACE FUNCTION professional_notice_finish(
  p_notice_id     uuid,
  p_claim_token   uuid,
  p_outcome       text,
  p_code          text DEFAULT NULL,
  p_retry_seconds integer DEFAULT NULL,
  p_max_attempts  integer DEFAULT 5,
  p_now           timestamptz DEFAULT pg_catalog.now()
)
RETURNS boolean
LANGUAGE plpgsql
VOLATILE
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_notice  public.professional_notice%ROWTYPE;
  v_attempt text;
  v_channel text;
BEGIN
  IF p_outcome NOT IN ('sent', 'skipped', 'retry', 'permanent') THEN
    RAISE EXCEPTION 'professional_notice_finish: resultado inválido %.', p_outcome;
  END IF;

  SELECT * INTO v_notice
    FROM public.professional_notice
   WHERE id = p_notice_id AND claim_token = p_claim_token AND status = 'processing'
   FOR UPDATE;
  IF NOT FOUND THEN
    RETURN false;
  END IF;

  -- La evidencia dice por qué canal(es) se intentaba: el de la preferencia vigente.
  SELECT COALESCE(s.channel, 'email') INTO v_channel
    FROM public.professional_notice_setting s
   WHERE s.professional_id = v_notice.professional_id;
  v_channel := COALESCE(v_channel, 'email');

  IF p_outcome = 'sent' THEN
    v_attempt := 'sent';
    UPDATE public.professional_notice
       SET status = 'sent', claim_token = NULL, lease_expires_at = NULL,
           outcome_code = NULL, finished_at = p_now
     WHERE id = v_notice.id;
  ELSIF p_outcome = 'skipped' THEN
    v_attempt := 'skipped';
    UPDATE public.professional_notice
       SET status = 'skipped', claim_token = NULL, lease_expires_at = NULL,
           outcome_code = p_code, finished_at = p_now
     WHERE id = v_notice.id;
  ELSIF p_outcome = 'retry' AND v_notice.attempts < COALESCE(p_max_attempts, 5) THEN
    v_attempt := 'retry';
    UPDATE public.professional_notice
       SET status = 'pending', claim_token = NULL, lease_expires_at = NULL,
           run_at = p_now + pg_catalog.make_interval(secs => COALESCE(p_retry_seconds, 60)),
           outcome_code = p_code
     WHERE id = v_notice.id;
  ELSE
    v_attempt := 'failed';
    UPDATE public.professional_notice
       SET status = 'failed', claim_token = NULL, lease_expires_at = NULL,
           outcome_code = p_code, finished_at = p_now
     WHERE id = v_notice.id;
  END IF;

  INSERT INTO public.professional_notice_attempt
         (business_id, notice_id, attempt_no, channel, outcome, error_code, created_at)
  VALUES (v_notice.business_id, v_notice.id, v_notice.attempts, v_channel, v_attempt,
          CASE WHEN v_attempt = 'sent' THEN NULL ELSE p_code END, p_now);

  RETURN true;
END;
$$;
