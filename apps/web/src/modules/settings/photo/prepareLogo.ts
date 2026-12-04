// Prepara el logo del negocio en el navegador antes de enviarlo (DEC-195): lo reduce a un
// máximo de 512 px por lado SIN recortarlo (un logo no es cuadrado) y lo re-codifica como
// PNG para conservar su transparencia; si el PNG pesa demasiado, cae a JPEG sobre blanco.
// Así el servidor recibe una imagen pequeña y sin metadatos del dispositivo. El servidor
// la vuelve a validar: esto mejora la experiencia, no es la defensa.

export const LOGO_OUTPUT_MAX_SIDE = 512
/** Tope del servidor (shops.MaxLogoBytes) menos un margen. */
export const LOGO_OUTPUT_MAX_BYTES = 480 * 1024
/** Lado mínimo aceptado por el servidor (shops.MinLogoSide). */
export const LOGO_MIN_SIDE = 32
export const LOGO_ACCEPTED_TYPES = ['image/png', 'image/jpeg', 'image/webp']
export const LOGO_ACCEPT_ATTRIBUTE = LOGO_ACCEPTED_TYPES.join(',')
export const LOGO_SOURCE_MAX_BYTES = 12 * 1024 * 1024

export type PrepareLogoFailure = 'unsupported-type' | 'too-large' | 'too-small' | 'unreadable'

export type PrepareLogoResult =
  { kind: 'ready'; blob: Blob; previewUrl: string } | { kind: 'error'; reason: PrepareLogoFailure }

/** Tamaño resultante al ajustar width × height dentro de `max` sin ampliar. Pura y exportada. */
export function fitWithin(
  width: number,
  height: number,
  max: number,
): { width: number; height: number } {
  const scale = Math.min(1, max / Math.max(width, height))
  return {
    width: Math.max(1, Math.round(width * scale)),
    height: Math.max(1, Math.round(height * scale)),
  }
}

function toBlob(canvas: HTMLCanvasElement, type: string, quality?: number): Promise<Blob | null> {
  return new Promise((resolve) => canvas.toBlob(resolve, type, quality))
}

export async function prepareLogo(file: File): Promise<PrepareLogoResult> {
  if (!LOGO_ACCEPTED_TYPES.includes(file.type)) return { kind: 'error', reason: 'unsupported-type' }
  if (file.size > LOGO_SOURCE_MAX_BYTES) return { kind: 'error', reason: 'too-large' }

  try {
    const bitmap = await createImageBitmap(file, { imageOrientation: 'from-image' })
    try {
      if (Math.min(bitmap.width, bitmap.height) < LOGO_MIN_SIDE) {
        return { kind: 'error', reason: 'too-small' }
      }
      const { width, height } = fitWithin(bitmap.width, bitmap.height, LOGO_OUTPUT_MAX_SIDE)
      const canvas = document.createElement('canvas')
      canvas.width = width
      canvas.height = height
      const context = canvas.getContext('2d')
      if (!context) return { kind: 'error', reason: 'unreadable' }
      context.imageSmoothingQuality = 'high'
      context.drawImage(bitmap, 0, 0, width, height)

      let blob = await toBlob(canvas, 'image/png')
      if (blob && blob.size > LOGO_OUTPUT_MAX_BYTES) {
        // Un PNG fotográfico pesa mucho: JPEG sobre blanco (sin transparencia posible).
        context.globalCompositeOperation = 'destination-over'
        context.fillStyle = '#ffffff'
        context.fillRect(0, 0, width, height)
        blob = await toBlob(canvas, 'image/jpeg', 0.88)
      }
      if (!blob || blob.size > LOGO_OUTPUT_MAX_BYTES) return { kind: 'error', reason: 'too-large' }
      return { kind: 'ready', blob, previewUrl: URL.createObjectURL(blob) }
    } finally {
      bitmap.close()
    }
  } catch {
    return { kind: 'error', reason: 'unreadable' }
  }
}
