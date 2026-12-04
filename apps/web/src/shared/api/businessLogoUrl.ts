// URLs del logo del negocio (DEC-195, #878), listas para el `src` de una imagen. Las usan
// varios módulos (Configuración, panel, reserva pública, «Mi turno»), por eso viven en
// shared/api. `logoUpdatedAt` va como parámetro `v` solo para que el navegador no
// reutilice la copia de un logo anterior; el servidor lo ignora. Sin versión no hay logo:
// devuelven null y la cabecera muestra el nombre del negocio.

/** Logo del negocio de la sesión (panel y Configuración). */
export function privateBusinessLogoUrl(logoUpdatedAt: string | null | undefined): string | null {
  if (!logoUpdatedAt) return null
  return `/api/v1/private/settings/brand/logo?v=${encodeURIComponent(logoUpdatedAt)}`
}

/** Logo público de un negocio por su enlace (reserva pública y «Mi turno»). */
export function publicBusinessLogoUrl(
  slug: string,
  logoUpdatedAt: string | null | undefined,
): string | null {
  if (!logoUpdatedAt || !slug) return null
  return `/api/v1/public/businesses/${encodeURIComponent(slug)}/logo?v=${encodeURIComponent(logoUpdatedAt)}`
}
