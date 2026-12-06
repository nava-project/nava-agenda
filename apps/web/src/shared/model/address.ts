// Dirección de un lugar de atención (DEC-130, DEC-202): las reglas que comparten Configuración › Ubicación
// y el registro del independiente, para que ambos validen igual y como lo hará el servidor. Puras: sin
// Vue ni red.
import type { LatLng } from './mapPicker'

/** Largo máximo de la dirección, igual que `business_address_ck`. */
export const ADDRESS_MAX_LENGTH = 200

/** Recorta y colapsa espacios, igual que el servidor; `''` si no queda nada. */
export function normalizeAddress(raw: string): string {
  return raw.trim().replace(/\s+/g, ' ')
}

/**
 * Mensaje de error de la dirección, o `undefined` si es válida. Puede ir vacía,
 * salvo que haya un punto marcado a mano en el mapa (DEC-170): el punto siempre
 * viaja con su dirección escrita.
 */
export function validateAddress(raw: string, pin: LatLng | null = null): string | undefined {
  const normalized = normalizeAddress(raw)
  if ([...normalized].length > ADDRESS_MAX_LENGTH) {
    return `La dirección no puede superar ${ADDRESS_MAX_LENGTH} caracteres.`
  }
  if (pin && normalized === '') {
    return 'Escribe la dirección del local: acompaña al punto que marcaste en el mapa.'
  }
  return undefined
}
