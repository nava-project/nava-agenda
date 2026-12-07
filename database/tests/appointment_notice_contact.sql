-- Pruebas SQL del contacto de aviso por cita (DEC-206): las validaciones de las columnas,
-- que `notice_context` prefiera el correo de la cita y use el de la ficha si no hay, que el
-- teléfono de WhatsApp siga siendo el de la ficha y que la anonimización borre ambos.
--
-- Uso:
--   psql "$DATABASE_TEST_URL" -v ON_ERROR_STOP=1 -f testdata/dos_negocios.sql
--   psql "$DATABASE_TEST_URL" -v ON_ERROR_STOP=1 -f tests/appointment_notice_contact.sql
--
-- Se ejecuta como superusuario (local/CI efímero). Todo se revierte con ROLLBACK.
-- Cada comprobación falla lanzando una excepción. Si el archivo termina, pasó.

\set ON_ERROR_STOP on

\echo '=== DEC-206 · contacto de aviso por cita ==='

BEGIN;

INSERT INTO professional (id, business_id, full_name) VALUES
  ('d2060001-0000-4000-8000-00000000000a', '11111111-1111-1111-1111-111111111111', 'Profesional contacto A');
INSERT INTO service (id, business_id, name, duration_minutes, price_amount, price_currency) VALUES
  ('d2060002-0000-4000-8000-00000000000a', '11111111-1111-1111-1111-111111111111', 'Corte contacto A', 30, 20000.00, 'COP');
INSERT INTO customer (id, business_id, full_name, phone, email) VALUES
  ('d2060003-0000-4000-8000-00000000000a', '11111111-1111-1111-1111-111111111111', 'Cliente contacto',
   '+573000000900', 'ficha@ejemplo.test');
INSERT INTO appointment (
  id, business_id, professional_id, service_id, customer_id, attendee_name,
  starts_at, ends_at, status, origin,
  service_name_snapshot, duration_minutes_snapshot, price_amount_snapshot, price_currency_snapshot,
  notice_email, notice_phone
) VALUES
  ('d2060004-0000-4000-8000-00000000000a', '11111111-1111-1111-1111-111111111111', 'd2060001-0000-4000-8000-00000000000a',
   'd2060002-0000-4000-8000-00000000000a', 'd2060003-0000-4000-8000-00000000000a', 'Cliente contacto',
   '2099-02-07T10:00:00Z', '2099-02-07T10:30:00Z', 'confirmed', 'nexos', 'Corte contacto A', 30, 20000.00, 'COP',
   'cita@ejemplo.test', '+573000000901'),
  ('d2060004-0000-4000-8000-00000000000b', '11111111-1111-1111-1111-111111111111', 'd2060001-0000-4000-8000-00000000000a',
   'd2060002-0000-4000-8000-00000000000a', 'd2060003-0000-4000-8000-00000000000a', 'Cliente contacto',
   '2099-02-08T10:00:00Z', '2099-02-08T10:30:00Z', 'confirmed', 'manual', 'Corte contacto A', 30, 20000.00, 'COP',
   NULL, NULL);

DO $$
BEGIN
  BEGIN
    UPDATE appointment SET notice_email = 'Mayuscula@ejemplo.test' WHERE id = 'd2060004-0000-4000-8000-00000000000a';
    RAISE EXCEPTION 'un correo sin normalizar debe rechazarse.';
  EXCEPTION WHEN check_violation THEN NULL;
  END;
  BEGIN
    UPDATE appointment SET notice_phone = '3000000901' WHERE id = 'd2060004-0000-4000-8000-00000000000a';
    RAISE EXCEPTION 'un teléfono que no es E.164 debe rechazarse.';
  EXCEPTION WHEN check_violation THEN NULL;
  END;
END
$$;
\echo 'validaciones OK'

INSERT INTO appointment_notice (business_id, appointment_id, kind, state_at, run_at) VALUES
  ('11111111-1111-1111-1111-111111111111', 'd2060004-0000-4000-8000-00000000000a', 'rescheduled',
   '2026-01-05 09:00:00-05', '2026-01-05 09:01:00-05'),
  ('11111111-1111-1111-1111-111111111111', 'd2060004-0000-4000-8000-00000000000b', 'rescheduled',
   '2026-01-05 09:00:00-05', '2026-01-05 09:01:00-05');

DO $$
DECLARE
  v_claim record;
  v_ctx   record;
  v_seen  integer := 0;
BEGIN
  FOR v_claim IN SELECT * FROM notice_claim(10, 60, 5, '2026-01-05 09:02:00-05'::timestamptz) LOOP
    SELECT * INTO v_ctx FROM notice_context(v_claim.notice_id, v_claim.claim_token);
    IF v_ctx.starts_at = '2099-02-07T10:00:00Z'::timestamptz THEN
      IF v_ctx.customer_email <> 'cita@ejemplo.test' OR v_ctx.customer_phone <> '+573000000900' THEN
        RAISE EXCEPTION 'con contacto en la cita: correo de la cita y teléfono de la ficha (llegó %, %).',
          v_ctx.customer_email, v_ctx.customer_phone;
      END IF;
      v_seen := v_seen + 1;
    ELSIF v_ctx.starts_at = '2099-02-08T10:00:00Z'::timestamptz THEN
      IF v_ctx.customer_email <> 'ficha@ejemplo.test' THEN
        RAISE EXCEPTION 'sin contacto en la cita: correo de la ficha (llegó %).', v_ctx.customer_email;
      END IF;
      v_seen := v_seen + 1;
    END IF;
  END LOOP;
  IF v_seen <> 2 THEN
    RAISE EXCEPTION 'debían revisarse los dos avisos (revisados: %).', v_seen;
  END IF;
END
$$;
\echo 'avisos OK · primero el contacto de la cita, WhatsApp al de la ficha'

-- Solicitud sobre una sola cita: la ficha y sus demás citas no cambian.
INSERT INTO appointment_notice (business_id, appointment_id, kind, state_at, run_at) VALUES
  ('11111111-1111-1111-1111-111111111111', 'd2060004-0000-4000-8000-00000000000a', 'reminder',
   '2099-02-07T10:00:00Z', '2099-02-07T09:30:00Z');

DO $$
BEGIN
  IF has_function_privilege('agenda_app', 'appointment_anonymize_request(uuid, uuid, timestamptz)', 'EXECUTE')
     OR has_function_privilege('agenda_worker', 'appointment_anonymize_request(uuid, uuid, timestamptz)', 'EXECUTE') THEN
    RAISE EXCEPTION 'solo el operador debe ejecutar appointment_anonymize_request.';
  END IF;
  -- Con el negocio equivocado no toca nada.
  IF appointment_anonymize_request('22222222-2222-2222-2222-222222222222', 'd2060004-0000-4000-8000-00000000000a', now()) THEN
    RAISE EXCEPTION 'no debe alcanzar una cita de otro negocio.';
  END IF;
  IF NOT appointment_anonymize_request('11111111-1111-1111-1111-111111111111', 'd2060004-0000-4000-8000-00000000000a', now()) THEN
    RAISE EXCEPTION 'debía borrar los datos de la cita.';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM appointment WHERE id = 'd2060004-0000-4000-8000-00000000000a'
                  AND attendee_name = 'Cliente anonimizado' AND notice_email IS NULL AND notice_phone IS NULL) THEN
    RAISE EXCEPTION 'la cita debe quedar sin datos personales.';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM customer WHERE id = 'd2060003-0000-4000-8000-00000000000a'
                  AND full_name = 'Cliente contacto' AND email = 'ficha@ejemplo.test' AND anonymized_at IS NULL)
     OR NOT EXISTS (SELECT 1 FROM appointment WHERE id = 'd2060004-0000-4000-8000-00000000000b'
                     AND attendee_name = 'Cliente contacto') THEN
    RAISE EXCEPTION 'la ficha y sus demás citas no deben cambiar.';
  END IF;
  IF EXISTS (SELECT 1 FROM appointment_notice WHERE appointment_id = 'd2060004-0000-4000-8000-00000000000a'
              AND status = 'pending') THEN
    RAISE EXCEPTION 'no debe quedar un aviso pendiente de esa cita.';
  END IF;
END
$$;
\echo 'solicitud sobre una cita OK'

-- Retención: el contacto de una cita vieja se borra aunque el cliente siga activo.
INSERT INTO appointment (
  id, business_id, professional_id, service_id, customer_id, attendee_name,
  starts_at, ends_at, status, origin,
  service_name_snapshot, duration_minutes_snapshot, price_amount_snapshot, price_currency_snapshot,
  notice_email
) VALUES
  ('d2060004-0000-4000-8000-00000000000c', '11111111-1111-1111-1111-111111111111', 'd2060001-0000-4000-8000-00000000000a',
   'd2060002-0000-4000-8000-00000000000a', 'd2060003-0000-4000-8000-00000000000a', 'Cliente contacto',
   '2020-02-07T10:00:00Z', '2020-02-07T10:30:00Z', 'confirmed', 'public', 'Corte contacto A', 30, 20000.00, 'COP',
   'vieja@ejemplo.test'),
  ('d2060004-0000-4000-8000-00000000000d', '11111111-1111-1111-1111-111111111111', 'd2060001-0000-4000-8000-00000000000a',
   'd2060002-0000-4000-8000-00000000000a', 'd2060003-0000-4000-8000-00000000000a', 'Cliente contacto',
   '2099-03-07T10:00:00Z', '2099-03-07T10:30:00Z', 'confirmed', 'public', 'Corte contacto A', 30, 20000.00, 'COP',
   'reciente@ejemplo.test');

SELECT customer_anonymize_expired(200, now());

DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM appointment WHERE id = 'd2060004-0000-4000-8000-00000000000c' AND notice_email IS NOT NULL) THEN
    RAISE EXCEPTION 'el contacto de una cita vencida debe borrarse.';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM appointment WHERE id = 'd2060004-0000-4000-8000-00000000000d' AND notice_email = 'reciente@ejemplo.test')
     OR NOT EXISTS (SELECT 1 FROM customer WHERE id = 'd2060003-0000-4000-8000-00000000000a' AND anonymized_at IS NULL) THEN
    RAISE EXCEPTION 'la cita vigente y el cliente activo se conservan.';
  END IF;
END
$$;
\echo 'retención del contacto de aviso OK'

SELECT customer_anonymize('11111111-1111-1111-1111-111111111111', 'd2060003-0000-4000-8000-00000000000a', now());

DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM appointment
              WHERE customer_id = 'd2060003-0000-4000-8000-00000000000a'
                AND (notice_email IS NOT NULL OR notice_phone IS NOT NULL)) THEN
    RAISE EXCEPTION 'la anonimización debe borrar el contacto de aviso de la cita.';
  END IF;
END
$$;
\echo 'anonimización OK'

ROLLBACK;
