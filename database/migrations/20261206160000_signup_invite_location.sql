-- Propósito
--   Issue #895 (DEC-202): el independiente puede decir, al registrarse, si tiene un lugar donde
--   atiende que quiera mostrar y si atiende a domicilio. `signup_invite_redeem` recibe cinco
--   argumentos más (`p_has_physical_location`, `p_address`, `p_latitude`, `p_longitude`,
--   `p_offers_home_service`) y los guarda en el negocio al crearlo:
--     * Sí → `has_physical_location = true`, dirección y su punto (DEC-130, DEC-170).
--     * No → `has_physical_location = false`: la reserva pública no muestra «Dónde estamos»; se
--       activa después en Configuración. La dirección y el punto no se guardan.
--     * `offers_home_service` (DEC-131) es independiente del lugar.
--   La cuenta de empresa no cambia: pasar ubicación con ella es un error de contrato.
--
-- Compatibilidad con un despliegue en curso
--   Los argumentos nuevos van al final y con valor por omisión: el API anterior, que llama con 13
--   argumentos, sigue resolviendo a esta función entre la migración y su reinicio. Un registro de
--   independiente hecho con el API anterior en esos segundos se rechazaría (falta la respuesta sobre
--   el lugar) y se repite con el API nuevo; la invitación y el código no se gastan.
--
-- Reglas y decisiones
--   RN-TEN-01, RN-TEN-02, DEC-040, DEC-130, DEC-131, DEC-170, DEC-201 y DEC-202.
--
-- Clasificación de datos
--   La dirección del lugar es pública a propósito (la reserva pública la muestra) y la escribe la
--   persona; no se registra en logs. No se guarda nada en `signup_challenge`.
--
-- Riesgo y recuperación
--   Solo reemplaza una función; sin cambios de tablas. Roll-forward (DEC-036).

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
     WHERE n.nspname = 'public' AND p.proname = 'signup_invite_redeem'
  ) THEN
    RAISE EXCEPTION 'Esta migración depende de signup_invite_redeem (DEC-201); debe existir antes.';
  END IF;
END
$$;

DROP FUNCTION signup_invite_redeem(text, text, text, text, text, text, text, text, bytea, text, text, text, integer);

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
  p_max_attempts  integer,
  -- Ubicación del independiente (#895). Con valor por omisión para que el API anterior, que llama con
  -- 13 argumentos, siga funcionando entre la migración y su reinicio.
  p_has_physical_location boolean DEFAULT NULL,
  p_address               text    DEFAULT NULL,
  p_latitude              numeric DEFAULT NULL,
  p_longitude             numeric DEFAULT NULL,
  p_offers_home_service   boolean DEFAULT FALSE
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

  -- La ubicación solo existe para el independiente (DEC-202). Estas comprobaciones van ANTES de
  -- mirar el código: un error de contrato no debe gastar un intento ni tocar nada.
  IF v_account_type = 'independiente' THEN
    IF p_has_physical_location IS NULL THEN
      RAISE EXCEPTION 'signup_invite_redeem: el independiente debe indicar si tiene un lugar donde atiende.';
    END IF;
    IF p_has_physical_location AND (p_address IS NULL OR pg_catalog.btrim(p_address) = '') THEN
      RAISE EXCEPTION 'signup_invite_redeem: con un lugar donde atiende, la dirección es obligatoria.';
    END IF;
    IF NOT p_has_physical_location AND (p_address IS NOT NULL OR p_latitude IS NOT NULL OR p_longitude IS NOT NULL) THEN
      RAISE EXCEPTION 'signup_invite_redeem: sin lugar donde atiende no hay dirección ni punto.';
    END IF;
  ELSIF p_has_physical_location IS NOT NULL OR p_address IS NOT NULL OR p_latitude IS NOT NULL
        OR p_longitude IS NOT NULL OR p_offers_home_service IS TRUE THEN
    RAISE EXCEPTION 'signup_invite_redeem: la ubicación solo se pide a la cuenta de independiente.';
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
    IF v_account_type = 'independiente' THEN
      -- Sin lugar que mostrar, `has_physical_location = false`: la reserva pública no muestra
      -- «Dónde estamos» (DEC-130) y se puede activar después en Configuración. Con lugar, la
      -- dirección y su punto (business_coordinates_ck: ambos o ninguno, solo con dirección).
      INSERT INTO public.business
             (name, brand_accent, has_physical_location, address, latitude, longitude, offers_home_service)
      VALUES (p_business_name, p_brand_accent, p_has_physical_location,
              CASE WHEN p_has_physical_location THEN pg_catalog.btrim(p_address) END,
              CASE WHEN p_has_physical_location THEN p_latitude END,
              CASE WHEN p_has_physical_location THEN p_longitude END,
              COALESCE(p_offers_home_service, FALSE))
      RETURNING id INTO v_business_id;
    ELSE
      INSERT INTO public.business (name, brand_accent)
      VALUES (p_business_name, p_brand_accent)
      RETURNING id INTO v_business_id;
    END IF;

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

REVOKE ALL     ON FUNCTION signup_invite_redeem(text, text, text, text, text, text, text, text, bytea, text, text, text, integer, boolean, text, numeric, numeric, boolean) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION signup_invite_redeem(text, text, text, text, text, text, text, text, bytea, text, text, text, integer, boolean, text, numeric, numeric, boolean) TO agenda_app;

COMMENT ON FUNCTION signup_invite_redeem(text, text, text, text, text, text, text, text, bytea, text, text, text, integer, boolean, text, numeric, numeric, boolean) IS
  'Verifica el código y, solo si coincide, consume la invitación y crea negocio (con la ubicación del '
  'independiente), dueño (contacto verificado), credencial, rol y, si es independiente, su ficha de '
  'profesional, en una transacción. Exclusivo de agenda_app.';
