-- Pruebas SQL del issue #889 (DEC-199): registro por invitación. Cubren privilegios (la
-- tabla no es accesible para la aplicación ni el worker; cada función es de un solo rol),
-- la forma del token, el vencimiento de 24 h como máximo, el consumo de un solo uso, el
-- correo repetido (no crea nada y el enlace sigue vigente), el enlace vencido y el
-- aislamiento entre el negocio nuevo y otro.
--
-- Uso:
--   psql "$DATABASE_TEST_URL" -v ON_ERROR_STOP=1 -f testdata/dos_negocios.sql
--   psql "$DATABASE_TEST_URL" -v ON_ERROR_STOP=1 -f tests/signup_invite.sql
-- Requiere poder ejecutar `SET ROLE agenda_app` y `SET ROLE agenda_worker`.
-- Todo se revierte con ROLLBACK. Cada comprobación falla lanzando una excepción.

\set ON_ERROR_STOP on

\echo '=== Issue #889 · pruebas del registro por invitación ==='

BEGIN;

DO $$
DECLARE
  v_role text;
BEGIN
  FOREACH v_role IN ARRAY ARRAY['agenda_app', 'agenda_worker']
  LOOP
    IF has_table_privilege(v_role, 'signup_invite', 'SELECT')
       OR has_table_privilege(v_role, 'signup_invite', 'INSERT')
       OR has_table_privilege(v_role, 'signup_invite', 'UPDATE')
       OR has_table_privilege(v_role, 'signup_invite', 'DELETE') THEN
      RAISE EXCEPTION '% no debe tener acceso directo a signup_invite (DEC-040).', v_role;
    END IF;
  END LOOP;
  IF NOT (SELECT relrowsecurity AND relforcerowsecurity FROM pg_class WHERE relname = 'signup_invite') THEN
    RAISE EXCEPTION 'signup_invite debe tener RLS habilitada y forzada.';
  END IF;
  IF NOT has_function_privilege('agenda_worker', 'signup_invite_create(text, integer)', 'EXECUTE')
     OR has_function_privilege('agenda_app', 'signup_invite_create(text, integer)', 'EXECUTE') THEN
    RAISE EXCEPTION 'crear invitaciones es exclusivo de agenda_worker.';
  END IF;
  IF NOT has_function_privilege('agenda_app', 'signup_invite_is_valid(text)', 'EXECUTE')
     OR NOT has_function_privilege('agenda_app',
          'signup_invite_redeem(text, text, text, text, text, text, text, text, text, bytea)', 'EXECUTE')
     OR has_function_privilege('agenda_worker', 'signup_invite_is_valid(text)', 'EXECUTE')
     OR has_function_privilege('agenda_worker',
          'signup_invite_redeem(text, text, text, text, text, text, text, text, text, bytea)', 'EXECUTE') THEN
    RAISE EXCEPTION 'consultar y consumir invitaciones es exclusivo de agenda_app.';
  END IF;
END
$$;

-- Invitaciones de prueba, creadas como lo hace el comando interno.
SET LOCAL ROLE agenda_worker;
CREATE TEMP TABLE _exp (label text, expires_at timestamptz) ON COMMIT DROP;
RESET ROLE;
GRANT ALL ON _exp TO agenda_worker;
SET LOCAL ROLE agenda_worker;
INSERT INTO _exp SELECT 'a', signup_invite_create(repeat('a', 64), 24);
INSERT INTO _exp SELECT 'b', signup_invite_create(repeat('b', 64), 1);
INSERT INTO _exp SELECT 'c', signup_invite_create(repeat('c', 64), 2);
INSERT INTO _exp SELECT 'd', signup_invite_create(repeat('d', 64), 2);
DO $$
BEGIN
  BEGIN
    PERFORM signup_invite_create(repeat('e', 64), 25);
    RAISE EXCEPTION 'debía rechazar más de 24 horas';
  EXCEPTION WHEN raise_exception THEN
    IF SQLERRM = 'debía rechazar más de 24 horas' THEN RAISE; END IF;
  END;
  BEGIN
    PERFORM signup_invite_create('no-es-un-hash', 2);
    RAISE EXCEPTION 'debía rechazar un token que no es SHA-256';
  EXCEPTION WHEN raise_exception THEN
    IF SQLERRM = 'debía rechazar un token que no es SHA-256' THEN RAISE; END IF;
  END;
  BEGIN
    PERFORM signup_invite_create(repeat('a', 64), 2);
    RAISE EXCEPTION 'un token repetido no puede crearse dos veces';
  EXCEPTION WHEN unique_violation THEN NULL;
  END;
END
$$;
RESET ROLE;

-- El vencimiento queda dentro del tope de 24 h.
DO $$
BEGIN
  IF (SELECT max(expires_at) FROM _exp) > now() + interval '24 hours 1 minute' THEN
    RAISE EXCEPTION 'ninguna invitación puede vencer después de 24 horas.';
  END IF;
END
$$;

SET LOCAL ROLE agenda_app;

DO $$
DECLARE
  v_outcome    text;
BEGIN
  IF NOT signup_invite_is_valid(repeat('a', 64)) THEN
    RAISE EXCEPTION 'una invitación recién creada es vigente.';
  END IF;
  IF signup_invite_is_valid(repeat('9', 64)) THEN
    RAISE EXCEPTION 'un token inexistente no es vigente.';
  END IF;

  -- Registro completo con logo.
  v_outcome := signup_invite_redeem(repeat('a', 64), 'Nuevo.Dueno@Ejemplo.Test', '+573001112233',
    'Dueña Nueva', repeat('h', 64), 'Vibras', 'Vibras S.A.S.', 'emerald', 'image/png', '\x89504e47'::bytea);
  IF v_outcome <> 'created' THEN RAISE EXCEPTION 'debía crear la cuenta, dio %', v_outcome; END IF;

  -- El mismo enlace no sirve dos veces.
  IF signup_invite_is_valid(repeat('a', 64)) THEN
    RAISE EXCEPTION 'una invitación usada deja de ser vigente.';
  END IF;
  IF signup_invite_redeem(repeat('a', 64), 'otra@ejemplo.test', '+573001112244', 'Otra', repeat('h', 64),
       'Otro', NULL, 'brass', NULL, NULL) <> 'invalid_link' THEN
    RAISE EXCEPTION 'un enlace usado no vuelve a registrar.';
  END IF;

  -- Correo repetido (sin importar mayúsculas): no crea nada y el enlace sigue vigente.
  IF signup_invite_redeem(repeat('b', 64), 'NUEVO.DUENO@ejemplo.test', '+573001112255', 'Copia', repeat('h', 64),
       'Copia', NULL, 'brass', NULL, NULL) <> 'email_taken' THEN
    RAISE EXCEPTION 'un correo repetido se rechaza.';
  END IF;
  IF NOT signup_invite_is_valid(repeat('b', 64)) THEN
    RAISE EXCEPTION 'con correo repetido el enlace sigue vigente.';
  END IF;
END
$$;

RESET ROLE;

-- Lo que creó el registro, visto como propietario.
DO $$
DECLARE
  v_biz  uuid;
  v_user uuid;
BEGIN
  SELECT business_id, staff_user_id INTO v_biz, v_user FROM signup_invite WHERE token_hash = repeat('a', 64);
  IF v_biz IS NULL OR v_user IS NULL THEN RAISE EXCEPTION 'la invitación usada guarda qué creó.'; END IF;

  IF NOT EXISTS (SELECT 1 FROM business WHERE id = v_biz AND name = 'Vibras' AND company_name = 'Vibras S.A.S.'
                   AND brand_accent = 'emerald' AND public_slug IS NULL AND contact_email IS NULL AND contact_phone IS NULL) THEN
    RAISE EXCEPTION 'el negocio nuevo lleva su nombre, empresa y color, sin slug ni contacto público.';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM staff_user WHERE id = v_user AND business_id = v_biz
                   AND email = 'nuevo.dueno@ejemplo.test' AND phone = '+573001112233' AND phone_verified_at IS NULL AND is_active) THEN
    RAISE EXCEPTION 'el dueño se crea con el correo en minúsculas y el teléfono sin verificar.';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM staff_credential WHERE staff_user_id = v_user AND password_algorithm = 'argon2id') THEN
    RAISE EXCEPTION 'el dueño tiene credencial.';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM staff_user_role WHERE staff_user_id = v_user AND role = 'empresa') THEN
    RAISE EXCEPTION 'el dueño tiene el rol empresa (DEC-134).';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM business_logo WHERE business_id = v_biz AND content_type = 'image/png') THEN
    RAISE EXCEPTION 'el logo se guarda con el negocio.';
  END IF;
  -- El registro fallido por correo repetido no dejó ningún negocio huérfano.
  IF EXISTS (SELECT 1 FROM business WHERE name IN ('Copia', 'Otro')) THEN
    RAISE EXCEPTION 'un registro rechazado no debe dejar un negocio.';
  END IF;
END
$$;

-- Aislamiento: el negocio nuevo no ve los datos del otro, y el otro no ve los suyos.
DO $$
DECLARE
  v_new   uuid := (SELECT business_id FROM signup_invite WHERE token_hash = repeat('a', 64));
  v_other uuid := '11111111-1111-1111-1111-111111111111';
  v_seen  integer;
BEGIN
  PERFORM set_config('app.business_id', v_new::text, true);
  SET LOCAL ROLE agenda_app;
  SELECT count(*) INTO v_seen FROM staff_user;
  IF v_seen <> 1 THEN RAISE EXCEPTION 'el negocio nuevo solo ve a su dueño, ve %', v_seen; END IF;
  IF EXISTS (SELECT 1 FROM staff_user WHERE business_id = v_other) THEN
    RAISE EXCEPTION 'el negocio nuevo no ve usuarios de otro negocio.';
  END IF;
  RESET ROLE;
  PERFORM set_config('app.business_id', v_other::text, true);
  SET LOCAL ROLE agenda_app;
  IF EXISTS (SELECT 1 FROM staff_user WHERE business_id = v_new) THEN
    RAISE EXCEPTION 'otro negocio no ve al dueño del negocio nuevo.';
  END IF;
  RESET ROLE;
END
$$;

-- Vencimiento: una invitación vencida no registra ni es vigente.
UPDATE signup_invite SET created_at = now() - interval '3 hours', expires_at = now() - interval '1 hour'
 WHERE token_hash = repeat('c', 64);
SET LOCAL ROLE agenda_app;
DO $$
BEGIN
  IF signup_invite_is_valid(repeat('c', 64)) THEN RAISE EXCEPTION 'una invitación vencida no es vigente.'; END IF;
  IF signup_invite_redeem(repeat('c', 64), 'tarde@ejemplo.test', '+573001112266', 'Tarde', repeat('h', 64),
       'Tarde', NULL, 'brass', NULL, NULL) <> 'invalid_link' THEN
    RAISE EXCEPTION 'una invitación vencida no registra.';
  END IF;
END
$$;
RESET ROLE;

-- El tope de 24 h también lo exige la tabla, no solo la función.
DO $$
BEGIN
  BEGIN
    INSERT INTO signup_invite (token_hash, created_at, expires_at)
    VALUES (repeat('f', 64), now(), now() + interval '25 hours');
    RAISE EXCEPTION 'la tabla debía rechazar un vencimiento de más de 24 horas';
  EXCEPTION WHEN check_violation THEN NULL;
  END;
END
$$;

ROLLBACK;

\echo '=== Issue #889 · todas las pruebas pasaron ==='
