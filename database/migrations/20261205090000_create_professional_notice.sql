-- Propósito
--   Issue #887 (DEC-198): avisos y recordatorios por correo a quien atiende.
--   Hasta ahora solo el cliente recibía correos. Esta migración agrega:
--     1. `professional.notice_email`: el correo al que se le avisa.
--     2. `professional_notice_setting`: qué avisos quiere cada profesional.
--     3. `professional_notice_template`: texto propio (asunto y cuerpo) por
--        negocio y tipo de aviso; sin fila rige el texto de fábrica.
--     4. `professional_notice` (+ `_attempt`): cola hermana de `appointment_notice`.
--     5. Funciones del worker (SECURITY DEFINER), como `notice_*`.
--
-- Por qué una cola aparte
--   El resumen diario no pertenece a ningún turno (`appointment_notice` exige
--   `appointment_id`), y `notice_claim/context/finish` y su índice único están
--   hechos a la medida del CLIENTE. Una cola hermana deja intactos los avisos y
--   recordatorios al cliente (DEC-142, DEC-144, DEC-174).
--
-- Reglas y decisiones
--   RN-REC-01..04 (sin duplicados, estado vigente, evidencia sin datos de
--   contacto), RN-TEN-01, RN-DAT-02, DEC-040 (el worker solo ejecuta funciones),
--   DEC-036 (roll-forward) y DEC-198.
--
-- Clasificación de datos
--   `notice_email` es dato personal (correo). La cola y su evidencia no guardan
--   correo, teléfono ni nombres: el worker los lee en el momento del envío.
--
-- Riesgo y recuperación
--   Tablas y columna nuevas: sin reescritura de tablas existentes. Roll-forward.

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM information_schema.tables
    WHERE table_schema = 'public' AND table_name = 'appointment_notice'
  ) OR NOT EXISTS (
    SELECT 1 FROM information_schema.tables
    WHERE table_schema = 'public' AND table_name = 'professional'
  ) THEN
    RAISE EXCEPTION
      'Esta migración depende de appointment_notice y professional; deben existir antes.';
  END IF;
  IF EXISTS (
    SELECT 1 FROM information_schema.tables
    WHERE table_schema = 'public' AND table_name = 'professional_notice'
  ) THEN
    RAISE EXCEPTION 'professional_notice ya existe: esta migración no puede aplicarse dos veces.';
  END IF;
END
$$;

-- ---------------------------------------------------------------------------
-- 1. Correo de avisos del profesional
-- ---------------------------------------------------------------------------

ALTER TABLE professional
  ADD COLUMN notice_email text,
  ADD CONSTRAINT professional_notice_email_ck CHECK (
    notice_email IS NULL OR (
      notice_email = lower(notice_email)
      AND notice_email LIKE '_%@_%._%'
      AND char_length(notice_email) <= 254
    )
  );

COMMENT ON COLUMN professional.notice_email IS
  'Correo al que se le avisa de reservas, cancelaciones, cambios de hora, resumen del día y aviso '
  'previo (DEC-198). Dato personal. Nulo = sin avisos: el worker no envía nada sin él.';

GRANT UPDATE (notice_email) ON TABLE professional TO agenda_app;

-- ---------------------------------------------------------------------------
-- 2. Preferencias de avisos por profesional
-- ---------------------------------------------------------------------------

CREATE TABLE professional_notice_setting (
  professional_id    uuid        NOT NULL,
  business_id        uuid        NOT NULL,
  notify_new         boolean     NOT NULL DEFAULT true,
  notify_cancelled   boolean     NOT NULL DEFAULT true,
  notify_rescheduled boolean     NOT NULL DEFAULT true,
  digest_enabled     boolean     NOT NULL DEFAULT true,
  digest_time        time        NOT NULL DEFAULT '07:00',
  lead_enabled       boolean     NOT NULL DEFAULT true,
  lead_minutes       smallint    NOT NULL DEFAULT 30,
  created_at         timestamptz NOT NULL DEFAULT now(),
  updated_at         timestamptz NOT NULL DEFAULT now(),

  CONSTRAINT professional_notice_setting_pk PRIMARY KEY (professional_id),
  CONSTRAINT professional_notice_setting_professional_fk FOREIGN KEY (business_id, professional_id)
    REFERENCES professional (business_id, id) ON DELETE RESTRICT,
  CONSTRAINT professional_notice_setting_lead_ck CHECK (lead_minutes IN (15, 30, 60, 120)),
  -- La hora del resumen va en cuartos de hora: sin segundos ni minutos sueltos.
  CONSTRAINT professional_notice_setting_digest_time_ck CHECK (
    date_part('minute', digest_time)::int % 15 = 0 AND date_part('second', digest_time) = 0
  )
);

COMMENT ON TABLE professional_notice_setting IS
  'Qué avisos por correo quiere cada profesional (DEC-198). Sin fila rigen los valores por defecto '
  '(todo activo, resumen a las 7:00, aviso previo de 30 min): no se envía nada mientras falte '
  'professional.notice_email. Propietario funcional: negocio.';

CREATE TRIGGER professional_notice_setting_set_updated_at
  BEFORE UPDATE ON professional_notice_setting
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE professional_notice_setting ENABLE ROW LEVEL SECURITY;
ALTER TABLE professional_notice_setting FORCE  ROW LEVEL SECURITY;

CREATE POLICY professional_notice_setting_all_admin_policy ON professional_notice_setting
  FOR ALL TO agenda_owner USING (true) WITH CHECK (true);
CREATE POLICY professional_notice_setting_select_tenant_policy ON professional_notice_setting
  FOR SELECT TO agenda_app USING (business_id = current_setting('app.business_id')::uuid);
CREATE POLICY professional_notice_setting_insert_tenant_policy ON professional_notice_setting
  FOR INSERT TO agenda_app WITH CHECK (business_id = current_setting('app.business_id')::uuid);
CREATE POLICY professional_notice_setting_update_tenant_policy ON professional_notice_setting
  FOR UPDATE TO agenda_app
  USING      (business_id = current_setting('app.business_id')::uuid)
  WITH CHECK (business_id = current_setting('app.business_id')::uuid);

GRANT SELECT, INSERT, UPDATE ON TABLE professional_notice_setting TO agenda_app;

-- ---------------------------------------------------------------------------
-- 3. Plantillas propias por negocio
-- ---------------------------------------------------------------------------

CREATE TABLE professional_notice_template (
  business_id uuid        NOT NULL,
  kind        text        NOT NULL,
  subject     text        NOT NULL,
  body        text        NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),

  CONSTRAINT professional_notice_template_pk PRIMARY KEY (business_id, kind),
  CONSTRAINT professional_notice_template_business_fk FOREIGN KEY (business_id)
    REFERENCES business (id) ON DELETE RESTRICT,
  CONSTRAINT professional_notice_template_kind_ck
    CHECK (kind IN ('new', 'cancelled', 'rescheduled', 'reminder', 'digest')),
  CONSTRAINT professional_notice_template_subject_ck
    CHECK (btrim(subject) <> '' AND char_length(subject) <= 150),
  CONSTRAINT professional_notice_template_body_ck
    CHECK (btrim(body) <> '' AND char_length(body) <= 1000)
);

COMMENT ON TABLE professional_notice_template IS
  'Texto propio (asunto y cuerpo, con marcadores {cliente} {servicio} {hora} {fecha} {profesional}) '
  'del aviso al profesional (DEC-198). Sin fila rige el texto de fábrica; borrar la fila lo restaura. '
  'El color, el logo y la estructura del correo no se editan: salen de la marca del negocio.';

CREATE TRIGGER professional_notice_template_set_updated_at
  BEFORE UPDATE ON professional_notice_template
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE professional_notice_template ENABLE ROW LEVEL SECURITY;
ALTER TABLE professional_notice_template FORCE  ROW LEVEL SECURITY;

CREATE POLICY professional_notice_template_all_admin_policy ON professional_notice_template
  FOR ALL TO agenda_owner USING (true) WITH CHECK (true);
CREATE POLICY professional_notice_template_select_tenant_policy ON professional_notice_template
  FOR SELECT TO agenda_app USING (business_id = current_setting('app.business_id')::uuid);
CREATE POLICY professional_notice_template_insert_tenant_policy ON professional_notice_template
  FOR INSERT TO agenda_app WITH CHECK (business_id = current_setting('app.business_id')::uuid);
CREATE POLICY professional_notice_template_update_tenant_policy ON professional_notice_template
  FOR UPDATE TO agenda_app
  USING      (business_id = current_setting('app.business_id')::uuid)
  WITH CHECK (business_id = current_setting('app.business_id')::uuid);
CREATE POLICY professional_notice_template_delete_tenant_policy ON professional_notice_template
  FOR DELETE TO agenda_app USING (business_id = current_setting('app.business_id')::uuid);

GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE professional_notice_template TO agenda_app;

-- ---------------------------------------------------------------------------
-- 4. Cola de avisos al profesional
-- ---------------------------------------------------------------------------

CREATE TABLE professional_notice (
  id               uuid        NOT NULL DEFAULT gen_random_uuid(),
  business_id      uuid        NOT NULL,
  professional_id  uuid        NOT NULL,
  appointment_id   uuid,
  kind             text        NOT NULL,
  status           text        NOT NULL DEFAULT 'pending',
  -- Para un recordatorio: el instante del turno con el que se programó. Para el
  -- resto, el instante en que se encoló.
  state_at         timestamptz NOT NULL,
  -- Solo el resumen diario: el día local del negocio que resume.
  local_date       date,
  attempts         integer     NOT NULL DEFAULT 0,
  run_at           timestamptz NOT NULL DEFAULT now(),
  claim_token      uuid,
  lease_expires_at timestamptz,
  outcome_code     text,
  finished_at      timestamptz,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now(),

  CONSTRAINT professional_notice_pk PRIMARY KEY (id),
  CONSTRAINT professional_notice_business_id_id_uk UNIQUE (business_id, id),
  CONSTRAINT professional_notice_professional_fk FOREIGN KEY (business_id, professional_id)
    REFERENCES professional (business_id, id) ON DELETE RESTRICT,
  CONSTRAINT professional_notice_appointment_fk FOREIGN KEY (business_id, appointment_id)
    REFERENCES appointment (business_id, id) ON DELETE RESTRICT,

  CONSTRAINT professional_notice_kind_ck
    CHECK (kind IN ('new', 'cancelled', 'rescheduled', 'reminder', 'digest')),
  CONSTRAINT professional_notice_status_ck
    CHECK (status IN ('pending', 'processing', 'sent', 'skipped', 'failed')),
  CONSTRAINT professional_notice_attempts_ck CHECK (attempts >= 0),
  CONSTRAINT professional_notice_outcome_code_ck
    CHECK (outcome_code IS NULL OR outcome_code ~ '^[a-z0-9_]{1,40}$'),
  -- El resumen es del día, no de un turno; todo lo demás es de un turno.
  CONSTRAINT professional_notice_shape_ck CHECK (
    (kind = 'digest' AND appointment_id IS NULL AND local_date IS NOT NULL)
    OR (kind <> 'digest' AND appointment_id IS NOT NULL AND local_date IS NULL)
  ),
  CONSTRAINT professional_notice_claim_ck CHECK (
    (status = 'processing' AND claim_token IS NOT NULL AND lease_expires_at IS NOT NULL)
    OR (status <> 'processing' AND claim_token IS NULL AND lease_expires_at IS NULL)
  ),
  CONSTRAINT professional_notice_finished_ck CHECK (
    (status IN ('sent', 'skipped', 'failed')) = (finished_at IS NOT NULL)
  )
);

COMMENT ON TABLE professional_notice IS
  'Cola de avisos por correo al profesional (DEC-198): reserva nueva, cancelación y cambio de hora '
  'hechos por el cliente, aviso previo por turno y resumen diario. Se escribe en la transacción que '
  'cambia el turno (o la crea el worker, para el resumen) y la consume el worker con lease y cierre '
  'por CAS. Sin correo ni nombres (RN-DAT-02); los terminados quedan como evidencia (RN-REC-04).';

-- RN-REC-01: a lo sumo un aviso pendiente de cada clase por turno.
CREATE UNIQUE INDEX professional_notice_pending_uk
  ON professional_notice (professional_id, appointment_id, kind)
  WHERE status = 'pending' AND appointment_id IS NOT NULL;

-- Un resumen por profesional y día local, sea cual sea su desenlace: un reintento
-- del worker o dos workers nunca duplican el resumen.
CREATE UNIQUE INDEX professional_notice_digest_uk
  ON professional_notice (professional_id, local_date)
  WHERE kind = 'digest';

CREATE INDEX idx_professional_notice_due
  ON professional_notice (run_at) WHERE status = 'pending';
CREATE INDEX idx_professional_notice_lease
  ON professional_notice (lease_expires_at) WHERE status = 'processing';
CREATE INDEX idx_professional_notice_appointment
  ON professional_notice (business_id, appointment_id) WHERE appointment_id IS NOT NULL;

CREATE TRIGGER professional_notice_set_updated_at
  BEFORE UPDATE ON professional_notice
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE professional_notice ENABLE ROW LEVEL SECURITY;
ALTER TABLE professional_notice FORCE  ROW LEVEL SECURITY;

CREATE POLICY professional_notice_all_admin_policy ON professional_notice
  FOR ALL TO agenda_owner USING (true) WITH CHECK (true);
CREATE POLICY professional_notice_select_tenant_policy ON professional_notice
  FOR SELECT TO agenda_app USING (business_id = current_setting('app.business_id')::uuid);
CREATE POLICY professional_notice_insert_tenant_policy ON professional_notice
  FOR INSERT TO agenda_app WITH CHECK (business_id = current_setting('app.business_id')::uuid);
CREATE POLICY professional_notice_update_tenant_policy ON professional_notice
  FOR UPDATE TO agenda_app
  USING      (business_id = current_setting('app.business_id')::uuid)
  WITH CHECK (business_id = current_setting('app.business_id')::uuid);

-- La aplicación solo encola y reprograma: no fija estado, resultado ni reclamación.
GRANT SELECT ON TABLE professional_notice TO agenda_app;
GRANT INSERT (business_id, professional_id, appointment_id, kind, state_at, run_at)
  ON TABLE professional_notice TO agenda_app;
GRANT UPDATE (state_at, run_at) ON TABLE professional_notice TO agenda_app;

CREATE TABLE professional_notice_attempt (
  id          uuid        NOT NULL DEFAULT gen_random_uuid(),
  business_id uuid        NOT NULL,
  notice_id   uuid        NOT NULL,
  attempt_no  integer     NOT NULL,
  channel     text        NOT NULL,
  outcome     text        NOT NULL,
  error_code  text,
  created_at  timestamptz NOT NULL DEFAULT now(),

  CONSTRAINT professional_notice_attempt_pk PRIMARY KEY (id),
  CONSTRAINT professional_notice_attempt_notice_fk FOREIGN KEY (business_id, notice_id)
    REFERENCES professional_notice (business_id, id) ON DELETE RESTRICT,
  CONSTRAINT professional_notice_attempt_no_uk UNIQUE (notice_id, attempt_no),
  CONSTRAINT professional_notice_attempt_no_ck CHECK (attempt_no >= 1),
  CONSTRAINT professional_notice_attempt_channel_ck CHECK (channel IN ('email', 'whatsapp')),
  CONSTRAINT professional_notice_attempt_outcome_ck
    CHECK (outcome IN ('sent', 'retry', 'failed', 'skipped')),
  CONSTRAINT professional_notice_attempt_error_code_ck
    CHECK (error_code IS NULL OR error_code ~ '^[a-z0-9_]{1,40}$')
);

COMMENT ON TABLE professional_notice_attempt IS
  'Evidencia técnica de cada intento de envío de un aviso al profesional (RN-REC-04). Sin correo, '
  'teléfono ni nombres (RN-DAT-02). La escribe solo professional_notice_finish.';

CREATE INDEX idx_professional_notice_attempt_notice
  ON professional_notice_attempt (business_id, notice_id);

ALTER TABLE professional_notice_attempt ENABLE ROW LEVEL SECURITY;
ALTER TABLE professional_notice_attempt FORCE  ROW LEVEL SECURITY;

CREATE POLICY professional_notice_attempt_all_admin_policy ON professional_notice_attempt
  FOR ALL TO agenda_owner USING (true) WITH CHECK (true);
CREATE POLICY professional_notice_attempt_select_tenant_policy ON professional_notice_attempt
  FOR SELECT TO agenda_app USING (business_id = current_setting('app.business_id')::uuid);

GRANT SELECT ON TABLE professional_notice_attempt TO agenda_app;

-- ---------------------------------------------------------------------------
-- 5. Funciones del worker (SECURITY DEFINER, sin contexto de tenant)
-- ---------------------------------------------------------------------------

-- 5.1 Reclamo con lease. Antes de reclamar, programa el resumen del día de cada
-- profesional que ya llegó a su hora (en la zona del negocio) y tiene correo: no
-- hace falta otro planificador. Solo se programa dentro de las 3 horas siguientes
-- a la hora elegida: un worker caído todo el día no manda a las 4 p. m. el
-- resumen de las 7 a. m. El resumen de un día ya programado no se repite
-- (professional_notice_digest_uk).
CREATE FUNCTION professional_notice_claim(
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
   WHERE p.notice_email IS NOT NULL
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

REVOKE ALL     ON FUNCTION professional_notice_claim(integer, integer, integer, timestamptz) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION professional_notice_claim(integer, integer, integer, timestamptz) TO agenda_worker;

COMMENT ON FUNCTION professional_notice_claim(integer, integer, integer, timestamptz) IS
  'Programa los resúmenes diarios vencidos y reclama con lease (SKIP LOCKED) los avisos al profesional '
  'pending vencidos o processing con lease vencido; cierra como failed los que agotaron intentos. '
  'Exclusivo de agenda_worker.';

-- 5.2 Contexto de UN aviso reclamado, con el estado VIGENTE del turno
-- (RN-REC-03). `enabled` ya trae la preferencia que corresponde al tipo de aviso
-- (sin fila, la de fábrica: activo). El correo del profesional viaja solo hasta
-- el envío (RN-DAT-02).
CREATE FUNCTION professional_notice_context(p_notice_id uuid, p_claim_token uuid)
RETURNS TABLE (
  kind                  text,
  state_at              timestamptz,
  local_date            date,
  appointment_status    text,
  starts_at             timestamptz,
  attendee_name         text,
  service_name          text,
  professional_name     text,
  recipient_email       text,
  business_name         text,
  business_timezone     text,
  brand_accent          text,
  public_slug           text,
  logo_updated_at       timestamptz,
  enabled               boolean,
  lead_minutes          smallint,
  template_subject      text,
  template_body         text
)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT n.kind, n.state_at, n.local_date, a.status, a.starts_at,
         a.attendee_name, a.service_name_snapshot, p.full_name, p.notice_email,
         b.name, b.timezone, b.brand_accent, b.public_slug,
         (SELECT l.updated_at FROM public.business_logo l WHERE l.business_id = b.id),
         CASE n.kind
           WHEN 'new'         THEN COALESCE(s.notify_new, true)
           WHEN 'cancelled'   THEN COALESCE(s.notify_cancelled, true)
           WHEN 'rescheduled' THEN COALESCE(s.notify_rescheduled, true)
           WHEN 'reminder'    THEN COALESCE(s.lead_enabled, true)
           ELSE COALESCE(s.digest_enabled, true)
         END,
         COALESCE(s.lead_minutes, 30::smallint),
         t.subject, t.body
    FROM public.professional_notice n
    JOIN public.professional p ON p.business_id = n.business_id AND p.id = n.professional_id
    JOIN public.business b ON b.id = n.business_id
    LEFT JOIN public.appointment a ON a.business_id = n.business_id AND a.id = n.appointment_id
    LEFT JOIN public.professional_notice_setting s ON s.professional_id = n.professional_id
    LEFT JOIN public.professional_notice_template t
           ON t.business_id = n.business_id AND t.kind = n.kind
   WHERE n.id = p_notice_id AND n.claim_token = p_claim_token AND n.status = 'processing';
$$;

REVOKE ALL     ON FUNCTION professional_notice_context(uuid, uuid) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION professional_notice_context(uuid, uuid) TO agenda_worker;

COMMENT ON FUNCTION professional_notice_context(uuid, uuid) IS
  'Datos mínimos para redactar y enviar UN aviso al profesional; exige su claim_token vigente, así '
  'que no sirve para leer turnos arbitrarios. Incluye el correo del profesional y el nombre del '
  'cliente solo para ese envío (RN-DAT-02). Exclusivo de agenda_worker.';

-- 5.3 Turnos confirmados del día que resume un resumen diario, en orden.
CREATE FUNCTION professional_notice_digest_items(p_notice_id uuid, p_claim_token uuid)
RETURNS TABLE (starts_at timestamptz, service_name text, attendee_name text)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT a.starts_at, a.service_name_snapshot, a.attendee_name
    FROM public.professional_notice n
    JOIN public.business b ON b.id = n.business_id
    JOIN public.appointment a
      ON a.business_id = n.business_id AND a.professional_id = n.professional_id
   WHERE n.id = p_notice_id AND n.claim_token = p_claim_token AND n.status = 'processing'
     AND n.kind = 'digest'
     AND a.status = 'confirmed'
     AND (a.starts_at AT TIME ZONE b.timezone)::date = n.local_date
   ORDER BY a.starts_at;
$$;

REVOKE ALL     ON FUNCTION professional_notice_digest_items(uuid, uuid) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION professional_notice_digest_items(uuid, uuid) TO agenda_worker;

COMMENT ON FUNCTION professional_notice_digest_items(uuid, uuid) IS
  'Turnos confirmados del día local que resume UN resumen diario reclamado. Exclusivo de agenda_worker.';

-- 5.4 Cierre por CAS sobre claim_token, con evidencia del intento.
CREATE FUNCTION professional_notice_finish(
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
  VALUES (v_notice.business_id, v_notice.id, v_notice.attempts, 'email', v_attempt,
          CASE WHEN v_attempt = 'sent' THEN NULL ELSE p_code END, p_now);

  RETURN true;
END;
$$;

REVOKE ALL     ON FUNCTION professional_notice_finish(uuid, uuid, text, text, integer, integer, timestamptz) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION professional_notice_finish(uuid, uuid, text, text, integer, integer, timestamptz) TO agenda_worker;

COMMENT ON FUNCTION professional_notice_finish(uuid, uuid, text, text, integer, integer, timestamptz) IS
  'Cierra un aviso al profesional con CAS sobre su claim_token y deja la evidencia del intento sin '
  'datos de contacto (RN-REC-04). Exclusivo de agenda_worker.';
