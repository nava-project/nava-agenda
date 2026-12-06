-- Pruebas SQL de los issues #889, #893 y #895 (DEC-199, DEC-201, DEC-202): registro por invitación con
-- tipo de cuenta, código de verificación y ubicación del independiente. Cubren privilegios (las tablas no son accesibles para la
-- aplicación ni el worker; cada función es de un solo rol), la forma del token, el vencimiento
-- de 24 h como máximo, el consumo de un solo uso, el código (correcto, erróneo, agotado, vencido,
-- reenvío con espera, tope por contacto, uno nuevo invalida el anterior), el correo repetido (no
-- crea nada ni gasta el código), los dos tipos de cuenta, el contacto verificado, el retiro de
-- `company_name`, la purga y el aislamiento entre el negocio nuevo y otro.
--
-- Uso:
--   psql "$DATABASE_TEST_URL" -v ON_ERROR_STOP=1 -f testdata/dos_negocios.sql
--   psql "$DATABASE_TEST_URL" -v ON_ERROR_STOP=1 -f tests/signup_invite.sql
-- Requiere poder ejecutar `SET ROLE agenda_app` y `SET ROLE agenda_worker`.
-- Todo se revierte con ROLLBACK. Cada comprobación falla lanzando una excepción.

\set ON_ERROR_STOP on

\echo '=== Issues #889/#893/#895 · pruebas del registro por invitación ==='

BEGIN;

-- HMAC de mentira: la API calcula los verdaderos; aquí solo importa que sean hex de 64 y distintos.
CREATE FUNCTION pg_temp.h(p_text text) RETURNS text LANGUAGE sql IMMUTABLE AS
  $$ SELECT encode(sha256(convert_to(p_text, 'UTF8')), 'hex') $$;
GRANT EXECUTE ON FUNCTION pg_temp.h(text) TO agenda_app, agenda_worker;

DO $$
DECLARE
  v_role text;
  v_table text;
BEGIN
  FOREACH v_role IN ARRAY ARRAY['agenda_app', 'agenda_worker']
  LOOP
    FOREACH v_table IN ARRAY ARRAY['signup_invite', 'signup_challenge']
    LOOP
      IF has_table_privilege(v_role, v_table, 'SELECT')
         OR has_table_privilege(v_role, v_table, 'INSERT')
         OR has_table_privilege(v_role, v_table, 'UPDATE')
         OR has_table_privilege(v_role, v_table, 'DELETE') THEN
        RAISE EXCEPTION '% no debe tener acceso directo a % (DEC-040).', v_role, v_table;
      END IF;
      IF NOT (SELECT relrowsecurity AND relforcerowsecurity FROM pg_class WHERE relname = v_table) THEN
        RAISE EXCEPTION '% debe tener RLS habilitada y forzada.', v_table;
      END IF;
    END LOOP;
  END LOOP;
  IF NOT has_function_privilege('agenda_worker', 'signup_invite_create(text, integer, text)', 'EXECUTE')
     OR has_function_privilege('agenda_app', 'signup_invite_create(text, integer, text)', 'EXECUTE')
     OR NOT has_function_privilege('agenda_worker', 'signup_challenge_purge_expired(integer)', 'EXECUTE')
     OR has_function_privilege('agenda_app', 'signup_challenge_purge_expired(integer)', 'EXECUTE') THEN
    RAISE EXCEPTION 'crear invitaciones y purgar retos es exclusivo de agenda_worker.';
  END IF;
  IF NOT has_function_privilege('agenda_app', 'signup_invite_account_type(text)', 'EXECUTE')
     OR NOT has_function_privilege('agenda_app', 'signup_email_taken(text)', 'EXECUTE')
     OR NOT has_function_privilege('agenda_app', 'signup_challenge_request(text, text, text, text, integer, integer, integer, integer)', 'EXECUTE')
     OR NOT has_function_privilege('agenda_app',
          'signup_invite_redeem(text, text, text, text, text, text, text, text, bytea, text, text, text, integer, boolean, text, numeric, numeric, boolean)', 'EXECUTE')
     OR has_function_privilege('agenda_worker', 'signup_invite_account_type(text)', 'EXECUTE')
     OR has_function_privilege('agenda_worker', 'signup_email_taken(text)', 'EXECUTE')
     OR has_function_privilege('agenda_worker', 'signup_challenge_request(text, text, text, text, integer, integer, integer, integer)', 'EXECUTE')
     OR has_function_privilege('agenda_worker',
          'signup_invite_redeem(text, text, text, text, text, text, text, text, bytea, text, text, text, integer, boolean, text, numeric, numeric, boolean)', 'EXECUTE') THEN
    RAISE EXCEPTION 'consultar, pedir código y consumir invitaciones es exclusivo de agenda_app.';
  END IF;
  IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'business' AND column_name = 'company_name') THEN
    RAISE EXCEPTION 'business.company_name se retiró (DEC-201).';
  END IF;
END
$$;

-- Invitaciones de prueba, creadas como lo hace el comando interno.
CREATE TEMP TABLE _exp (label text, expires_at timestamptz) ON COMMIT DROP;
GRANT ALL ON _exp TO agenda_worker;
SET LOCAL ROLE agenda_worker;
INSERT INTO _exp SELECT 'a', signup_invite_create(repeat('a', 64), 24, 'empresa');
INSERT INTO _exp SELECT 'b', signup_invite_create(repeat('b', 64), 1, 'empresa');
INSERT INTO _exp SELECT 'c', signup_invite_create(repeat('c', 64), 2, 'empresa');
INSERT INTO _exp SELECT 'd', signup_invite_create(repeat('d', 64), 2, 'independiente');
INSERT INTO _exp SELECT 'g', signup_invite_create(repeat('0', 64), 2, 'empresa');
INSERT INTO _exp SELECT 'k', signup_invite_create(repeat('1', 64), 2, 'independiente');
INSERT INTO _exp SELECT 'l', signup_invite_create(repeat('2', 64), 2, 'independiente');
INSERT INTO _exp SELECT 'm', signup_invite_create(repeat('3', 64), 2, 'empresa');
DO $$
BEGIN
  BEGIN
    PERFORM signup_invite_create(repeat('e', 64), 25, 'empresa');
    RAISE EXCEPTION 'debía rechazar más de 24 horas';
  EXCEPTION WHEN raise_exception THEN
    IF SQLERRM = 'debía rechazar más de 24 horas' THEN RAISE; END IF;
  END;
  BEGIN
    PERFORM signup_invite_create('no-es-un-hash', 2, 'empresa');
    RAISE EXCEPTION 'debía rechazar un token que no es SHA-256';
  EXCEPTION WHEN raise_exception THEN
    IF SQLERRM = 'debía rechazar un token que no es SHA-256' THEN RAISE; END IF;
  END;
  BEGIN
    PERFORM signup_invite_create(repeat('e', 64), 2, 'jefe');
    RAISE EXCEPTION 'debía rechazar un tipo desconocido';
  EXCEPTION WHEN raise_exception THEN
    IF SQLERRM = 'debía rechazar un tipo desconocido' THEN RAISE; END IF;
  END;
  BEGIN
    PERFORM signup_invite_create(repeat('a', 64), 2, 'empresa');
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
  v_outcome text;
  v_retry   integer;
  c_dueno   text := pg_temp.h('correo|nuevo.dueno@ejemplo.test');
BEGIN
  IF signup_invite_account_type(repeat('a', 64)) IS DISTINCT FROM 'empresa'
     OR signup_invite_account_type(repeat('d', 64)) IS DISTINCT FROM 'independiente' THEN
    RAISE EXCEPTION 'el tipo de la invitación se lee por su hash.';
  END IF;
  IF signup_invite_account_type(repeat('9', 64)) IS NOT NULL THEN
    RAISE EXCEPTION 'un token inexistente no tiene tipo.';
  END IF;

  -- Sin código no hay cuenta, y el enlace sigue vigente.
  IF signup_invite_redeem(repeat('a', 64), 'Nuevo.Dueno@Ejemplo.Test', '+573001112233', 'Dueña Nueva', repeat('h', 64),
       'Vibras', 'emerald', 'image/png', '\x89504e47'::bytea, 'email', c_dueno, pg_temp.h('123456'), 5) <> 'code_expired' THEN
    RAISE EXCEPTION 'sin un código pedido no se crea la cuenta.';
  END IF;

  -- Pedir código: el primero se crea; el reenvío inmediato espera.
  SELECT outcome, retry_after INTO v_outcome, v_retry FROM signup_challenge_request(
    repeat('a', 64), 'email', c_dueno, pg_temp.h('111111'), 600, 60, 3, 900);
  IF v_outcome <> 'created' THEN RAISE EXCEPTION 'debía registrar la solicitud, dio %', v_outcome; END IF;
  SELECT outcome, retry_after INTO v_outcome, v_retry FROM signup_challenge_request(
    repeat('a', 64), 'email', c_dueno, pg_temp.h('222222'), 600, 60, 3, 900);
  IF v_outcome <> 'cooldown' OR v_retry < 1 OR v_retry > 60 THEN
    RAISE EXCEPTION 'el reenvío inmediato debía esperar, dio % (%)', v_outcome, v_retry;
  END IF;
  -- Una invitación inexistente no registra solicitudes.
  SELECT outcome INTO v_outcome FROM signup_challenge_request(
    repeat('9', 64), 'email', c_dueno, pg_temp.h('111111'), 600, 60, 3, 900);
  IF v_outcome <> 'invalid_link' THEN RAISE EXCEPTION 'un enlace inexistente no pide código.'; END IF;

  -- Código erróneo: cuenta un intento y NO gasta la invitación.
  IF signup_invite_redeem(repeat('a', 64), 'Nuevo.Dueno@Ejemplo.Test', '+573001112233', 'Dueña Nueva', repeat('h', 64),
       'Vibras', 'emerald', 'image/png', '\x89504e47'::bytea, 'email', c_dueno, pg_temp.h('000000'), 5) <> 'code_wrong' THEN
    RAISE EXCEPTION 'un código erróneo se rechaza.';
  END IF;
  IF signup_invite_account_type(repeat('a', 64)) IS NULL THEN
    RAISE EXCEPTION 'un código erróneo no gasta la invitación.';
  END IF;
  -- Un código de otro contacto tampoco sirve (el de WhatsApp no abre el de correo).
  IF signup_invite_redeem(repeat('a', 64), 'Nuevo.Dueno@Ejemplo.Test', '+573001112233', 'Dueña Nueva', repeat('h', 64),
       'Vibras', 'emerald', 'image/png', '\x89504e47'::bytea, 'whatsapp', pg_temp.h('tel|+573001112233'), pg_temp.h('111111'), 5) <> 'code_expired' THEN
    RAISE EXCEPTION 'un código no sirve para otro canal ni otro contacto.';
  END IF;

  -- Código correcto por correo: crea todo; el correo queda verificado y el teléfono no.
  IF signup_invite_redeem(repeat('a', 64), 'Nuevo.Dueno@Ejemplo.Test', '+573001112233', 'Dueña Nueva', repeat('h', 64),
       'Vibras', 'emerald', 'image/png', '\x89504e47'::bytea, 'email', c_dueno, pg_temp.h('111111'), 5) <> 'created' THEN
    RAISE EXCEPTION 'con el código correcto debía crear la cuenta.';
  END IF;

  -- El mismo enlace no sirve dos veces, ni con el mismo código.
  IF signup_invite_account_type(repeat('a', 64)) IS NOT NULL THEN
    RAISE EXCEPTION 'una invitación usada deja de ser vigente.';
  END IF;
  IF signup_invite_redeem(repeat('a', 64), 'otra@ejemplo.test', '+573001112244', 'Otra', repeat('h', 64),
       'Otro', 'brass', NULL, NULL, 'email', c_dueno, pg_temp.h('111111'), 5) <> 'invalid_link' THEN
    RAISE EXCEPTION 'un enlace usado no vuelve a registrar.';
  END IF;
END
$$;

-- Reenvío: uno nuevo invalida el anterior; el tope por contacto; los intentos se agotan; el correo repetido.
DO $$
DECLARE
  v_outcome text;
  v_retry   integer;
  c_copia   text := pg_temp.h('correo|nuevo.dueno@ejemplo.test');
BEGIN
  -- Invitación 'b': código pedido, vencido a mano más abajo.
  PERFORM signup_challenge_request(repeat('b', 64), 'email', c_copia, pg_temp.h('333333'), 600, 0, 3, 900);
  PERFORM signup_challenge_request(repeat('b', 64), 'email', c_copia, pg_temp.h('444444'), 600, 0, 3, 900);
  -- El primero (333333) quedó invalidado por el segundo.
  IF signup_invite_redeem(repeat('b', 64), 'NUEVO.DUENO@ejemplo.test', '+573001112255', 'Copia', repeat('h', 64),
       'Copia', 'brass', NULL, NULL, 'email', c_copia, pg_temp.h('333333'), 5) <> 'code_wrong' THEN
    RAISE EXCEPTION 'pedir otro código invalida el anterior.';
  END IF;
  -- Con el vigente y un correo ya registrado: no crea nada y el enlace sigue vigente.
  IF signup_invite_redeem(repeat('b', 64), 'NUEVO.DUENO@ejemplo.test', '+573001112255', 'Copia', repeat('h', 64),
       'Copia', 'brass', NULL, NULL, 'email', c_copia, pg_temp.h('444444'), 5) <> 'email_taken' THEN
    RAISE EXCEPTION 'un correo repetido se rechaza.';
  END IF;
  IF signup_invite_account_type(repeat('b', 64)) IS NULL THEN
    RAISE EXCEPTION 'con correo repetido el enlace sigue vigente.';
  END IF;
  -- Un correo ya registrado no gastó el código: con otro correo distinto no aplica (otro contacto).
  IF NOT signup_email_taken('NUEVO.DUENO@ejemplo.test') OR signup_email_taken('libre@ejemplo.test') THEN
    RAISE EXCEPTION 'signup_email_taken distingue correos con cuenta.';
  END IF;

  -- Tope por contacto: la tercera solicitud entra, la cuarta no.
  PERFORM signup_challenge_request(repeat('b', 64), 'email', c_copia, pg_temp.h('555555'), 600, 0, 3, 900);
  SELECT outcome, retry_after INTO v_outcome, v_retry FROM signup_challenge_request(
    repeat('b', 64), 'email', c_copia, pg_temp.h('666666'), 600, 0, 3, 900);
  IF v_outcome <> 'contact_limit' OR v_retry < 1 OR v_retry > 900 THEN
    RAISE EXCEPTION 'el tope por contacto debía cortar la cuarta solicitud, dio % (%)', v_outcome, v_retry;
  END IF;

  -- Intentos: con 3 como máximo, el tercer error bloquea y luego ni el correcto sirve.
  IF signup_invite_redeem(repeat('b', 64), 'libre@ejemplo.test', '+573001112255', 'Libre', repeat('h', 64),
       'Libre', 'brass', NULL, NULL, 'email', c_copia, pg_temp.h('x1'), 3) <> 'code_wrong'
     OR signup_invite_redeem(repeat('b', 64), 'libre@ejemplo.test', '+573001112255', 'Libre', repeat('h', 64),
       'Libre', 'brass', NULL, NULL, 'email', c_copia, pg_temp.h('x2'), 3) <> 'code_wrong'
     OR signup_invite_redeem(repeat('b', 64), 'libre@ejemplo.test', '+573001112255', 'Libre', repeat('h', 64),
       'Libre', 'brass', NULL, NULL, 'email', c_copia, pg_temp.h('x3'), 3) <> 'code_locked' THEN
    RAISE EXCEPTION 'los intentos se agotan al llegar al máximo.';
  END IF;
  IF signup_invite_redeem(repeat('b', 64), 'libre@ejemplo.test', '+573001112255', 'Libre', repeat('h', 64),
       'Libre', 'brass', NULL, NULL, 'email', c_copia, pg_temp.h('555555'), 3) <> 'code_locked' THEN
    RAISE EXCEPTION 'agotados los intentos ni el código correcto sirve.';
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

  IF NOT EXISTS (SELECT 1 FROM business WHERE id = v_biz AND name = 'Vibras'
                   AND brand_accent = 'emerald' AND public_slug IS NULL AND contact_email IS NULL AND contact_phone IS NULL) THEN
    RAISE EXCEPTION 'el negocio nuevo lleva su nombre y color, sin slug ni contacto público.';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM staff_user WHERE id = v_user AND business_id = v_biz
                   AND email = 'nuevo.dueno@ejemplo.test' AND phone = '+573001112233'
                   AND email_verified_at IS NOT NULL AND phone_verified_at IS NULL AND is_active) THEN
    RAISE EXCEPTION 'el dueño se crea con el correo en minúsculas verificado y el teléfono sin verificar.';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM staff_credential WHERE staff_user_id = v_user AND password_algorithm = 'argon2id') THEN
    RAISE EXCEPTION 'el dueño tiene credencial.';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM staff_user_role WHERE staff_user_id = v_user AND role = 'empresa')
     OR EXISTS (SELECT 1 FROM staff_user_role WHERE staff_user_id = v_user AND role <> 'empresa') THEN
    RAISE EXCEPTION 'el dueño de una invitación de empresa solo tiene el rol empresa (DEC-134).';
  END IF;
  IF EXISTS (SELECT 1 FROM professional WHERE business_id = v_biz) THEN
    RAISE EXCEPTION 'una cuenta de empresa nace sin fichas de profesional.';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM business_logo WHERE business_id = v_biz AND content_type = 'image/png') THEN
    RAISE EXCEPTION 'el logo se guarda con el negocio.';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM signup_challenge WHERE consumed_at IS NOT NULL AND invite_id =
                   (SELECT id FROM signup_invite WHERE token_hash = repeat('a', 64))) THEN
    RAISE EXCEPTION 'el código verificado queda consumido.';
  END IF;
  -- El registro fallido por correo repetido no dejó ningún negocio huérfano.
  IF EXISTS (SELECT 1 FROM business WHERE name IN ('Copia', 'Otro', 'Libre')) THEN
    RAISE EXCEPTION 'un registro rechazado no debe dejar un negocio.';
  END IF;
  -- Sin datos en claro en el reto.
  IF EXISTS (SELECT 1 FROM signup_challenge WHERE code_hash !~ '^[0-9a-f]{64}$' OR contact_hash !~ '^[0-9a-f]{64}$') THEN
    RAISE EXCEPTION 'el reto solo guarda HMAC.';
  END IF;
END
$$;

-- Cuenta independiente por WhatsApp: rol independiente, ficha vinculada y teléfono verificado.
SET LOCAL ROLE agenda_app;
DO $$
BEGIN
  PERFORM signup_challenge_request(repeat('d', 64), 'whatsapp', pg_temp.h('tel|+573009998877'), pg_temp.h('777777'), 600, 60, 3, 900);
  IF signup_invite_redeem(repeat('d', 64), 'solo@ejemplo.test', '+573009998877', 'Barbero Solo', repeat('h', 64),
       'Negocio de Barbero Solo', 'brass', NULL, NULL, 'whatsapp', pg_temp.h('tel|+573009998877'), pg_temp.h('777777'), 5,
       false) <> 'created' THEN
    RAISE EXCEPTION 'la invitación independiente debía crear la cuenta.';
  END IF;
END
$$;
RESET ROLE;

DO $$
DECLARE
  v_biz  uuid;
  v_user uuid;
BEGIN
  SELECT business_id, staff_user_id INTO v_biz, v_user FROM signup_invite WHERE token_hash = repeat('d', 64);
  IF NOT EXISTS (SELECT 1 FROM staff_user WHERE id = v_user AND phone_verified_at IS NOT NULL AND email_verified_at IS NULL) THEN
    RAISE EXCEPTION 'por WhatsApp queda verificado el teléfono y no el correo.';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM staff_user_role WHERE staff_user_id = v_user AND role = 'independiente')
     OR EXISTS (SELECT 1 FROM staff_user_role WHERE staff_user_id = v_user AND role <> 'independiente') THEN
    RAISE EXCEPTION 'el independiente solo tiene el rol independiente (DEC-134).';
  END IF;
  IF (SELECT count(*) FROM professional WHERE business_id = v_biz AND staff_user_id = v_user AND full_name = 'Barbero Solo') <> 1
     OR (SELECT count(*) FROM professional WHERE business_id = v_biz) <> 1 THEN
    RAISE EXCEPTION 'el negocio independiente nace con UNA ficha vinculada a su dueño.';
  END IF;
  -- Cambiar el correo anula su verificación (como el teléfono).
  UPDATE staff_user SET email = 'otro.solo@ejemplo.test', email_verified_at = now() WHERE id = v_user;
  UPDATE staff_user SET email = 'solo.nuevo@ejemplo.test' WHERE id = v_user;
  IF (SELECT email_verified_at FROM staff_user WHERE id = v_user) IS NOT NULL THEN
    RAISE EXCEPTION 'un correo nuevo no hereda la verificación del anterior.';
  END IF;
END
$$;


-- Ubicación del independiente (#895, DEC-202).
-- «No»: el negocio nace sin lugar que mostrar (la reserva pública no muestra «Dónde estamos») y sin
-- domicilio; el de «Barbero Solo» (arriba) respondió No.
DO $$
DECLARE
  v_biz uuid := (SELECT business_id FROM signup_invite WHERE token_hash = repeat('d', 64));
BEGIN
  IF NOT EXISTS (SELECT 1 FROM business WHERE id = v_biz AND has_physical_location = false
                    AND address IS NULL AND latitude IS NULL AND longitude IS NULL AND offers_home_service = false) THEN
    RAISE EXCEPTION 'con No, el negocio nace sin lugar, sin dirección ni punto y sin domicilio.';
  END IF;
END
$$;

-- «Sí» con dirección, punto y domicilio: se guardan en el negocio recién creado.
SET LOCAL ROLE agenda_app;
DO $$
BEGIN
  PERFORM signup_challenge_request(repeat('1', 64), 'email', pg_temp.h('correo|con.lugar@ejemplo.test'), pg_temp.h('121212'), 600, 60, 3, 900);
  -- Un error de contrato no gasta un intento ni el código: falta la respuesta sobre el lugar...
  BEGIN
    PERFORM signup_invite_redeem(repeat('1', 64), 'con.lugar@ejemplo.test', '+573001110001', 'Con Lugar', repeat('h', 64),
      'Estudio Lugar', 'emerald', NULL, NULL, 'email', pg_temp.h('correo|con.lugar@ejemplo.test'), pg_temp.h('121212'), 5);
    RAISE EXCEPTION 'el independiente sin respuesta sobre el lugar debía rechazarse';
  EXCEPTION WHEN raise_exception THEN
    IF SQLERRM = 'el independiente sin respuesta sobre el lugar debía rechazarse' THEN RAISE; END IF;
  END;
  -- ...con lugar pero sin dirección...
  BEGIN
    PERFORM signup_invite_redeem(repeat('1', 64), 'con.lugar@ejemplo.test', '+573001110001', 'Con Lugar', repeat('h', 64),
      'Estudio Lugar', 'emerald', NULL, NULL, 'email', pg_temp.h('correo|con.lugar@ejemplo.test'), pg_temp.h('121212'), 5, true, '   ');
    RAISE EXCEPTION 'un lugar sin dirección debía rechazarse';
  EXCEPTION WHEN raise_exception THEN
    IF SQLERRM = 'un lugar sin dirección debía rechazarse' THEN RAISE; END IF;
  END;
  -- ...y sin lugar pero con dirección.
  BEGIN
    PERFORM signup_invite_redeem(repeat('1', 64), 'con.lugar@ejemplo.test', '+573001110001', 'Con Lugar', repeat('h', 64),
      'Estudio Lugar', 'emerald', NULL, NULL, 'email', pg_temp.h('correo|con.lugar@ejemplo.test'), pg_temp.h('121212'), 5, false, 'Calle 1 # 2-3');
    RAISE EXCEPTION 'una dirección sin lugar debía rechazarse';
  EXCEPTION WHEN raise_exception THEN
    IF SQLERRM = 'una dirección sin lugar debía rechazarse' THEN RAISE; END IF;
  END;
  IF signup_invite_account_type(repeat('1', 64)) IS NULL THEN
    RAISE EXCEPTION 'un error de contrato no gasta la invitación.';
  END IF;
  IF signup_invite_redeem(repeat('1', 64), 'con.lugar@ejemplo.test', '+573001110001', 'Con Lugar', repeat('h', 64),
       'Estudio Lugar', 'emerald', NULL, NULL, 'email', pg_temp.h('correo|con.lugar@ejemplo.test'), pg_temp.h('121212'), 5,
       true, '  Calle 10 # 5-20,   Bogotá ', 4.653200, -74.083600, true) <> 'created' THEN
    RAISE EXCEPTION 'con lugar y domicilio debía crear la cuenta (y los errores de contrato no gastaron intentos).';
  END IF;
END
$$;
RESET ROLE;

DO $$
DECLARE
  v_biz uuid := (SELECT business_id FROM signup_invite WHERE token_hash = repeat('1', 64));
BEGIN
  IF NOT EXISTS (SELECT 1 FROM business WHERE id = v_biz AND has_physical_location = true
                    AND address = 'Calle 10 # 5-20,   Bogotá' AND latitude = 4.653200 AND longitude = -74.083600
                    AND offers_home_service = true) THEN
    RAISE EXCEPTION 'con Sí se guardan la dirección (recortada), el punto y el domicilio.';
  END IF;
END
$$;

-- «Sí» sin punto resuelto (el servidor no pudo ubicarla): se guarda la dirección sola, que Configuración
-- sabe completar; «No» con domicilio: sin lugar pero atiende a domicilio. Son dos cuentas distintas.
SET LOCAL ROLE agenda_app;
DO $$
BEGIN
  PERFORM signup_challenge_request(repeat('2', 64), 'email', pg_temp.h('correo|domicilio@ejemplo.test'), pg_temp.h('343434'), 600, 60, 3, 900);
  IF signup_invite_redeem(repeat('2', 64), 'domicilio@ejemplo.test', '+573001110002', 'Domicilio', repeat('h', 64),
       'Solo Domicilio', 'sapphire', NULL, NULL, 'email', pg_temp.h('correo|domicilio@ejemplo.test'), pg_temp.h('343434'), 5,
       false, NULL, NULL, NULL, true) <> 'created' THEN
    RAISE EXCEPTION 'sin lugar y con domicilio debía crear la cuenta.';
  END IF;
END
$$;
RESET ROLE;

DO $$
DECLARE
  v_biz uuid := (SELECT business_id FROM signup_invite WHERE token_hash = repeat('2', 64));
BEGIN
  IF NOT EXISTS (SELECT 1 FROM business WHERE id = v_biz AND has_physical_location = false AND address IS NULL
                    AND offers_home_service = true) THEN
    RAISE EXCEPTION 'sin lugar y con domicilio: no hay lugar que mostrar pero sí domicilio (DEC-131 es independiente).';
  END IF;
END
$$;

-- La cuenta de empresa no pregunta por el lugar: pasarlo es un error de contrato.
SET LOCAL ROLE agenda_app;
DO $$
BEGIN
  PERFORM signup_challenge_request(repeat('3', 64), 'email', pg_temp.h('correo|emp@ejemplo.test'), pg_temp.h('565656'), 600, 60, 3, 900);
  BEGIN
    PERFORM signup_invite_redeem(repeat('3', 64), 'emp@ejemplo.test', '+573001110003', 'Emp', repeat('h', 64),
      'Emp', 'brass', NULL, NULL, 'email', pg_temp.h('correo|emp@ejemplo.test'), pg_temp.h('565656'), 5, true, 'Calle 1 # 2-3');
    RAISE EXCEPTION 'una empresa con ubicación debía rechazarse';
  EXCEPTION WHEN raise_exception THEN
    IF SQLERRM = 'una empresa con ubicación debía rechazarse' THEN RAISE; END IF;
  END;
  IF signup_invite_account_type(repeat('3', 64)) IS NULL THEN RAISE EXCEPTION 'el rechazo no gasta la invitación.'; END IF;
  -- Sin ubicación (como el API anterior, con 13 argumentos) la empresa nace como siempre.
  IF signup_invite_redeem(repeat('3', 64), 'emp@ejemplo.test', '+573001110003', 'Emp', repeat('h', 64),
       'Emp', 'brass', NULL, NULL, 'email', pg_temp.h('correo|emp@ejemplo.test'), pg_temp.h('565656'), 5) <> 'created' THEN
    RAISE EXCEPTION 'la empresa sin ubicación debía crear la cuenta.';
  END IF;
END
$$;
RESET ROLE;

DO $$
DECLARE
  v_biz uuid := (SELECT business_id FROM signup_invite WHERE token_hash = repeat('3', 64));
BEGIN
  IF NOT EXISTS (SELECT 1 FROM business WHERE id = v_biz AND has_physical_location = true AND address IS NULL
                    AND offers_home_service = false) THEN
    RAISE EXCEPTION 'la empresa nace como antes: local por omisión sin dirección, sin domicilio.';
  END IF;
END
$$;

-- Aislamiento (dos negocios): otro negocio no ve la dirección del recién creado.
DO $$
DECLARE
  v_new   uuid := (SELECT business_id FROM signup_invite WHERE token_hash = repeat('1', 64));
  v_other uuid := '11111111-1111-1111-1111-111111111111';
BEGIN
  PERFORM set_config('app.business_id', v_other::text, true);
  SET LOCAL ROLE agenda_app;
  IF EXISTS (SELECT 1 FROM business WHERE id = v_new) THEN
    RAISE EXCEPTION 'otro negocio no debe ver la dirección del negocio nuevo (RN-TEN-01).';
  END IF;
  PERFORM set_config('app.business_id', v_new::text, true);
  IF (SELECT address FROM business WHERE id = v_new) IS DISTINCT FROM 'Calle 10 # 5-20,   Bogotá' THEN
    RAISE EXCEPTION 'el negocio nuevo ve su propia dirección.';
  END IF;
  RESET ROLE;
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

-- Vencimiento: una invitación vencida no registra ni pide códigos; un código vencido no sirve.
SET LOCAL ROLE agenda_app;
SELECT outcome FROM signup_challenge_request(repeat('0', 64), 'email', pg_temp.h('correo|tarde@ejemplo.test'), pg_temp.h('888888'), 600, 60, 3, 900);
RESET ROLE;
UPDATE signup_challenge SET created_at = now() - interval '20 minutes', expires_at = now() - interval '10 minutes'
 WHERE invite_id = (SELECT id FROM signup_invite WHERE token_hash = repeat('0', 64));
UPDATE signup_invite SET created_at = now() - interval '3 hours', expires_at = now() - interval '1 hour'
 WHERE token_hash = repeat('c', 64);
SET LOCAL ROLE agenda_app;
DO $$
BEGIN
  IF signup_invite_account_type(repeat('c', 64)) IS NOT NULL THEN RAISE EXCEPTION 'una invitación vencida no es vigente.'; END IF;
  IF signup_invite_redeem(repeat('c', 64), 'tarde@ejemplo.test', '+573001112266', 'Tarde', repeat('h', 64),
       'Tarde', 'brass', NULL, NULL, 'email', pg_temp.h('correo|tarde@ejemplo.test'), pg_temp.h('888888'), 5) <> 'invalid_link' THEN
    RAISE EXCEPTION 'una invitación vencida no registra.';
  END IF;
  IF (SELECT outcome FROM signup_challenge_request(repeat('c', 64), 'email', pg_temp.h('x'), pg_temp.h('y'), 600, 60, 3, 900)) <> 'invalid_link' THEN
    RAISE EXCEPTION 'una invitación vencida no pide códigos.';
  END IF;
  -- Invitación vigente ('0') con el código vencido: se pide uno nuevo.
  IF signup_invite_redeem(repeat('0', 64), 'tarde@ejemplo.test', '+573001112266', 'Tarde', repeat('h', 64),
       'Tarde', 'brass', NULL, NULL, 'email', pg_temp.h('correo|tarde@ejemplo.test'), pg_temp.h('888888'), 5) <> 'code_expired' THEN
    RAISE EXCEPTION 'un código vencido no crea la cuenta.';
  END IF;
  IF signup_invite_account_type(repeat('0', 64)) IS NULL THEN
    RAISE EXCEPTION 'un código vencido no gasta la invitación.';
  END IF;
END
$$;
RESET ROLE;

-- Purga: solo los vencidos hace más de una hora, y solo el worker.
UPDATE signup_challenge SET created_at = now() - interval '3 hours', expires_at = now() - interval '2 hours'
 WHERE invite_id = (SELECT id FROM signup_invite WHERE token_hash = repeat('0', 64));
SET LOCAL ROLE agenda_worker;
DO $$
DECLARE
  v_deleted integer;
BEGIN
  v_deleted := signup_challenge_purge_expired(100);
  IF v_deleted <> 1 THEN RAISE EXCEPTION 'la purga borra solo el reto vencido hace más de una hora, borró %', v_deleted; END IF;
END
$$;
RESET ROLE;

-- El tope de 24 h y la forma del tipo también los exige la tabla, no solo la función.
DO $$
BEGIN
  BEGIN
    INSERT INTO signup_invite (token_hash, created_at, expires_at)
    VALUES (repeat('f', 64), now(), now() + interval '25 hours');
    RAISE EXCEPTION 'la tabla debía rechazar un vencimiento de más de 24 horas';
  EXCEPTION WHEN check_violation THEN NULL;
  END;
  BEGIN
    INSERT INTO signup_invite (token_hash, expires_at, account_type)
    VALUES (repeat('f', 64), now() + interval '1 hour', 'otro');
    RAISE EXCEPTION 'la tabla debía rechazar un tipo desconocido';
  EXCEPTION WHEN check_violation THEN NULL;
  END;
END
$$;

ROLLBACK;

\echo '=== Issues #889/#893/#895 · todas las pruebas pasaron ==='
