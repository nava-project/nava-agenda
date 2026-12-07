-- Fixture de las pruebas del endpoint con el que Nava Nexos crea citas. Dos negocios
-- propios (para no tocar la disponibilidad que miden otras suites):
--   * 'barberia-nexos-uno': vinculado a Nexos, con dos profesionales de un mismo servicio.
--   * 'barberia-nexos-dos': SIN vínculo a propósito. Un secreto de servicio válido no basta
--     para crear citas en un negocio que no habilitó a Nexos.
-- IDs '0e0e...' (mnemónico: Nexos), distintos de los de las demás suites.
--
-- Jornada 9:00-18:00 los siete días ISO, anticipación 0 y ventana de 7 días: las pruebas
-- corren en tiempo real y siempre debe haber franjas futuras.
--
-- Uso (rol migrador o superusuario, mismo criterio que dos_negocios.sql):
--   psql "$DATABASE_TEST_URL" -v ON_ERROR_STOP=1 -f testdata/nexos_vinculo.sql
--
-- Ningún dato corresponde a una persona real (AGENTS.md).

BEGIN;

INSERT INTO business (
  id, name, timezone, public_slug,
  min_advance_minutes, max_advance_days, slot_grid_minutes
) VALUES
  ('0e0e0001-0000-4000-8000-000000000001',
   'Barbería de prueba Nexos Uno', 'America/Bogota', 'barberia-nexos-uno', 0, 7, 30),
  ('0e0e0002-0000-4000-8000-000000000002',
   'Barbería de prueba Nexos Dos', 'America/Bogota', 'barberia-nexos-dos', 0, 7, 30)
ON CONFLICT (id) DO NOTHING;

INSERT INTO professional (id, business_id, full_name) VALUES
  ('0e0e0011-0000-4000-8000-000000000011', '0e0e0001-0000-4000-8000-000000000001', 'Profesional Nexos Uno-1'),
  ('0e0e0012-0000-4000-8000-000000000012', '0e0e0001-0000-4000-8000-000000000001', 'Profesional Nexos Uno-2'),
  ('0e0e0021-0000-4000-8000-000000000021', '0e0e0002-0000-4000-8000-000000000002', 'Profesional Nexos Dos-1')
ON CONFLICT (id) DO NOTHING;

INSERT INTO service (id, business_id, name, description, duration_minutes, price_amount, price_currency, is_active) VALUES
  ('0e0e0101-0000-4000-8000-000000000101', '0e0e0001-0000-4000-8000-000000000001',
   'Corte Nexos Uno', NULL, 30, 35000.00, 'COP', true),
  ('0e0e0201-0000-4000-8000-000000000201', '0e0e0002-0000-4000-8000-000000000002',
   'Corte Nexos Dos', NULL, 30, 35000.00, 'COP', true)
ON CONFLICT (id) DO NOTHING;

INSERT INTO professional_service (business_id, professional_id, service_id) VALUES
  ('0e0e0001-0000-4000-8000-000000000001', '0e0e0011-0000-4000-8000-000000000011', '0e0e0101-0000-4000-8000-000000000101'),
  ('0e0e0001-0000-4000-8000-000000000001', '0e0e0012-0000-4000-8000-000000000012', '0e0e0101-0000-4000-8000-000000000101'),
  ('0e0e0002-0000-4000-8000-000000000002', '0e0e0021-0000-4000-8000-000000000021', '0e0e0201-0000-4000-8000-000000000201')
ON CONFLICT DO NOTHING;

INSERT INTO working_hour (business_id, professional_id, iso_weekday, starts_time, duration_minutes)
SELECT p.business_id, p.id, d, '09:00', 540
  FROM professional p, generate_series(1, 7) AS d
 WHERE p.id IN ('0e0e0011-0000-4000-8000-000000000011',
                '0e0e0012-0000-4000-8000-000000000012',
                '0e0e0021-0000-4000-8000-000000000021')
ON CONFLICT DO NOTHING;

-- Solo Uno tiene a Nexos habilitado.
INSERT INTO nexos_business_link (business_id)
VALUES ('0e0e0001-0000-4000-8000-000000000001')
ON CONFLICT (business_id) DO UPDATE SET enabled = true, updated_at = now();

COMMIT;
