// El nombre del negocio de un enlace público, para la cabecera de las pantallas
// del cliente que viven fuera del cascarón de la reserva (el acceso a «Mi turno»
// con código, DEC-188). Reutiliza el perfil público ya leído por la reserva; si
// aún no está, lo pide una vez (lectura pública existente, sin contrato nuevo).
// Si falla, la cabecera queda sin nombre: la pantalla funciona igual.
import { computed, watch, type ComputedRef } from 'vue'
import type { BrandAccentKey } from '@/shared/model'
import { publicBusinessLogoUrl } from '@/shared/api/businessLogoUrl'
import { loadPublicProfile, publicAccentFor, publicProfileFor } from './publicProfile'

export function usePublicBusinessName(slug: () => string): ComputedRef<string> {
  watch(
    slug,
    (value) => {
      if (value && !publicProfileFor(value)) void loadPublicProfile(value).catch(() => undefined)
    },
    { immediate: true },
  )
  return computed(() => publicProfileFor(slug())?.name ?? '')
}

/** El color del negocio de un enlace público (DEC-194), del mismo perfil que el nombre. */
export function usePublicBusinessAccent(slug: () => string): ComputedRef<BrandAccentKey | null> {
  return computed(() => publicAccentFor(slug()))
}

/** URL del logo del negocio de un enlace público (DEC-195), o `null` si no tiene o aún no se leyó. */
export function usePublicBusinessLogoUrl(slug: () => string): ComputedRef<string | null> {
  return computed(() => publicBusinessLogoUrl(slug(), publicProfileFor(slug())?.logoUpdatedAt))
}
