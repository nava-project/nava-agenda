-- Propósito
--   Issue #889 (DEC-199): registro por invitación. Un enlace de un solo uso,
--   que vence en 24 h como máximo, permite crear de una vez al dueño de un
--   negocio y su negocio. Hasta ahora el alta de un negocio se hacía por SQL.
--   Esta migración agrega:
--     1. `business.company_name`: el nombre de la empresa, opcional y aparte
--        del nombre del negocio (lo escribe el dueño al registrarse).
--     2. `signup_invite`: solo el SHA-256 del token, nunca el token en claro.
--     3. Funciones SECURITY DEFINER: crear la invitación (solo `agenda_worker`,
--        desde el comando interno) y consultarla/consumirla (solo `agenda_app`,
--        desde el API público). Ningún rol de la aplicación toca la tabla.
--
-- Por qué funciones y no políticas por tenant
--   Al registrarse todavía no existe un tenant: no hay `app.business_id` que
--   filtre. El consumo crea el negocio, su dueño, su credencial y su rol en UNA
--   transacción con la invitación; si algo falla (correo repetido) no queda
--   nada y el enlace sigue vigente. Solo la función, que corre como propietario
--   del esquema (DEC-040), puede hacerlo.
--
-- Reglas y decisiones
--   RN-TEN-01, RN-DAT-02, DEC-040, DEC-036 (roll-forward), DEC-134 (rol
--   `empresa`) y DEC-199.
--
-- Clasificación de datos
--   `signup_invite` no guarda datos personales. El consumo escribe correo,
--   teléfono y nombre en `staff_user` (datos personales, ya existentes).
--
-- Riesgo y recuperación
--   Tabla y columna nuevas: sin reescritura de tablas existentes. Roll-forward.

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM information_schema.tables
    WHERE table_schema = 'public' AND table_name = 'staff_user_role'
  ) THEN
    RAISE EXCEPTION 'Esta migración depende de staff_user_role; debe existir antes.';
  END IF;
  IF EXISTS (
    SELECT 1 FROM information_schema.tables
    WHERE table_schema = 'public' AND table_name = 'signup_invite'
  ) THEN
    RAISE EXCEPTION 'signup_invite ya existe: esta migración no puede aplicarse dos veces.';
  END IF;
END
$$;

-- ---------------------------------------------------------------------------
-- 1. Nombre de la empresa (opcional)
-- ---------------------------------------------------------------------------

ALTER TABLE business
  ADD COLUMN company_name text,
  ADD CONSTRAINT business_company_name_ck CHECK (
    company_name IS NULL OR (btrim(company_name) <> '' AND char_length(company_name) <= 80)
  );

COMMENT ON COLUMN business.company_name IS
  'Nombre de la empresa que el dueño dejó al registrarse (DEC-199); opcional y aparte del nombre del negocio.';

-- ---------------------------------------------------------------------------
-- 2. Invitaciones
-- ---------------------------------------------------------------------------

CREATE TABLE signup_invite (
  id             uuid        NOT NULL DEFAULT gen_random_uuid(),
  token_hash     text        NOT NULL,
  created_at     timestamptz NOT NULL DEFAULT now(),
  expires_at     timestamptz NOT NULL,
  used_at        timestamptz,
  business_id    uuid,
  staff_user_id  uuid,
  CONSTRAINT signup_invite_pk PRIMARY KEY (id),
  CONSTRAINT signup_invite_token_hash_uk UNIQUE (token_hash),
  CONSTRAINT signup_invite_token_hash_ck CHECK (token_hash ~ '^[0-9a-f]{64}$'),
  CONSTRAINT signup_invite_expiry_ck CHECK (
    expires_at > created_at AND expires_at <= created_at + interval '24 hours'
  ),
  -- Se llenan juntos, al consumirla: una invitación usada dice qué creó.
  CONSTRAINT signup_invite_used_ck CHECK (
    (used_at IS NULL) = (business_id IS NULL) AND (used_at IS NULL) = (staff_user_id IS NULL)
  ),
  CONSTRAINT signup_invite_business_fk FOREIGN KEY (business_id)
    REFERENCES business (id) ON DELETE RESTRICT,
  CONSTRAINT signup_invite_staff_user_fk FOREIGN KEY (business_id, staff_user_id)
    REFERENCES staff_user (business_id, id) ON DELETE RESTRICT
);

COMMENT ON TABLE signup_invite IS
  'Invitaciones de registro (DEC-199): solo el SHA-256 del token, un solo uso, vencen en 24 h como máximo. '
  'Sin acceso directo para agenda_app ni agenda_worker: solo funciones SECURITY DEFINER.';

ALTER TABLE signup_invite ENABLE ROW LEVEL SECURITY;
ALTER TABLE signup_invite FORCE  ROW LEVEL SECURITY;
CREATE POLICY signup_invite_all_admin_policy ON signup_invite
  FOR ALL TO agenda_owner USING (true) WITH CHECK (true);

-- ---------------------------------------------------------------------------
-- 3. Funciones
-- ---------------------------------------------------------------------------

-- Crea una invitación. La llama el comando interno con el rol del worker.
CREATE FUNCTION signup_invite_create(p_token_hash text, p_hours integer)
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
  v_expires := pg_catalog.now() + pg_catalog.make_interval(hours => p_hours);
  INSERT INTO public.signup_invite (token_hash, expires_at) VALUES (p_token_hash, v_expires);
  RETURN v_expires;
END;
$$;

REVOKE ALL     ON FUNCTION signup_invite_create(text, integer) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION signup_invite_create(text, integer) TO agenda_worker;

COMMENT ON FUNCTION signup_invite_create(text, integer) IS
  'Crea una invitación de registro con su vencimiento (1–24 h). Exclusivo de agenda_worker (comando interno).';

-- ¿El enlace sigue vigente? No distingue entre usado, vencido e inexistente.
CREATE FUNCTION signup_invite_is_valid(p_token_hash text)
RETURNS boolean
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT EXISTS (
    SELECT 1 FROM public.signup_invite
     WHERE token_hash = p_token_hash AND used_at IS NULL AND expires_at > pg_catalog.now()
  );
$$;

REVOKE ALL     ON FUNCTION signup_invite_is_valid(text) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION signup_invite_is_valid(text) TO agenda_app;

COMMENT ON FUNCTION signup_invite_is_valid(text) IS
  'Vigencia de una invitación por el hash de su token. Exclusivo de agenda_app (API público).';

-- Consume la invitación y crea, en la misma transacción, el negocio, su dueño, su
-- credencial, su rol `empresa` y, si hay, el logo. Resultados:
--   created        todo creado; la invitación queda usada.
--   invalid_link   inexistente, usada o vencida: no se crea nada.
--   email_taken    el correo ya tiene cuenta: no se crea nada y el enlace sigue vigente.
CREATE FUNCTION signup_invite_redeem(
  p_token_hash    text,
  p_email         text,
  p_phone         text,
  p_full_name     text,
  p_password_hash text,
  p_business_name text,
  p_company_name  text,
  p_brand_accent  text,
  p_logo_type     text,
  p_logo          bytea
)
RETURNS text
LANGUAGE plpgsql
VOLATILE
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_invite_id   uuid;
  v_business_id uuid;
  v_user_id     uuid;
  v_email       text := pg_catalog.lower(p_email);
BEGIN
  IF p_token_hash IS NULL OR p_email IS NULL OR p_phone IS NULL OR p_full_name IS NULL
     OR p_password_hash IS NULL OR p_business_name IS NULL OR p_brand_accent IS NULL THEN
    RAISE EXCEPTION 'signup_invite_redeem: faltan argumentos obligatorios.';
  END IF;

  -- FOR UPDATE serializa dos envíos del mismo enlace: el segundo ve la invitación ya usada.
  SELECT id INTO v_invite_id
    FROM public.signup_invite
   WHERE token_hash = p_token_hash AND used_at IS NULL AND expires_at > pg_catalog.now()
   FOR UPDATE;
  IF NOT FOUND THEN
    RETURN 'invalid_link';
  END IF;

  BEGIN
    INSERT INTO public.business (name, company_name, brand_accent)
    VALUES (p_business_name, p_company_name, p_brand_accent)
    RETURNING id INTO v_business_id;

    INSERT INTO public.staff_user (business_id, email, full_name, phone)
    VALUES (v_business_id, v_email, p_full_name, p_phone)
    RETURNING id INTO v_user_id;
  EXCEPTION WHEN unique_violation THEN
    -- Solo el correo es único aquí (el negocio recién creado no tiene slug): se deshace todo
    -- el bloque y la invitación sigue sin usar.
    RETURN 'email_taken';
  END;

  INSERT INTO public.staff_credential (staff_user_id, business_id, password_hash, password_algorithm)
  VALUES (v_user_id, v_business_id, p_password_hash, 'argon2id');

  INSERT INTO public.staff_user_role (business_id, staff_user_id, role)
  VALUES (v_business_id, v_user_id, 'empresa');

  IF p_logo IS NOT NULL THEN
    INSERT INTO public.business_logo (business_id, content_type, image)
    VALUES (v_business_id, p_logo_type, p_logo);
  END IF;

  UPDATE public.signup_invite
     SET used_at = pg_catalog.now(), business_id = v_business_id, staff_user_id = v_user_id
   WHERE id = v_invite_id;

  RETURN 'created';
END;
$$;

REVOKE ALL     ON FUNCTION signup_invite_redeem(text, text, text, text, text, text, text, text, text, bytea) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION signup_invite_redeem(text, text, text, text, text, text, text, text, text, bytea) TO agenda_app;

COMMENT ON FUNCTION signup_invite_redeem(text, text, text, text, text, text, text, text, text, bytea) IS
  'Consume una invitación y crea negocio, dueño (rol empresa), credencial y logo en una transacción; '
  'con correo repetido no crea nada y la invitación sigue vigente. Exclusivo de agenda_app (API público).';
