-- Propósito
--   Issue #896 (DEC-200): el resumen diario por WhatsApp dice «entre las {{5}}» y {{5}} es el
--   rango del día: del inicio del primer turno al FIN del último. Para armarlo el worker
--   necesita `ends_at`; `professional_notice_digest_items` lo devuelve como cuarta columna.
--
-- Compatibilidad con un despliegue en curso
--   Cambiar las columnas de un `RETURNS TABLE` exige reemplazar la función (DROP + CREATE,
--   en la misma transacción de Atlas). El worker anterior lee `SELECT starts_at,
--   service_name, attendee_name FROM professional_notice_digest_items(...)`: selecciona por
--   nombre, así que una columna de más no lo rompe y sigue funcionando entre la migración y
--   el reinicio. Los permisos se vuelven a dar tal cual (solo agenda_worker).
--
-- Reglas y decisiones
--   DEC-040 (SECURITY DEFINER, search_path vacío), DEC-036 (roll-forward), DEC-198, DEC-200.
--
-- Clasificación de datos
--   Sin datos nuevos: `ends_at` ya está en `appointment`. Nada se guarda ni se registra.
--
-- Riesgo y recuperación
--   Solo cambia una función de lectura; sin datos ni tablas. Roll-forward: volver a reemplazarla.

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
     WHERE n.nspname = 'public' AND p.proname = 'professional_notice_digest_items'
  ) THEN
    RAISE EXCEPTION 'Esta migración depende de professional_notice_digest_items (DEC-198); debe existir antes.';
  END IF;
END
$$;

DROP FUNCTION professional_notice_digest_items(uuid, uuid);

CREATE FUNCTION professional_notice_digest_items(p_notice_id uuid, p_claim_token uuid)
RETURNS TABLE (starts_at timestamptz, service_name text, attendee_name text, ends_at timestamptz)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT a.starts_at, a.service_name_snapshot, a.attendee_name, a.ends_at
    FROM public.professional_notice n
    JOIN public.business b ON b.id = n.business_id
    JOIN public.appointment a
      ON a.business_id = n.business_id AND a.professional_id = n.professional_id
   WHERE n.id = p_notice_id AND n.claim_token = p_claim_token AND n.status = 'processing'
     AND n.kind = 'digest'
     AND a.status = 'confirmed'
     AND (a.starts_at AT TIME ZONE b.timezone)::date = n.local_date
   ORDER BY a.starts_at;
$$;

REVOKE ALL     ON FUNCTION professional_notice_digest_items(uuid, uuid) FROM PUBLIC;
GRANT  EXECUTE ON FUNCTION professional_notice_digest_items(uuid, uuid) TO agenda_worker;

COMMENT ON FUNCTION professional_notice_digest_items(uuid, uuid) IS
  'Turnos confirmados del día local que resume UN resumen diario reclamado, con su inicio y su fin. Exclusivo de agenda_worker.';
