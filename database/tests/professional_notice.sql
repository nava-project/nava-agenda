-- Pruebas SQL del issue #887 (DEC-198): cola de avisos por correo al profesional,
-- sus preferencias, plantillas y el resumen diario. Cubren privilegios (el worker
-- solo ejecuta funciones; la aplicación solo encola y lee), RLS entre dos negocios,
-- un solo aviso pendiente por clase y turno, el resumen una sola vez por día local
-- y dentro de su ventana, el reclamo con lease, el contexto con el estado vigente
-- y el cierre por CAS con evidencia sin datos de contacto.
--
-- Uso:
--   psql "$DATABASE_TEST_URL" -v ON_ERROR_STOP=1 -f testdata/dos_negocios.sql
--   psql "$DATABASE_TEST_URL" -v ON_ERROR_STOP=1 -f tests/professional_notice.sql
-- Requiere poder ejecutar `SET ROLE agenda_app` y `SET ROLE agenda_worker`.
-- Todo se revierte con ROLLBACK. Cada comprobación falla lanzando una excepción.

\set ON_ERROR_STOP on

\echo '=== Issue #887 · pruebas de la cola de avisos al profesional ==='

DO $$
DECLARE
  v_table text;
  v_fn    text;
BEGIN
  FOREACH v_table IN ARRAY ARRAY['professional_notice', 'professional_notice_attempt']
  LOOP
    IF has_table_privilege('agenda_worker', v_table, 'SELECT')
       OR has_table_privilege('agenda_worker', v_table, 'INSERT')
       OR has_table_privilege('agenda_worker', v_table, 'UPDATE')
       OR has_table_privilege('agenda_worker', v_table, 'DELETE') THEN
      RAISE EXCEPTION 'agenda_worker no debe tener acceso directo a % (DEC-040).', v_table;
    END IF;
  END LOOP;
  FOREACH v_table IN ARRAY ARRAY['professional_notice', 'professional_notice_attempt',
                                 'professional_notice_setting', 'professional_notice_template']
  LOOP
    IF NOT (SELECT relrowsecurity AND relforcerowsecurity FROM pg_class WHERE relname = v_table) THEN
      RAISE EXCEPTION '% debe tener RLS habilitada y forzada.', v_table;
    END IF;
  END LOOP;

  FOREACH v_fn IN ARRAY ARRAY[
    'professional_notice_claim(integer, integer, integer, timestamptz)',
    'professional_notice_context(uuid, uuid)',
    'professional_notice_digest_items(uuid, uuid)',
    'professional_notice_finish(uuid, uuid, text, text, integer, integer, timestamptz)']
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

  IF has_column_privilege('agenda_app', 'professional_notice', 'status', 'INSERT')
     OR has_column_privilege('agenda_app', 'professional_notice', 'status', 'UPDATE')
     OR has_column_privilege('agenda_app', 'professional_notice', 'claim_token', 'UPDATE')
     OR has_table_privilege('agenda_app', 'professional_notice', 'DELETE')
     OR NOT has_column_privilege('agenda_app', 'professional_notice', 'run_at', 'UPDATE') THEN
    RAISE EXCEPTION 'agenda_app solo debe encolar y reprogramar (state_at/run_at) y leer.';
  END IF;
  IF has_table_privilege('agenda_app', 'professional_notice_attempt', 'INSERT')
     OR has_table_privilege('agenda_app', 'professional_notice_attempt', 'UPDATE')
     OR has_table_privilege('agenda_app', 'professional_notice_attempt', 'DELETE') THEN
    RAISE EXCEPTION 'la evidencia solo la escribe professional_notice_finish.';
  END IF;
END
$$;
\echo 'privilegios OK'

BEGIN;
RESET ROLE;

UPDATE business SET timezone = 'America/Bogota'
 WHERE id IN ('11111111-1111-1111-1111-111111111111', '22222222-2222-2222-2222-222222222222');

INSERT INTO professional (id, business_id, full_name, notice_email) VALUES
  ('b8870001-0000-4000-8000-00000000000a', '11111111-1111-1111-1111-111111111111', 'Profesional aviso A', 'avisos.a@ejemplo.test'),
  ('b8870001-0000-4000-8000-00000000000b', '22222222-2222-2222-2222-222222222222', 'Profesional aviso B', 'avisos.b@ejemplo.test'),
  ('b8870001-0000-4000-8000-00000000000c', '11111111-1111-1111-1111-111111111111', 'Profesional sin correo', NULL);
INSERT INTO service (id, business_id, name, duration_minutes, price_amount, price_currency) VALUES
  ('b8870002-0000-4000-8000-00000000000a', '11111111-1111-1111-1111-111111111111', 'Corte A', 30, 20000.00, 'COP'),
  ('b8870002-0000-4000-8000-00000000000b', '22222222-2222-2222-2222-222222222222', 'Corte B', 30, 20000.00, 'COP');
INSERT INTO customer (id, business_id, full_name, email) VALUES
  ('b8870003-0000-4000-8000-00000000000a', '11111111-1111-1111-1111-111111111111', 'Cliente A', 'cliente.a@ejemplo.test'),
  ('b8870003-0000-4000-8000-00000000000b', '22222222-2222-2222-2222-222222222222', 'Cliente B', 'cliente.b@ejemplo.test');
INSERT INTO appointment (
  id, business_id, professional_id, service_id, customer_id, attendee_name,
  starts_at, ends_at, status, origin,
  service_name_snapshot, duration_minutes_snapshot, price_amount_snapshot, price_currency_snapshot, resolved_at
) VALUES
  ('b8870004-0000-4000-8000-00000000000a', '11111111-1111-1111-1111-111111111111', 'b8870001-0000-4000-8000-00000000000a',
   'b8870002-0000-4000-8000-00000000000a', 'b8870003-0000-4000-8000-00000000000a', 'Cliente A',
   '2099-01-07T15:00:00Z', '2099-01-07T15:30:00Z', 'confirmed', 'public', 'Corte A', 30, 20000.00, 'COP', NULL),
  ('b8870004-0000-4000-8000-00000000000d', '11111111-1111-1111-1111-111111111111', 'b8870001-0000-4000-8000-00000000000a',
   'b8870002-0000-4000-8000-00000000000a', 'b8870003-0000-4000-8000-00000000000a', 'Cliente A2',
   '2099-01-07T17:00:00Z', '2099-01-07T17:30:00Z', 'confirmed', 'public', 'Corte A', 30, 20000.00, 'COP', NULL),
  ('b8870004-0000-4000-8000-00000000000e', '11111111-1111-1111-1111-111111111111', 'b8870001-0000-4000-8000-00000000000a',
   'b8870002-0000-4000-8000-00000000000a', 'b8870003-0000-4000-8000-00000000000a', 'Cliente cancelado',
   '2099-01-07T18:00:00Z', '2099-01-07T18:30:00Z', 'cancelled_by_customer', 'public', 'Corte A', 30, 20000.00, 'COP', now()),
  ('b8870004-0000-4000-8000-00000000000b', '22222222-2222-2222-2222-222222222222', 'b8870001-0000-4000-8000-00000000000b',
   'b8870002-0000-4000-8000-00000000000b', 'b8870003-0000-4000-8000-00000000000b', 'Cliente B',
   '2099-01-07T15:00:00Z', '2099-01-07T15:30:00Z', 'confirmed', 'public', 'Corte B', 30, 20000.00, 'COP', NULL);

-- ---------------------------------------------------------------------------
-- La aplicación encola; RLS aísla; un pendiente por clase y turno
-- ---------------------------------------------------------------------------
SET ROLE agenda_app;
SELECT set_config('app.business_id', '11111111-1111-1111-1111-111111111111', true);

DO $$
DECLARE
  v_count integer;
BEGIN
  INSERT INTO professional_notice (business_id, professional_id, appointment_id, kind, state_at, run_at)
  VALUES ('11111111-1111-1111-1111-111111111111', 'b8870001-0000-4000-8000-00000000000a',
          'b8870004-0000-4000-8000-00000000000a', 'reminder', '2099-01-07T15:00:00Z', '2099-01-07T14:30:00Z')
  ON CONFLICT (professional_id, appointment_id, kind) WHERE status = 'pending' AND appointment_id IS NOT NULL
  DO UPDATE SET state_at = EXCLUDED.state_at, run_at = EXCLUDED.run_at;
  -- Reprogramar el turno regenera el MISMO recordatorio, no lo duplica.
  INSERT INTO professional_notice (business_id, professional_id, appointment_id, kind, state_at, run_at)
  VALUES ('11111111-1111-1111-1111-111111111111', 'b8870001-0000-4000-8000-00000000000a',
          'b8870004-0000-4000-8000-00000000000a', 'reminder', '2099-01-07T16:00:00Z', '2099-01-07T15:30:00Z')
  ON CONFLICT (professional_id, appointment_id, kind) WHERE status = 'pending' AND appointment_id IS NOT NULL
  DO UPDATE SET state_at = EXCLUDED.state_at, run_at = EXCLUDED.run_at;
  SELECT count(*) INTO v_count FROM professional_notice;
  IF v_count <> 1 THEN
    RAISE EXCEPTION 'debe quedar un solo recordatorio pendiente por turno (hay %).', v_count;
  END IF;

  -- Un aviso de evento del mismo turno convive con el recordatorio (otra clase).
  INSERT INTO professional_notice (business_id, professional_id, appointment_id, kind, state_at)
  VALUES ('11111111-1111-1111-1111-111111111111', 'b8870001-0000-4000-8000-00000000000a',
          'b8870004-0000-4000-8000-00000000000a', 'new', now());
  SELECT count(*) INTO v_count FROM professional_notice;
  IF v_count <> 2 THEN RAISE EXCEPTION 'el aviso de reserva y el recordatorio deben convivir.'; END IF;

  -- La forma se valida: un resumen sin día, o un aviso de turno sin turno, no entran.
  BEGIN
    INSERT INTO professional_notice (business_id, professional_id, kind, state_at)
    VALUES ('11111111-1111-1111-1111-111111111111', 'b8870001-0000-4000-8000-00000000000a', 'digest', now());
    RAISE EXCEPTION 'un resumen sin día local no debe entrar.';
  EXCEPTION WHEN insufficient_privilege OR check_violation THEN NULL;
  END;
  BEGIN
    INSERT INTO professional_notice (business_id, professional_id, appointment_id, kind, state_at, status)
    VALUES ('11111111-1111-1111-1111-111111111111', 'b8870001-0000-4000-8000-00000000000a',
            'b8870004-0000-4000-8000-00000000000a', 'cancelled', now(), 'sent');
    RAISE EXCEPTION 'la aplicación no debe poder fijar el estado.';
  EXCEPTION WHEN insufficient_privilege THEN NULL;
  END;

  -- RLS: el negocio A no ve ni escribe sobre el B.
  BEGIN
    INSERT INTO professional_notice (business_id, professional_id, appointment_id, kind, state_at)
    VALUES ('22222222-2222-2222-2222-222222222222', 'b8870001-0000-4000-8000-00000000000b',
            'b8870004-0000-4000-8000-00000000000b', 'new', now());
    RAISE EXCEPTION 'RLS: el negocio A no debe encolar para el B.';
  EXCEPTION WHEN insufficient_privilege THEN NULL;
  END;

  -- Preferencias: valores de la lista cerrada y hora en cuartos.
  INSERT INTO professional_notice_setting (business_id, professional_id)
  VALUES ('11111111-1111-1111-1111-111111111111', 'b8870001-0000-4000-8000-00000000000a');
  IF NOT (SELECT digest_enabled AND lead_enabled AND notify_new AND notify_cancelled AND notify_rescheduled
                 AND lead_minutes = 30 AND digest_time = '07:00' FROM professional_notice_setting) THEN
    RAISE EXCEPTION 'los valores por defecto son: todo activo, resumen 7:00, aviso previo 30.';
  END IF;
  BEGIN
    UPDATE professional_notice_setting SET lead_minutes = 45;
    RAISE EXCEPTION 'lead_minutes fuera de 15/30/60/120 no debe entrar.';
  EXCEPTION WHEN check_violation THEN NULL;
  END;
  BEGIN
    UPDATE professional_notice_setting SET digest_time = '07:10';
    RAISE EXCEPTION 'la hora del resumen va en cuartos de hora.';
  EXCEPTION WHEN check_violation THEN NULL;
  END;
  -- Correo con forma válida y en minúsculas.
  BEGIN
    UPDATE professional SET notice_email = 'MAL' WHERE id = 'b8870001-0000-4000-8000-00000000000a';
    RAISE EXCEPTION 'notice_email inválido no debe entrar.';
  EXCEPTION WHEN check_violation THEN NULL;
  END;
  -- Plantilla propia: vacía no entra; la de otro negocio no se ve.
  INSERT INTO professional_notice_template (business_id, kind, subject, body)
  VALUES ('11111111-1111-1111-1111-111111111111', 'new', 'Nueva reserva de {cliente}', '{cliente} reservó {servicio} a las {hora}.');
  BEGIN
    INSERT INTO professional_notice_template (business_id, kind, subject, body)
    VALUES ('11111111-1111-1111-1111-111111111111', 'digest', '  ', 'x');
    RAISE EXCEPTION 'un asunto vacío no debe entrar.';
  EXCEPTION WHEN check_violation THEN NULL;
  END;
END
$$;

-- B solo ve lo suyo.
RESET ROLE;
INSERT INTO professional_notice (business_id, professional_id, appointment_id, kind, state_at)
VALUES ('22222222-2222-2222-2222-222222222222', 'b8870001-0000-4000-8000-00000000000b',
        'b8870004-0000-4000-8000-00000000000b', 'new', now());
SET ROLE agenda_app;
SELECT set_config('app.business_id', '22222222-2222-2222-2222-222222222222', true);
DO $$
BEGIN
  IF (SELECT count(*) FROM professional_notice) <> 1
     OR (SELECT count(*) FROM professional_notice_template) <> 0
     OR (SELECT count(*) FROM professional_notice_setting) <> 0 THEN
    RAISE EXCEPTION 'RLS: el negocio B solo debe ver sus propios avisos y nada de A.';
  END IF;
END
$$;
\echo 'cola, forma, RLS y preferencias OK'

-- ---------------------------------------------------------------------------
-- Worker: resumen diario, reclamo, contexto y cierre
-- ---------------------------------------------------------------------------
RESET ROLE;
-- Sin avisos de turno pendientes que estorben: se limpian solo para aislar el resumen.
DELETE FROM professional_notice;

SET ROLE agenda_worker;
DO $$
DECLARE
  v_count integer;
  v_id    uuid;
  v_token uuid;
BEGIN
  -- 6:30 a. m. en Bogotá (UTC-5): todavía no es la hora del resumen (7:00).
  PERFORM professional_notice_claim(10, 120, 5, '2099-01-07T11:30:00Z');
  -- 7:05 a. m.: llegó la hora. Se programa uno por profesional con correo (A y B; el
  -- tercero no tiene correo) y se reclaman.
  SELECT count(*) INTO v_count FROM professional_notice_claim(10, 120, 5, '2099-01-07T12:05:00Z');
  IF v_count <> 2 THEN RAISE EXCEPTION 'debía haber 2 resúmenes (hay %).', v_count; END IF;

  -- Una segunda pasada el mismo día no duplica ni reclama de nuevo lo que está en proceso.
  SELECT count(*) INTO v_count FROM professional_notice_claim(10, 120, 5, '2099-01-07T12:06:00Z');
  IF v_count <> 0 THEN RAISE EXCEPTION 'el resumen del día no debe repetirse (reclamó %).', v_count; END IF;
END
$$;
RESET ROLE;
DO $$
BEGIN
  IF (SELECT count(*) FROM professional_notice WHERE kind = 'digest') <> 2
     OR (SELECT count(*) FROM professional_notice WHERE kind = 'digest' AND local_date = '2099-01-07') <> 2 THEN
    RAISE EXCEPTION 'cada resumen debe llevar el día local del negocio (2099-01-07).';
  END IF;
END
$$;

SET ROLE agenda_worker;
DO $$
DECLARE
  v_id    uuid;
  v_token uuid;
  v_n     integer;
  v_email text;
  v_en    boolean;
BEGIN
  -- Se reclama el de A con lease vencido para obtener un token vigente.
  SELECT notice_id, claim_token INTO v_id, v_token
    FROM professional_notice_claim(10, 120, 5, '2099-01-07T12:30:00Z') LIMIT 1;
  IF v_id IS NULL THEN RAISE EXCEPTION 'el lease vencido debe poder reclamarse de nuevo.'; END IF;

  SELECT recipient_email, enabled INTO v_email, v_en
    FROM professional_notice_context(v_id, v_token);
  IF v_email IS NULL OR NOT v_en THEN RAISE EXCEPTION 'el contexto debe traer el correo y la preferencia.'; END IF;
  IF EXISTS (SELECT 1 FROM professional_notice_context(v_id, gen_random_uuid())) THEN
    RAISE EXCEPTION 'un token ajeno no debe leer el contexto.';
  END IF;

  -- El resumen lista solo los turnos CONFIRMADOS del día local, en orden, del profesional.
  SELECT count(*) INTO v_n FROM professional_notice_digest_items(v_id, v_token);
  IF v_email = 'avisos.a@ejemplo.test' AND v_n <> 2 THEN
    RAISE EXCEPTION 'el resumen de A debe listar 2 turnos confirmados (hay %).', v_n;
  END IF;
  -- Cada turno trae su fin (#896): el rango del resumen va del inicio del primero al fin del último.
  IF v_email = 'avisos.a@ejemplo.test' AND (
       SELECT min(starts_at) <> '2099-01-07T15:00:00Z'::timestamptz
           OR max(ends_at) <> '2099-01-07T17:30:00Z'::timestamptz
           OR bool_or(ends_at - starts_at <> interval '30 minutes')
         FROM professional_notice_digest_items(v_id, v_token)) THEN
    RAISE EXCEPTION 'el resumen debe devolver el inicio y el fin de cada turno (15:00Z a 17:30Z, de 30 minutos).';
  END IF;

  -- Cierre por CAS: un token equivocado no cierra; el bueno sí y deja evidencia.
  IF professional_notice_finish(v_id, gen_random_uuid(), 'sent', NULL, NULL, 5, '2099-01-07T12:31:00Z') THEN
    RAISE EXCEPTION 'un token ajeno no debe cerrar el aviso.';
  END IF;
  IF NOT professional_notice_finish(v_id, v_token, 'sent', NULL, NULL, 5, '2099-01-07T12:31:00Z') THEN
    RAISE EXCEPTION 'el cierre con el token vigente debe aplicarse.';
  END IF;
  IF professional_notice_finish(v_id, v_token, 'sent', NULL, NULL, 5, '2099-01-07T12:32:00Z') THEN
    RAISE EXCEPTION 'un aviso ya cerrado no debe cerrarse dos veces.';
  END IF;
END
$$;
RESET ROLE;
DO $$
BEGIN
  IF (SELECT count(*) FROM professional_notice_attempt WHERE outcome = 'sent' AND channel = 'email') <> 1 THEN
    RAISE EXCEPTION 'debe quedar la evidencia del intento enviado.';
  END IF;
  -- Evidencia sin datos de contacto: solo códigos.
  IF EXISTS (SELECT 1 FROM professional_notice_attempt WHERE error_code ~ '@') THEN
    RAISE EXCEPTION 'la evidencia no debe llevar correos.';
  END IF;
END
$$;

-- Ventana: a las 4 p. m. (9 horas después) ya no se programa el resumen de las 7.
DELETE FROM professional_notice_attempt;
DELETE FROM professional_notice;
SET ROLE agenda_worker;
DO $$
BEGIN
  IF (SELECT count(*) FROM professional_notice_claim(10, 120, 5, '2099-01-07T21:00:00Z')) <> 0 THEN
    RAISE EXCEPTION 'fuera de la ventana de 3 horas no se programa el resumen.';
  END IF;
END
$$;
RESET ROLE;
-- Un día siguiente sí genera su propio resumen.
SET ROLE agenda_worker;
DO $$
BEGIN
  IF (SELECT count(*) FROM professional_notice_claim(10, 120, 5, '2099-01-08T12:05:00Z')) <> 2 THEN
    RAISE EXCEPTION 'el día siguiente debe tener su propio resumen.';
  END IF;
END
$$;
\echo 'resumen diario, contexto, CAS y evidencia OK'

ROLLBACK;
\echo '=== Issue #887 · OK ==='
