-- Fixture propio del horario derivado (DEC-196, issue #880): dos negocios DEDICADOS a las
-- pruebas de publicbooking/postgres que derivan el horario del local de las jornadas de los
-- profesionales. IDs '0880...'. Ningún dato corresponde a una persona real (AGENTS.md).
--
-- Negocio Uno: tres profesionales.
--   P1 calendario de festivos ACTIVO; lunes 09:00-13:00.
--   P2 calendario de festivos inactivo; lunes 12:00-16:00 (solapa con P1) y martes 10:00-12:00.
--   P3 solo con un servicio INACTIVO: no se ofrece en la reserva, así que su miércoles no cuenta.
-- Negocio Dos: un profesional con el calendario activo; lunes 06:00-07:00. Comprueba el
-- aislamiento entre tenants y `closedOnHolidays = true` cuando todos cierran los festivos.
--
-- Se ejecuta con el rol migrador (o superusuario en local/CI efímero).

BEGIN;

INSERT INTO business (id, name, timezone, public_slug, min_advance_minutes, max_advance_days, slot_grid_minutes) VALUES
  ('08800001-0880-0880-0880-088000010001', 'Barbería de prueba 880 Uno', 'America/Bogota', 'barberia-880-uno', 0, 7, 30),
  ('08800002-0880-0880-0880-088000020002', 'Barbería de prueba 880 Dos', 'America/Bogota', 'barberia-880-dos', 0, 7, 30)
ON CONFLICT (id) DO NOTHING;

INSERT INTO professional (id, business_id, full_name, holiday_calendar_enabled) VALUES
  ('08800011-0880-0880-0880-088000110011', '08800001-0880-0880-0880-088000010001', 'Profesional 880 Uno-1', true),
  ('08800012-0880-0880-0880-088000120012', '08800001-0880-0880-0880-088000010001', 'Profesional 880 Uno-2', false),
  ('08800013-0880-0880-0880-088000130013', '08800001-0880-0880-0880-088000010001', 'Profesional 880 Uno-3', false),
  ('08800021-0880-0880-0880-088000210021', '08800002-0880-0880-0880-088000020002', 'Profesional 880 Dos-1', true)
ON CONFLICT (id) DO NOTHING;

INSERT INTO service (id, business_id, name, description, duration_minutes, price_amount, price_currency, is_active) VALUES
  ('08800101-0880-0880-0880-088001010101', '08800001-0880-0880-0880-088000010001', 'Servicio 880 activo', NULL, 30, 20000.00, 'COP', true),
  ('08800201-0880-0880-0880-088002010201', '08800002-0880-0880-0880-088000020002', 'Servicio 880 Dos', NULL, 30, 20000.00, 'COP', true)
ON CONFLICT (id) DO NOTHING;

INSERT INTO service (id, business_id, name, description, duration_minutes, price_amount, price_currency, is_active, deactivated_at) VALUES
  ('08800102-0880-0880-0880-088001020102', '08800001-0880-0880-0880-088000010001', 'Servicio 880 inactivo', NULL, 30, 20000.00, 'COP', false, '2026-12-01T00:00:00Z')
ON CONFLICT (id) DO NOTHING;

INSERT INTO professional_service (business_id, professional_id, service_id) VALUES
  ('08800001-0880-0880-0880-088000010001', '08800011-0880-0880-0880-088000110011', '08800101-0880-0880-0880-088001010101'),
  ('08800001-0880-0880-0880-088000010001', '08800012-0880-0880-0880-088000120012', '08800101-0880-0880-0880-088001010101'),
  ('08800001-0880-0880-0880-088000010001', '08800013-0880-0880-0880-088000130013', '08800102-0880-0880-0880-088001020102'),
  ('08800002-0880-0880-0880-088000020002', '08800021-0880-0880-0880-088000210021', '08800201-0880-0880-0880-088002010201')
ON CONFLICT DO NOTHING;

INSERT INTO working_hour (business_id, professional_id, iso_weekday, starts_time, duration_minutes) VALUES
  ('08800001-0880-0880-0880-088000010001', '08800011-0880-0880-0880-088000110011', 1, '09:00', 240),
  ('08800001-0880-0880-0880-088000010001', '08800012-0880-0880-0880-088000120012', 1, '12:00', 240),
  ('08800001-0880-0880-0880-088000010001', '08800012-0880-0880-0880-088000120012', 2, '10:00', 120),
  ('08800001-0880-0880-0880-088000010001', '08800013-0880-0880-0880-088000130013', 3, '08:00', 600),
  ('08800002-0880-0880-0880-088000020002', '08800021-0880-0880-0880-088000210021', 1, '06:00', 60)
ON CONFLICT DO NOTHING;

COMMIT;
