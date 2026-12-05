-- Pruebas SQL del issue #891 (DEC-200): WhatsApp como segundo canal de los avisos al
-- profesional. Cubren privilegios (el teléfono lo escribe la aplicación; el estado de envío
-- solo el worker), el canal por omisión y su CHECK, el formato E.164 del teléfono, el reclamo
-- del resumen según el contacto del canal, la entrega por token vigente, el canal enviado que
-- no se repite, la evidencia con el canal de la preferencia y el aislamiento entre dos negocios.
--
-- Uso:
--   psql "$DATABASE_TEST_URL" -v ON_ERROR_STOP=1 -f testdata/dos_negocios.sql
--   psql "$DATABASE_TEST_URL" -v ON_ERROR_STOP=1 -f tests/professional_notice_whatsapp.sql
-- Requiere poder ejecutar `SET ROLE agenda_app` y `SET ROLE agenda_worker`.
-- Todo se revierte con ROLLBACK. Cada comprobación falla lanzando una excepción.

\set ON_ERROR_STOP on

\echo '=== Issue #891 · pruebas de WhatsApp en los avisos al profesional ==='

DO $$
DECLARE
  v_fn text;
BEGIN
  FOREACH v_fn IN ARRAY ARRAY[
    'professional_notice_delivery(uuid, uuid)',
    'professional_notice_channel_sent(uuid, uuid, text, timestamptz)']
  LOOP
    IF NOT has_function_privilege('agenda_worker', v_fn, 'EXECUTE') THEN
      RAISE EXCEPTION 'agenda_worker debe poder ejecutar %.', v_fn;
    END IF;
    IF has_function_privilege('agenda_app', v_fn, 'EXECUTE') THEN
      RAISE EXCEPTION 'agenda_app no debe poder ejecutar % (exclusivo del worker).', v_fn;
    END IF;
    IF NOT (SELECT prosecdef FROM pg_proc WHERE oid = v_fn::regprocedure) THEN
      RAISE EXCEPTION '% debe ser SECURITY DEFINER.', v_fn;
    END IF;
  END LOOP;

  IF NOT has_column_privilege('agenda_app', 'professional', 'notice_phone', 'UPDATE') THEN
    RAISE EXCEPTION 'agenda_app debe poder guardar professional.notice_phone.';
  END IF;
  IF has_column_privilege('agenda_app', 'professional_notice', 'email_sent_at', 'UPDATE')
     OR has_column_privilege('agenda_app', 'professional_notice', 'whatsapp_sent_at', 'UPDATE')
     OR has_column_privilege('agenda_app', 'professional_notice', 'email_sent_at', 'INSERT')
     OR has_column_privilege('agenda_app', 'professional_notice', 'whatsapp_sent_at', 'INSERT') THEN
    RAISE EXCEPTION 'el estado de envío por canal solo lo escribe el worker.';
  END IF;
END
$$;
\echo 'privilegios OK'

BEGIN;
RESET ROLE;

UPDATE business SET timezone = 'America/Bogota'
 WHERE id IN ('11111111-1111-1111-1111-111111111111', '22222222-2222-2222-2222-222222222222');

-- A: solo teléfono · B: solo correo · C: ambos · D: otro negocio, solo teléfono.
INSERT INTO professional (id, business_id, full_name, notice_email, notice_phone) VALUES
  ('b8910001-0000-4000-8000-00000000000a', '11111111-1111-1111-1111-111111111111', 'Prof WA solo teléfono', NULL, '+573001112233'),
  ('b8910001-0000-4000-8000-00000000000b', '11111111-1111-1111-1111-111111111111', 'Prof WA solo correo', 'wa.b@ejemplo.test', NULL),
  ('b8910001-0000-4000-8000-00000000000c', '11111111-1111-1111-1111-111111111111', 'Prof WA ambos', 'wa.c@ejemplo.test', '+573004445566'),
  ('b8910001-0000-4000-8000-00000000000d', '22222222-2222-2222-2222-222222222222', 'Prof WA otro negocio', NULL, '+573007778899');

-- El canal por omisión es el correo.
INSERT INTO professional_notice_setting (business_id, professional_id) VALUES
  ('11111111-1111-1111-1111-111111111111', 'b8910001-0000-4000-8000-00000000000b');
DO $$
BEGIN
  IF (SELECT channel FROM professional_notice_setting WHERE professional_id = 'b8910001-0000-4000-8000-00000000000b') <> 'email' THEN
    RAISE EXCEPTION 'el canal por omisión debe ser email.';
  END IF;
END
$$;

INSERT INTO professional_notice_setting (business_id, professional_id, channel) VALUES
  ('11111111-1111-1111-1111-111111111111', 'b8910001-0000-4000-8000-00000000000a', 'whatsapp'),
  ('11111111-1111-1111-1111-111111111111', 'b8910001-0000-4000-8000-00000000000c', 'both'),
  ('22222222-2222-2222-2222-222222222222', 'b8910001-0000-4000-8000-00000000000d', 'whatsapp');

-- CHECK del canal y del teléfono.
DO $$
DECLARE
  v_bad text;
BEGIN
  BEGIN
    UPDATE professional_notice_setting SET channel = 'sms' WHERE professional_id = 'b8910001-0000-4000-8000-00000000000a';
    RAISE EXCEPTION 'el canal «sms» no debe aceptarse.';
  EXCEPTION WHEN check_violation THEN NULL;
  END;
  FOREACH v_bad IN ARRAY ARRAY['3001112233', '+0573001112233', '+57 300 111 2233', '+5730011122334567890'] LOOP
    BEGIN
      UPDATE professional SET notice_phone = v_bad WHERE id = 'b8910001-0000-4000-8000-00000000000b';
      RAISE EXCEPTION 'el teléfono % no debe aceptarse.', v_bad;
    EXCEPTION WHEN check_violation THEN NULL;
    END;
  END LOOP;
END
$$;
\echo 'canal y teléfono OK'

-- E: canal WhatsApp pero solo correo · F: canal correo pero solo teléfono. Ninguno tiene el
-- contacto de SU canal: el reclamo no les programa resumen.
INSERT INTO professional (id, business_id, full_name, notice_email, notice_phone) VALUES
  ('b8910001-0000-4000-8000-00000000000e', '11111111-1111-1111-1111-111111111111', 'Prof WA canal sin teléfono', 'wa.e@ejemplo.test', NULL),
  ('b8910001-0000-4000-8000-00000000000f', '11111111-1111-1111-1111-111111111111', 'Prof WA canal correo sin correo', NULL, '+573009990000');
INSERT INTO professional_notice_setting (business_id, professional_id, channel) VALUES
  ('11111111-1111-1111-1111-111111111111', 'b8910001-0000-4000-8000-00000000000e', 'whatsapp'),
  ('11111111-1111-1111-1111-111111111111', 'b8910001-0000-4000-8000-00000000000f', 'email');

INSERT INTO service (id, business_id, name, duration_minutes, price_amount, price_currency) VALUES
  ('b8910002-0000-4000-8000-00000000000a', '11111111-1111-1111-1111-111111111111', 'Corte WA', 30, 20000.00, 'COP');
INSERT INTO customer (id, business_id, full_name, email) VALUES
  ('b8910003-0000-4000-8000-00000000000a', '11111111-1111-1111-1111-111111111111', 'Cliente WA', 'cliente.wa@ejemplo.test');

-- ---------------------------------------------------------------------------
-- Worker: reclamo del resumen según el contacto del canal
-- ---------------------------------------------------------------------------
DELETE FROM professional_notice;
SET ROLE agenda_worker;
DO $$
DECLARE
  v_count integer;
BEGIN
  -- 7:05 a. m. en Bogotá: A (WhatsApp+teléfono), B (correo), C (ambos) y D (otro negocio,
  -- WhatsApp+teléfono) tienen su contacto; E y F no. Los profesionales de las pruebas anteriores
  -- (#887) no tienen fila de preferencias y siguen en correo.
  SELECT count(*) INTO v_count FROM professional_notice_claim(50, 120, 5, '2099-01-07T12:05:00Z');
  IF v_count < 4 THEN RAISE EXCEPTION 'debían programarse al menos los 4 resúmenes con contacto (hay %).', v_count; END IF;
END
$$;
RESET ROLE;
DO $$
BEGIN
  IF (SELECT count(*) FROM professional_notice WHERE kind = 'digest'
       AND professional_id IN ('b8910001-0000-4000-8000-00000000000a', 'b8910001-0000-4000-8000-00000000000b',
                               'b8910001-0000-4000-8000-00000000000c', 'b8910001-0000-4000-8000-00000000000d')) <> 4 THEN
    RAISE EXCEPTION 'A, B, C y D deben tener resumen programado.';
  END IF;
  IF EXISTS (SELECT 1 FROM professional_notice WHERE kind = 'digest'
              AND professional_id IN ('b8910001-0000-4000-8000-00000000000e', 'b8910001-0000-4000-8000-00000000000f')) THEN
    RAISE EXCEPTION 'sin el contacto de su canal no se programa resumen (E y F).';
  END IF;
END
$$;
\echo 'reclamo por canal OK'

-- ---------------------------------------------------------------------------
-- Entrega, canal enviado y evidencia
-- ---------------------------------------------------------------------------
-- El worker no lee la tabla: los identificadores se pasan por parámetros de sesión.
SELECT set_config('t.a_id', id::text, false) FROM professional_notice
 WHERE professional_id = 'b8910001-0000-4000-8000-00000000000a' AND kind = 'digest';
SELECT set_config('t.c_id', id::text, false) FROM professional_notice
 WHERE professional_id = 'b8910001-0000-4000-8000-00000000000c' AND kind = 'digest';
SET ROLE agenda_worker;
DO $$
DECLARE
  v_a_id uuid; v_a_tok uuid;
  v_c_id uuid; v_c_tok uuid;
  v_channel text; v_phone text; v_em boolean; v_wa boolean;
  v_row record;
BEGIN
  -- Los resúmenes ya están en proceso: se leen sus tokens con un lease vencido.
  FOR v_row IN SELECT * FROM professional_notice_claim(50, 120, 5, '2099-01-07T13:00:00Z') LOOP
    IF v_row.notice_id = current_setting('t.a_id')::uuid THEN
      v_a_id := v_row.notice_id; v_a_tok := v_row.claim_token;
    ELSIF v_row.notice_id = current_setting('t.c_id')::uuid THEN
      v_c_id := v_row.notice_id; v_c_tok := v_row.claim_token;
    END IF;
  END LOOP;
  IF v_a_id IS NULL OR v_c_id IS NULL THEN RAISE EXCEPTION 'debían reclamarse los resúmenes de A y C.'; END IF;

  SELECT channel, recipient_phone, email_sent, whatsapp_sent INTO v_channel, v_phone, v_em, v_wa
    FROM professional_notice_delivery(v_a_id, v_a_tok);
  IF v_channel <> 'whatsapp' OR v_phone <> '+573001112233' OR v_em OR v_wa THEN
    RAISE EXCEPTION 'la entrega de A debe decir whatsapp, su teléfono y nada enviado.';
  END IF;
  IF EXISTS (SELECT 1 FROM professional_notice_delivery(v_a_id, gen_random_uuid())) THEN
    RAISE EXCEPTION 'un token ajeno no debe leer la entrega (ni el teléfono).';
  END IF;

  -- El canal enviado se marca una vez y con el token vigente.
  IF professional_notice_channel_sent(v_c_id, gen_random_uuid(), 'email') THEN
    RAISE EXCEPTION 'un token ajeno no debe marcar un canal.';
  END IF;
  IF NOT professional_notice_channel_sent(v_c_id, v_c_tok, 'email', '2099-01-07T13:01:00Z') THEN
    RAISE EXCEPTION 'con el token vigente el canal debe marcarse.';
  END IF;
  PERFORM professional_notice_channel_sent(v_c_id, v_c_tok, 'email', '2099-01-07T13:05:00Z');
  SELECT email_sent, whatsapp_sent INTO v_em, v_wa FROM professional_notice_delivery(v_c_id, v_c_tok);
  IF NOT v_em OR v_wa THEN RAISE EXCEPTION 'en C debe constar el correo y faltar el WhatsApp.'; END IF;
  BEGIN
    PERFORM professional_notice_channel_sent(v_c_id, v_c_tok, 'sms');
    RAISE EXCEPTION 'un canal desconocido no debe aceptarse.';
  EXCEPTION WHEN raise_exception THEN
    IF SQLERRM NOT LIKE '%canal inválido%' THEN RAISE; END IF;
  END;

  -- El WhatsApp de C sale en el reintento; luego el cierre deja la evidencia del canal de la preferencia.
  PERFORM professional_notice_channel_sent(v_c_id, v_c_tok, 'whatsapp', '2099-01-07T13:10:00Z');
  IF NOT professional_notice_finish(v_a_id, v_a_tok, 'sent', NULL, NULL, 5, '2099-01-07T13:11:00Z')
     OR NOT professional_notice_finish(v_c_id, v_c_tok, 'sent', NULL, NULL, 5, '2099-01-07T13:12:00Z') THEN
    RAISE EXCEPTION 'los cierres con el token vigente deben aplicarse.';
  END IF;
END
$$;
RESET ROLE;
DO $$
BEGIN
  IF (SELECT channel FROM professional_notice_attempt WHERE notice_id =
        (SELECT id FROM professional_notice WHERE professional_id = 'b8910001-0000-4000-8000-00000000000a' AND kind = 'digest')
        AND outcome = 'sent') <> 'whatsapp' THEN
    RAISE EXCEPTION 'la evidencia de A debe decir whatsapp.';
  END IF;
  IF (SELECT channel FROM professional_notice_attempt WHERE notice_id =
        (SELECT id FROM professional_notice WHERE professional_id = 'b8910001-0000-4000-8000-00000000000c' AND kind = 'digest')
        AND outcome = 'sent') <> 'both' THEN
    RAISE EXCEPTION 'la evidencia de C debe decir both.';
  END IF;
  IF (SELECT count(*) FROM professional_notice WHERE email_sent_at IS NOT NULL AND whatsapp_sent_at IS NOT NULL) <> 1 THEN
    RAISE EXCEPTION 'solo C debe tener los dos canales enviados.';
  END IF;
  -- Evidencia sin datos de contacto.
  IF EXISTS (SELECT 1 FROM professional_notice_attempt WHERE error_code ~ '[@+0-9]{7,}') THEN
    RAISE EXCEPTION 'la evidencia no debe llevar teléfonos ni correos.';
  END IF;
END
$$;
\echo 'entrega, canal enviado y evidencia OK'

-- ---------------------------------------------------------------------------
-- Aislamiento entre negocios: el teléfono y el canal de uno no los ve el otro
-- ---------------------------------------------------------------------------
SET ROLE agenda_app;
SELECT set_config('app.business_id', '22222222-2222-2222-2222-222222222222', true);
DO $$
BEGIN
  IF (SELECT count(*) FROM professional WHERE notice_phone IS NOT NULL AND id <> 'b8910001-0000-4000-8000-00000000000d'
       AND full_name LIKE 'Prof WA%') <> 0 THEN
    RAISE EXCEPTION 'RLS: el negocio B no debe ver los teléfonos de A.';
  END IF;
  IF (SELECT count(*) FROM professional_notice_setting WHERE channel <> 'email') <> 1 THEN
    RAISE EXCEPTION 'RLS: el negocio B solo debe ver su propia preferencia de canal.';
  END IF;
  -- La aplicación guarda el teléfono y el canal de su propio negocio.
  UPDATE professional SET notice_phone = '+573001230000' WHERE id = 'b8910001-0000-4000-8000-00000000000d';
  UPDATE professional_notice_setting SET channel = 'both' WHERE professional_id = 'b8910001-0000-4000-8000-00000000000d';
  -- Pero no cambia el de otro negocio: cero filas.
  UPDATE professional SET notice_phone = '+573001239999' WHERE id = 'b8910001-0000-4000-8000-00000000000c';
  IF NOT FOUND THEN NULL; ELSE RAISE EXCEPTION 'RLS: el negocio B no debe poder cambiar el teléfono de un profesional de A.'; END IF;
END
$$;
\echo 'aislamiento OK'

ROLLBACK;
\echo '=== Issue #891 · todas las pruebas pasaron ==='
