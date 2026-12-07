-- Pruebas SQL de nexos_business_link y del origen 'nexos' de appointment: qué
-- negocios tienen a Nava Nexos habilitado para crear citas. Cubren que la API
-- (agenda_app) solo ve la fila de su negocio, que no puede crear, cambiar ni borrar
-- vínculos (el alta es solo por operación) y que el origen 'nexos' es válido.
--
-- Uso:
--   psql "$DATABASE_TEST_URL" -v ON_ERROR_STOP=1 -f testdata/dos_negocios.sql
--   psql "$DATABASE_TEST_URL" -v ON_ERROR_STOP=1 -f tests/nexos_business_link.sql
--
-- Requisito del arnés: la conexión debe poder ejecutar `SET ROLE agenda_app`
-- (estandar-base-datos.md §9.8). Todo se revierte con ROLLBACK.
--
-- Cada comprobación falla lanzando una excepción. Si el archivo termina, pasó.

\set ON_ERROR_STOP on

\echo '=== Nexos · pruebas de nexos_business_link ==='

-- ---------------------------------------------------------------------------
-- Aislamiento: cada negocio solo ve su propia fila
-- ---------------------------------------------------------------------------
BEGIN;
INSERT INTO nexos_business_link (business_id) VALUES
  ('11111111-1111-1111-1111-111111111111'),
  ('22222222-2222-2222-2222-222222222222');

SET ROLE agenda_app;
SET LOCAL app.business_id = '11111111-1111-1111-1111-111111111111';

DO $$
DECLARE
  v_total integer;
  v_otro integer;
BEGIN
  SELECT count(*) INTO v_total FROM nexos_business_link;
  IF v_total <> 1 THEN
    RAISE EXCEPTION 'el negocio 1 debe ver exactamente su fila (vio %).', v_total;
  END IF;
  SELECT count(*) INTO v_otro FROM nexos_business_link
   WHERE business_id = '22222222-2222-2222-2222-222222222222';
  IF v_otro <> 0 THEN
    RAISE EXCEPTION 'el negocio 1 no debe ver el vínculo del negocio 2.';
  END IF;
END
$$;

RESET ROLE;
ROLLBACK;
\echo 'aislamiento OK · cada negocio ve solo su vínculo'

-- ---------------------------------------------------------------------------
-- Sin app.business_id la API no lee nada (el contexto vacío ni siquiera es un uuid)
-- ---------------------------------------------------------------------------
BEGIN;
INSERT INTO nexos_business_link (business_id) VALUES ('11111111-1111-1111-1111-111111111111');
SET ROLE agenda_app;
SET LOCAL app.business_id = '';

DO $$
DECLARE
  v integer;
BEGIN
  BEGIN
    SELECT count(*) INTO v FROM nexos_business_link;
  EXCEPTION WHEN invalid_text_representation THEN
    RETURN;
  END;
  RAISE EXCEPTION 'sin negocio en el contexto no debía poder leer (vio % filas).', v;
END
$$;

RESET ROLE;
ROLLBACK;
\echo 'contexto OK · sin negocio no hay lectura'

-- ---------------------------------------------------------------------------
-- La API no puede habilitarse a sí misma ni cambiar vínculos
-- ---------------------------------------------------------------------------
BEGIN;
SET ROLE agenda_app;
SET LOCAL app.business_id = '11111111-1111-1111-1111-111111111111';

DO $$
BEGIN
  BEGIN
    INSERT INTO nexos_business_link (business_id) VALUES ('11111111-1111-1111-1111-111111111111');
    RAISE EXCEPTION 'agenda_app no debe poder crear un vínculo.';
  EXCEPTION WHEN insufficient_privilege THEN
    NULL;
  END;
  BEGIN
    UPDATE nexos_business_link SET enabled = true;
    RAISE EXCEPTION 'agenda_app no debe poder actualizar un vínculo.';
  EXCEPTION WHEN insufficient_privilege THEN
    NULL;
  END;
  BEGIN
    DELETE FROM nexos_business_link;
    RAISE EXCEPTION 'agenda_app no debe poder borrar un vínculo.';
  EXCEPTION WHEN insufficient_privilege THEN
    NULL;
  END;
END
$$;

RESET ROLE;
ROLLBACK;
\echo 'escritura OK · el alta es solo por operación'

-- ---------------------------------------------------------------------------
-- Un negocio con el vínculo apagado se lee como apagado
-- ---------------------------------------------------------------------------
BEGIN;
INSERT INTO nexos_business_link (business_id, enabled)
VALUES ('11111111-1111-1111-1111-111111111111', false);
SET ROLE agenda_app;
SET LOCAL app.business_id = '11111111-1111-1111-1111-111111111111';

DO $$
DECLARE
  v boolean;
BEGIN
  SELECT enabled INTO v FROM nexos_business_link;
  IF v IS DISTINCT FROM false THEN
    RAISE EXCEPTION 'el vínculo apagado debe leerse apagado (leyó %).', v;
  END IF;
END
$$;

RESET ROLE;
ROLLBACK;
\echo 'apagado OK'

-- ---------------------------------------------------------------------------
-- Origen 'nexos' de la cita
-- ---------------------------------------------------------------------------
DO $$
DECLARE
  v_def text;
BEGIN
  SELECT pg_get_constraintdef(oid) INTO v_def
    FROM pg_constraint WHERE conname = 'appointment_origin_ck';
  IF v_def IS NULL OR v_def NOT LIKE '%nexos%' OR v_def NOT LIKE '%public%' OR v_def NOT LIKE '%manual%' THEN
    RAISE EXCEPTION 'appointment_origin_ck debe aceptar public, manual y nexos (es %).', v_def;
  END IF;
END
$$;
\echo 'origen OK · appointment acepta nexos'

\echo '=== Nexos · todas las pruebas pasaron ==='
