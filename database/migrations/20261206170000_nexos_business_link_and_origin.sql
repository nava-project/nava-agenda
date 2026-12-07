-- Propósito
--   Nava Nexos (el agente de WhatsApp/web) puede crear citas en nombre del cliente por un endpoint de
--   servidor a servidor. Esta migración prepara los dos datos que ese endpoint necesita:
--     1. `appointment.origin` acepta 'nexos', para que el personal vea qué citas las creó Nexos.
--     2. `nexos_business_link`: qué negocios tienen a Nexos habilitado. Un único secreto de servicio no
--        puede crear citas en cualquier negocio: sin una fila habilitada el endpoint responde el mismo
--        404 que un negocio inexistente.
--
-- Alta de un negocio (solo por operación; la API no tiene endpoint de alta). Con el rol propietario:
--     INSERT INTO nexos_business_link (business_id)
--       SELECT id FROM business WHERE public_slug = '<slug>'
--       ON CONFLICT (business_id) DO UPDATE SET enabled = true, updated_at = now();
--   Baja:
--     UPDATE nexos_business_link SET enabled = false, updated_at = now()
--       WHERE business_id = (SELECT id FROM business WHERE public_slug = '<slug>');
--   La migración no habilita ningún negocio: habilitar uno en producción es una decisión de despliegue.
--
-- Reglas y decisiones
--   RN-TEN-01, RN-TEN-02 (aislamiento por negocio), RN-CON-03 (la exclusión de PostgreSQL ya impide la doble
--   reserva; no cambia), RN-IDE-01.
--
-- Clasificación de datos
--   Sin datos personales: solo el identificador del negocio y su estado.
--
-- Riesgo y recuperación
--   `appointment_origin_ck` se reemplaza ampliándolo: toda fila existente ('public' o 'manual') lo cumple, así
--   que la validación no rechaza datos. Tabla nueva, vacía. Roll-forward (DEC-036).

ALTER TABLE appointment DROP CONSTRAINT appointment_origin_ck;
ALTER TABLE appointment
  ADD CONSTRAINT appointment_origin_ck CHECK (origin IN ('public', 'manual', 'nexos'));

CREATE TABLE nexos_business_link (
  business_id uuid        NOT NULL,
  enabled     boolean     NOT NULL DEFAULT true,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT nexos_business_link_pk PRIMARY KEY (business_id),
  CONSTRAINT nexos_business_link_business_fk FOREIGN KEY (business_id)
    REFERENCES business (id) ON DELETE RESTRICT
);

COMMENT ON TABLE nexos_business_link IS
  'Negocios que tienen a Nava Nexos habilitado para crear citas. Sin fila habilitada, el endpoint de Nexos '
  'responde 404. Propietario funcional: integraciones. Sin datos personales. Alta solo por operación.';

ALTER TABLE nexos_business_link ENABLE ROW LEVEL SECURITY;
ALTER TABLE nexos_business_link FORCE  ROW LEVEL SECURITY;

CREATE POLICY nexos_business_link_all_admin_policy ON nexos_business_link
  FOR ALL TO agenda_owner USING (true) WITH CHECK (true);
-- La API solo lee, y solo la fila de su negocio: nunca puede habilitarse a sí misma.
CREATE POLICY nexos_business_link_select_tenant_policy ON nexos_business_link
  FOR SELECT TO agenda_app USING (business_id = current_setting('app.business_id')::uuid);

GRANT SELECT ON TABLE nexos_business_link TO agenda_app;
