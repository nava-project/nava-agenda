-- Propósito
--   Issue #893 (DEC-201): registro por invitación v2. Sobre `signup_invite`
--   (#889, DEC-199) agrega:
--     1. `signup_invite.account_type`: la invitación dice si crea una cuenta
--        `empresa` (con equipo) o `independiente` (un negocio de una persona,
--        con su ficha de profesional vinculada).
--     2. `staff_user.email_verified_at`: el correo también puede quedar
--        verificado (el teléfono ya tenía `phone_verified_at`).
--     3. `signup_challenge`: el código de 6 dígitos que se verifica ANTES de
--        crear la cuenta. Guarda solo HMAC (código y contacto); la invitación
--        se gasta únicamente al verificarlo.
--     4. Se retira `business.company_name` (el campo «Empresa» se quitó del
--        formulario).
--   Reemplaza `signup_invite_create`, `signup_invite_is_valid` y
--   `signup_invite_redeem`: la API y el comando interno se despliegan juntos.
--
-- Reglas y decisiones
--   RN-TEN-01, RN-TEN-02, RN-DAT-01, RN-DAT-02, DEC-040, DEC-036 (roll-forward),
--   DEC-062 (código HMAC), DEC-134 (roles), DEC-178 (vigencia, intentos y
--   límites del código) y DEC-199/DEC-201.
--
-- Decisiones de diseño
--   * El servidor NO guarda el formulario entre «Enviar código» y la
--     verificación: el navegador lo conserva y lo reenvía junto con el código.
--     La tabla solo tiene hashes, así que no hay contraseña ni datos
--     personales en reposo antes de que exista la cuenta.
--   * El HMAC del código y del contacto los calcula la API con el secreto de
--     despliegue (DEC-062); la base solo los compara. El código se ata al token
--     de la invitación y al contacto: no sirve en otra invitación ni para otro
--     correo u otro número.
--   * El código vigente es el de la solicitud más reciente de esa invitación y
--     ese contacto: pedir otro invalida el anterior sin escribir en él.
--   * Un intento fallido incrementa `attempts` aunque la función devuelva sin
--     error: por eso `signup_invite_redeem` NO usa excepciones para el código.
--
-- Clasificación de datos
--   `signup_challenge` no guarda datos personales en claro: `contact_hash` y
--   `code_hash` son HMAC-SHA256. Retención: el worker purga los vencidos.
--
-- Riesgo y recuperación
--   `DROP COLUMN business.company_name` es destructivo y deliberado (pedido
--   explícito de la propietaria; las cuentas de prueba que lo tenían ya se
--   borraron). Roll-forward: no existe `down`.

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM information_schema.tables
    WHERE table_schema = 'public' AND table_name = 'signup_invite'
  ) THEN
    RAISE EXCEPTION 'Esta migración depende de signup_invite (20261205120000); debe existir antes.';
  END IF;
  IF EXISTS (
    SELECT 1 FROM information_schema.tables
    WHERE table_schema = 'public' AND table_name = 'signup_challenge'
  ) THEN
    RAISE EXCEPTION 'signup_challenge ya existe: esta migración no puede aplicarse dos veces.';
  END IF;
END
$$;

-- ---------------------------------------------------------------------------
-- 1. Tipo de la invitación
-- ---------------------------------------------------------------------------

ALTER TABLE signup_invite
  ADD COLUMN account_type text NOT NULL DEFAULT 'empresa',
  ADD CONSTRAINT signup_invite_account_type_ck CHECK (account_type IN ('empresa', 'independiente'));

COMMENT ON COLUMN signup_invite.account_type IS
  'Tipo de cuenta que crea la invitación (DEC-201): empresa (rol empresa) o independiente (rol independiente y una ficha de profesional vinculada).';

-- ---------------------------------------------------------------------------
-- 2. Correo verificado
-- ---------------------------------------------------------------------------

ALTER TABLE staff_user ADD COLUMN email_verified_at timestamptz;

COMMENT ON COLUMN staff_user.email_verified_at IS
  'Cuándo se verificó el correo con un código (DEC-201). Se anula si el correo cambia.';

CREATE FUNCTION staff_user_reset_email_verification()
RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog
AS $$
BEGIN
  IF NEW.email IS DISTINCT FROM OLD.email THEN
    NEW.email_verified_at := NULL;
  END IF;
  RETURN NEW;
END;
$$;

REVOKE ALL     ON FUNCTION staff_user_reset_email_verification() FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION staff_user_reset_email_verification() TO agenda_app;

COMMENT ON FUNCTION staff_user_reset_email_verification() IS
  'Anula email_verified_at cuando email cambia de valor (DDL-INT-05): un correo nuevo no hereda la verificación del anterior.';

CREATE TRIGGER staff_user_reset_email_verification_trg
  BEFORE UPDATE OF email ON staff_user
  FOR EACH ROW EXECUTE FUNCTION staff_user_reset_email_verification();

-- ---------------------------------------------------------------------------
-- 3. Fuera «Empresa»
-- ---------------------------------------------------------------------------

ALTER TABLE business DROP COLUMN company_name;

-- ---------------------------------------------------------------------------
-- 4. Reto de verificación del registro
-- ---------------------------------------------------------------------------

CREATE TABLE signup_challenge (
  id           uuid        NOT NULL DEFAULT gen_random_uuid(),
  invite_id    uuid        NOT NULL,
  channel      text        NOT NULL,
  contact_hash text        NOT NULL,
  code_hash    text        NOT NULL,
  attempts     integer     NOT NULL DEFAULT 0,
  created_at   timestamptz NOT NULL DEFAULT now(),
  expires_at   timestamptz NOT NULL,
  consumed_at  timestamptz,
  CONSTRAINT signup_challenge_pk PRIMARY KEY (id),
  CONSTRAINT signup_challenge_invite_fk FOREIGN KEY (invite_id)
    REFERENCES signup_invite (id) ON DELETE RESTRICT,
  CONSTRAINT signup_challenge_channel_ck CHECK (channel IN ('email', 'whatsapp')),
  CONSTRAINT signup_challenge_contact_hash_ck CHECK (contact_hash ~ '^[0-9a-f]{64}$'),
  CONSTRAINT signup_challenge_code_hash_ck CHECK (code_hash ~ '^[0-9a-f]{64}$'),
  CONSTRAINT signup_challenge_attempts_ck CHECK (attempts >= 0),
  CONSTRAINT signup_challenge_expires_at_ck CHECK (expires_at > created_at),
  CONSTRAINT signup_challenge_consumed_at_ck CHECK (consumed_at IS NULL OR consumed_at >= created_at)
);

COMMENT ON TABLE signup_challenge IS
  'Código de 6 dígitos que se verifica antes de crear la cuenta de una invitación (DEC-201). Propietario funcional: '
  'plataforma (todavía no existe el negocio). Retención: hasta expires_at más una hora; el worker purga. '
  'Clasificación: secreto. contact_hash y code_hash son HMAC-SHA256 con el secreto de despliegue (DEC-062): '
  'el contacto y el código nunca se guardan en claro. Sin acceso directo para agenda_app: solo funciones SECURITY DEFINER.';

CREATE INDEX idx_signup_challenge_invite_contact_created
  ON signup_challenge (invite_id, contact_hash, created_at DESC);
CREATE INDEX idx_signup_challenge_expires_at ON signup_challenge (expires_at);

ALTER TABLE signup_challenge ENABLE ROW LEVEL SECURITY;
ALTER TABLE signup_challenge FORCE  ROW LEVEL SECURITY;
CREATE POLICY signup_challenge_all_admin_policy ON signup_challenge
  FOR ALL TO agenda_owner USING (true) WITH CHECK (true);

-- ---------------------------------------------------------------------------
-- 5. Funciones
-- ---------------------------------------------------------------------------

DROP FUNCTION signup_invite_create(text, integer);
DROP FUNCTION signup_invite_is_valid(text);
DROP FUNCTION signup_invite_redeem(text, text, text, text, text, text, text, text, text, bytea);

-- Crea una invitación con su tipo. La llama el comando interno con el rol del worker.
CREATE FUNCTION signup_invite_create(p_token_hash text, p_hours integer, p_account_type text)
RETURNS timestamptz
LANGUAGE plpgsql
VOLATILE
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_expires timestamptz;
BEGIN
  IF p_token_hash IS NULL OR p_token_hash !~ '^[0-9a-f]{64}$' THEN
    RAISE EXCEPTION 'signup_invite_create: token_hash debe ser SHA-256 en hexadecimal.';
  END IF;
  IF p_hours IS NULL OR p_hours < 1 OR p_hours > 24 THEN
    RAISE EXCEPTION 'signup_invite_create: las horas deben estar entre 1 y 24.';
  END IF;
  IF p_account_type IS NULL OR p_account_type NOT IN ('empresa', 'independiente') THEN
    RAISE EXCEPTION 'signup_invite_create: el tipo debe ser empresa o independiente.';
  END IF;
  v_expires := pg_catalog.now() + pg_catalog.make_interval(hours => p_hours);
  INSERT INTO public.signup_invite (token_hash, expires_at, account_type)
  VALUES (p_token_hash, v_expires, p_account_type);
  RETURN v_expires;
END;
$$;

REVOKE ALL     ON FUNCTION signup_invite_create(text, integer, text) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION signup_invite_create(text, integer, text) TO agenda_worker;

COMMENT ON FUNCTION signup_invite_create(text, integer, text) IS
  'Crea una invitación de registro con su vencimiento (1–24 h) y su tipo. Exclusivo de agenda_worker (comando interno).';

-- Tipo de una invitación vigente; NULL si no existe, está usada o venció (no distingue la causa).
CREATE FUNCTION signup_invite_account_type(p_token_hash text)
RETURNS text
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT account_type FROM public.signup_invite
   WHERE token_hash = p_token_hash AND used_at IS NULL AND expires_at > pg_catalog.now();
$$;

REVOKE ALL     ON FUNCTION signup_invite_account_type(text) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION signup_invite_account_type(text) TO agenda_app;

COMMENT ON FUNCTION signup_invite_account_type(text) IS
  'Tipo de la invitación vigente por el hash de su token, o NULL. Exclusivo de agenda_app (API público).';

-- ¿El correo ya tiene cuenta? Evita enviar un código a quien después recibiría un 409.
CREATE FUNCTION signup_email_taken(p_email text)
RETURNS boolean
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT EXISTS (SELECT 1 FROM public.staff_user WHERE email = pg_catalog.lower(p_email));
$$;

REVOKE ALL     ON FUNCTION signup_email_taken(text) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION signup_email_taken(text) TO agenda_app;

COMMENT ON FUNCTION signup_email_taken(text) IS
  'Si el correo ya tiene cuenta. Solo se llama con una invitación vigente, tras el límite por IP. Exclusivo de agenda_app.';

-- Registra una solicitud de código. Resultados (outcome, retry_after):
--   created        fila nueva; el código anterior de ese contacto queda invalidado.
--   invalid_link   inexistente, usada o vencida: no se crea nada.
--   cooldown       se pidió hace menos de p_cooldown_seconds; retry_after dice cuánto falta.
--   contact_limit  ya se pidieron p_contact_limit en la ventana; retry_after dice cuándo se libera una.
CREATE FUNCTION signup_challenge_request(
  p_token_hash       text,
  p_channel          text,
  p_contact_hash     text,
  p_code_hash        text,
  p_ttl_seconds      integer,
  p_cooldown_seconds integer,
  p_contact_limit    integer,
  p_window_seconds   integer
)
RETURNS TABLE (outcome text, retry_after integer)
LANGUAGE plpgsql
VOLATILE
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_invite_id uuid;
  v_last      timestamptz;
  v_count     integer;
  v_oldest    timestamptz;
BEGIN
  IF p_token_hash IS NULL OR p_channel NOT IN ('email', 'whatsapp')
     OR p_contact_hash !~ '^[0-9a-f]{64}$' OR p_code_hash !~ '^[0-9a-f]{64}$'
     OR p_ttl_seconds < 60 OR p_cooldown_seconds < 0 OR p_contact_limit < 1 OR p_window_seconds < 60 THEN
    RAISE EXCEPTION 'signup_challenge_request: argumentos inválidos.';
  END IF;

  -- FOR UPDATE serializa dos solicitudes simultáneas de la misma invitación: el límite no se esquiva.
  SELECT id INTO v_invite_id
    FROM public.signup_invite
   WHERE token_hash = p_token_hash AND used_at IS NULL AND expires_at > pg_catalog.now()
   FOR UPDATE;
  IF NOT FOUND THEN
    RETURN QUERY SELECT 'invalid_link'::text, 0;
    RETURN;
  END IF;

  SELECT max(created_at) INTO v_last
    FROM public.signup_challenge
   WHERE invite_id = v_invite_id AND contact_hash = p_contact_hash;
  IF p_cooldown_seconds > 0 AND v_last IS NOT NULL AND v_last > pg_catalog.now() - pg_catalog.make_interval(secs => p_cooldown_seconds) THEN
    RETURN QUERY SELECT 'cooldown'::text,
      least(p_cooldown_seconds, pg_catalog.ceil(extract(epoch FROM v_last + pg_catalog.make_interval(secs => p_cooldown_seconds) - pg_catalog.now()))::integer);
    RETURN;
  END IF;

  SELECT count(*), min(created_at) INTO v_count, v_oldest
    FROM public.signup_challenge
   WHERE invite_id = v_invite_id AND contact_hash = p_contact_hash
     AND created_at > pg_catalog.now() - pg_catalog.make_interval(secs => p_window_seconds);
  IF v_count >= p_contact_limit THEN
    RETURN QUERY SELECT 'contact_limit'::text,
      least(p_window_seconds, greatest(1, pg_catalog.ceil(extract(epoch FROM v_oldest + pg_catalog.make_interval(secs => p_window_seconds) - pg_catalog.now()))::integer));
    RETURN;
  END IF;

  -- clock_timestamp() y no now(): dos solicitudes de una misma transacción (pruebas) quedan ordenadas.
  INSERT INTO public.signup_challenge (invite_id, channel, contact_hash, code_hash, created_at, expires_at)
  VALUES (v_invite_id, p_channel, p_contact_hash, p_code_hash, pg_catalog.clock_timestamp(),
          pg_catalog.clock_timestamp() + pg_catalog.make_interval(secs => p_ttl_seconds));
  RETURN QUERY SELECT 'created'::text, 0;
END;
$$;

REVOKE ALL     ON FUNCTION signup_challenge_request(text, text, text, text, integer, integer, integer, integer) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION signup_challenge_request(text, text, text, text, integer, integer, integer, integer) TO agenda_app;

COMMENT ON FUNCTION signup_challenge_request(text, text, text, text, integer, integer, integer, integer) IS
  'Registra una solicitud de código para una invitación vigente, con espera entre reenvíos y tope por contacto. Exclusivo de agenda_app.';

-- Verifica el código y, solo si es el correcto, consume la invitación y crea en la MISMA transacción el
-- negocio, su dueño (con el contacto verificado), su credencial, su rol y, si hay, el logo. Resultados:
--   created        todo creado; invitación y código quedan usados.
--   invalid_link   inexistente, usada o vencida: no se crea nada.
--   code_expired   no hay código vigente para ese contacto (nunca se pidió, venció o ya se usó).
--   code_wrong     el código no coincide; cuenta un intento y la invitación sigue vigente.
--   code_locked    se agotaron los intentos: hay que pedir otro código.
--   email_taken    el correo ya tiene cuenta: no se crea nada y la invitación sigue vigente.
-- `independiente` crea además la ficha de profesional vinculada al dueño (DEC-134, DEC-201).
CREATE FUNCTION signup_invite_redeem(
  p_token_hash    text,
  p_email         text,
  p_phone         text,
  p_full_name     text,
  p_password_hash text,
  p_business_name text,
  p_brand_accent  text,
  p_logo_type     text,
  p_logo          bytea,
  p_channel       text,
  p_contact_hash  text,
  p_code_hash     text,
  p_max_attempts  integer
)
RETURNS text
LANGUAGE plpgsql
VOLATILE
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_invite_id    uuid;
  v_account_type text;
  v_business_id  uuid;
  v_user_id      uuid;
  v_email        text := pg_catalog.lower(p_email);
  v_ch_id        uuid;
  v_ch_hash      text;
  v_ch_attempts  integer;
  v_ch_expires   timestamptz;
  v_ch_consumed  timestamptz;
BEGIN
  IF p_token_hash IS NULL OR p_email IS NULL OR p_phone IS NULL OR p_full_name IS NULL
     OR p_password_hash IS NULL OR p_business_name IS NULL OR p_brand_accent IS NULL
     OR p_channel NOT IN ('email', 'whatsapp') OR p_contact_hash IS NULL OR p_code_hash IS NULL
     OR p_max_attempts IS NULL OR p_max_attempts < 1 THEN
    RAISE EXCEPTION 'signup_invite_redeem: faltan argumentos obligatorios.';
  END IF;

  -- FOR UPDATE serializa dos envíos de la misma invitación: el segundo la ve ya usada.
  SELECT id, account_type INTO v_invite_id, v_account_type
    FROM public.signup_invite
   WHERE token_hash = p_token_hash AND used_at IS NULL AND expires_at > pg_catalog.now()
   FOR UPDATE;
  IF NOT FOUND THEN
    RETURN 'invalid_link';
  END IF;

  SELECT id, code_hash, attempts, expires_at, consumed_at
    INTO v_ch_id, v_ch_hash, v_ch_attempts, v_ch_expires, v_ch_consumed
    FROM public.signup_challenge
   WHERE invite_id = v_invite_id AND contact_hash = p_contact_hash AND channel = p_channel
   ORDER BY created_at DESC
   LIMIT 1;
  IF NOT FOUND OR v_ch_consumed IS NOT NULL OR v_ch_expires <= pg_catalog.now() THEN
    RETURN 'code_expired';
  END IF;
  IF v_ch_attempts >= p_max_attempts THEN
    RETURN 'code_locked';
  END IF;
  IF v_ch_hash <> p_code_hash THEN
    UPDATE public.signup_challenge SET attempts = attempts + 1 WHERE id = v_ch_id;
    IF v_ch_attempts + 1 >= p_max_attempts THEN
      RETURN 'code_locked';
    END IF;
    RETURN 'code_wrong';
  END IF;

  BEGIN
    INSERT INTO public.business (name, brand_accent)
    VALUES (p_business_name, p_brand_accent)
    RETURNING id INTO v_business_id;

    INSERT INTO public.staff_user (business_id, email, full_name, phone, email_verified_at, phone_verified_at)
    VALUES (v_business_id, v_email, p_full_name, p_phone,
            CASE WHEN p_channel = 'email'    THEN pg_catalog.now() END,
            CASE WHEN p_channel = 'whatsapp' THEN pg_catalog.now() END)
    RETURNING id INTO v_user_id;
  EXCEPTION WHEN unique_violation THEN
    -- Solo el correo es único aquí (el negocio recién creado no tiene slug): se deshace todo el bloque,
    -- la invitación sigue sin usar y el código también.
    RETURN 'email_taken';
  END;

  INSERT INTO public.staff_credential (staff_user_id, business_id, password_hash, password_algorithm)
  VALUES (v_user_id, v_business_id, p_password_hash, 'argon2id');

  INSERT INTO public.staff_user_role (business_id, staff_user_id, role)
  VALUES (v_business_id, v_user_id, v_account_type);

  IF v_account_type = 'independiente' THEN
    INSERT INTO public.professional (business_id, full_name, staff_user_id)
    VALUES (v_business_id, p_full_name, v_user_id);
  END IF;

  IF p_logo IS NOT NULL THEN
    INSERT INTO public.business_logo (business_id, content_type, image)
    VALUES (v_business_id, p_logo_type, p_logo);
  END IF;

  UPDATE public.signup_challenge SET consumed_at = pg_catalog.clock_timestamp() WHERE id = v_ch_id;
  UPDATE public.signup_invite
     SET used_at = pg_catalog.now(), business_id = v_business_id, staff_user_id = v_user_id
   WHERE id = v_invite_id;

  RETURN 'created';
END;
$$;

REVOKE ALL     ON FUNCTION signup_invite_redeem(text, text, text, text, text, text, text, text, bytea, text, text, text, integer) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION signup_invite_redeem(text, text, text, text, text, text, text, text, bytea, text, text, text, integer) TO agenda_app;

COMMENT ON FUNCTION signup_invite_redeem(text, text, text, text, text, text, text, text, bytea, text, text, text, integer) IS
  'Verifica el código y, solo si coincide, consume la invitación y crea negocio, dueño (contacto verificado), '
  'credencial, rol y, si es independiente, su ficha de profesional, en una transacción. Exclusivo de agenda_app.';

-- Purga de retos vencidos (solo agenda_worker). Se conservan una hora tras vencer: el tope por contacto
-- cuenta las solicitudes de la ventana de 15 minutos y no debe perder filas que todavía cuentan.
CREATE FUNCTION signup_challenge_purge_expired(p_limit integer)
RETURNS integer
LANGUAGE plpgsql
VOLATILE
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_deleted integer;
BEGIN
  IF p_limit IS NULL OR p_limit < 1 OR p_limit > 1000 THEN
    RAISE EXCEPTION 'signup_challenge_purge_expired: p_limit fuera de rango (1-1000).';
  END IF;

  WITH due AS (
    SELECT id FROM public.signup_challenge
     WHERE expires_at <= pg_catalog.now() - interval '1 hour'
     ORDER BY expires_at
     LIMIT p_limit
     FOR UPDATE SKIP LOCKED
  )
  DELETE FROM public.signup_challenge WHERE id IN (SELECT id FROM due);

  GET DIAGNOSTICS v_deleted = ROW_COUNT;
  RETURN v_deleted;
END;
$$;

REVOKE ALL     ON FUNCTION signup_challenge_purge_expired(integer) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION signup_challenge_purge_expired(integer) TO agenda_worker;

COMMENT ON FUNCTION signup_challenge_purge_expired(integer) IS
  'Mantenimiento del worker: purga en lote los retos de registro vencidos hace más de una hora. Exclusivo de agenda_worker.';
