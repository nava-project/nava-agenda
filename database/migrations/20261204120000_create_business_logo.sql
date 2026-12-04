-- Propósito
--   DEC-195 (#878): crea `business_logo`, el logo opcional de cada negocio. Una fila
--   por negocio como máximo; sin fila = la cabecera usa el nombre y el monograma.
--   Es el protagonista de la reserva pública, «Mi turno», los correos y el panel.
--
-- Decisión de almacenamiento
--   Mismo criterio que professional_photo (DEC-100): no hay almacenamiento de objetos
--   en la infraestructura y añadirlo sería una dependencia nueva sin necesidad
--   demostrada. La imagen vive en PostgreSQL (`bytea`, tope de 512 KiB) y NO en
--   `business`: las lecturas del negocio nunca traen estos bytes (solo `updated_at`,
--   vía LEFT JOIN). El cliente reduce el logo antes de enviarlo y el servidor valida
--   el formato real, el tamaño y las dimensiones. SVG y WebP quedan fuera a propósito:
--   el SVG puede llevar scripts y el decodificador de WebP no está en la biblioteca
--   estándar de Go.
--
-- Clasificación de datos
--   Dato público del negocio (su marca), no personal. Retención: mientras el negocio la
--   conserve; quitarlo borra la fila.
--
-- Plan de avance
--   Una corrección posterior se hace con otra migración (DEC-036). Sin archivo `down`.

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM information_schema.tables
    WHERE table_schema = 'public' AND table_name = 'business'
  ) THEN
    RAISE EXCEPTION 'Esta migración depende de 20261121090000_rename_to_business_professional.sql.';
  END IF;

  IF EXISTS (
    SELECT 1 FROM information_schema.tables
    WHERE table_schema = 'public' AND table_name = 'business_logo'
  ) THEN
    RAISE EXCEPTION 'business_logo ya existe: esta migración no puede aplicarse dos veces.';
  END IF;
END
$$;

CREATE TABLE business_logo (
  business_id  uuid        NOT NULL,
  content_type text        NOT NULL,
  image        bytea       NOT NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now(),

  CONSTRAINT business_logo_pk PRIMARY KEY (business_id),
  CONSTRAINT business_logo_business_fk FOREIGN KEY (business_id)
                                       REFERENCES business (id)
                                       ON DELETE RESTRICT,
  CONSTRAINT business_logo_content_type_ck CHECK (content_type IN ('image/jpeg', 'image/png')),
  CONSTRAINT business_logo_image_size_ck   CHECK (octet_length(image) BETWEEN 1 AND 524288)
);

COMMENT ON TABLE business_logo IS
  'Logo opcional del negocio (DEC-195), una fila como máximo por negocio. Propietario '
  'funcional: módulo shops. Clasificación: dato público de marca. Retención: mientras el '
  'negocio lo conserve; quitarlo borra la fila. Solo content_type y bytes ya validados.';

COMMENT ON COLUMN business_logo.image IS
  'Imagen JPEG o PNG validada por el servidor (formato real, dimensiones acotadas). '
  'Tope de 512 KiB (business_logo_image_size_ck).';

COMMENT ON COLUMN business_logo.updated_at IS
  'Instante del último logo. La API lo expone como `logoUpdatedAt` y como ETag y versión '
  'de la URL para invalidar la caché.';

CREATE TRIGGER business_logo_set_updated_at
  BEFORE UPDATE ON business_logo
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE business_logo ENABLE ROW LEVEL SECURITY;
ALTER TABLE business_logo FORCE  ROW LEVEL SECURITY;

CREATE POLICY business_logo_all_admin_policy ON business_logo
  FOR ALL TO agenda_owner
  USING (true) WITH CHECK (true);

CREATE POLICY business_logo_select_tenant_policy ON business_logo
  FOR SELECT TO agenda_app
  USING (business_id = current_setting('app.business_id')::uuid);

CREATE POLICY business_logo_insert_tenant_policy ON business_logo
  FOR INSERT TO agenda_app
  WITH CHECK (business_id = current_setting('app.business_id')::uuid);

CREATE POLICY business_logo_update_tenant_policy ON business_logo
  FOR UPDATE TO agenda_app
  USING      (business_id = current_setting('app.business_id')::uuid)
  WITH CHECK (business_id = current_setting('app.business_id')::uuid);

CREATE POLICY business_logo_delete_tenant_policy ON business_logo
  FOR DELETE TO agenda_app
  USING (business_id = current_setting('app.business_id')::uuid);

GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE business_logo TO agenda_app;
