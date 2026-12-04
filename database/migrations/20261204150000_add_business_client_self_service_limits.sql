-- Propósito
--   Issue #883. Cada negocio decide cuánto se autogestiona su cliente: cuántas
--   veces puede cambiar la hora de un turno, si puede cancelar por su cuenta y
--   cuántas cancelaciones propias se le admiten en 30 días.
--
-- Columnas nuevas en `business` (nulabilidad con significado)
--   client_reschedule_limit      NULL = sin límite; 0 = no puede cambiar la hora; N = hasta N
--                                veces por turno. Reemplaza el 2 fijo: DEFAULT 2, así los negocios
--                                existentes no cambian de comportamiento.
--   client_cancellation_allowed  false = el cliente no cancela por su cuenta. DEFAULT true.
--   client_cancellation_limit    NULL = sin límite (por defecto); N >= 1 = máximo de cancelaciones
--                                propias por cliente en 30 días móviles. El 0 se expresa apagando
--                                client_cancellation_allowed, no con este valor.
--
-- Seguridad y bloqueo
--   Sin tabla ni política RLS nuevas: `business` ya tiene RLS forzada que cubre la fila completa.
--   ADD COLUMN con DEFAULT constante es de metadatos en PostgreSQL 11+: no reescribe la tabla.
--
-- Recuperación
--   ALTER TABLE business DROP COLUMN client_cancellation_limit, DROP COLUMN
--   client_cancellation_allowed, DROP COLUMN client_reschedule_limit; el código previo ignora los tres.

ALTER TABLE business
    ADD COLUMN client_reschedule_limit smallint DEFAULT 2,
    ADD COLUMN client_cancellation_allowed boolean NOT NULL DEFAULT true,
    ADD COLUMN client_cancellation_limit smallint,
    ADD CONSTRAINT business_client_reschedule_limit_ck
        CHECK (client_reschedule_limit IS NULL OR client_reschedule_limit BETWEEN 0 AND 20),
    ADD CONSTRAINT business_client_cancellation_limit_ck
        CHECK (client_cancellation_limit IS NULL OR client_cancellation_limit BETWEEN 1 AND 20);
