// Familia de colores derivada del acento del negocio (DEC-194). El negocio elige
// UNA clave de la paleta cerrada (DEC-110) y de ella salen, por código, todos los
// demás colores de marca de pantalla: hover y pulsado de la acción, fondos suaves,
// el color de contraste (foco y acentos secundarios) y su texto. Así ninguna vista
// conserva un color fijo del sistema cuando el negocio eligió otro, y cada par se
// ajusta hasta cumplir WCAG 2.2 AA contra la superficie del modo (la prueba
// `brandDerived.test.ts` lo mide para las seis claves y los dos modos).
import { contrastRatio, SURFACE_INK, SURFACE_IVORY, type BrandAccent } from './brandPalette'

export interface DerivedMode {
  /** Acento medido del modo (relleno de la acción y tinta de rombos y filetes). */
  accent: string
  /** Texto sobre el relleno de la acción. */
  onAction: string
  actionHover: string
  actionActive: string
  /** Fondos suaves (acción secundaria, fichas) y su estado pulsado. */
  soft: string
  softActive: string
  /**
   * Color de contraste: el mismo tono del negocio en su extremo (muy oscuro en Día,
   * muy claro en Noche), para el anillo de foco. Combina siempre con el acento y se
   * distingue de él y de la superficie (≥ 7:1 contra el lienzo y el papel).
   */
  contrast: string
  /** Cielo de la franja del día (de la noche al alba y al mediodía) en el tono del negocio. */
  sky: Record<'night' | 'dawn' | 'morning' | 'noon' | 'afternoon' | 'dusk', string>
  /** Lavado suave para los bloques de horas (mañana, tarde y noche). */
  wash: string
}

export interface DerivedFamily {
  day: DerivedMode
  night: DerivedMode
}

const AA_TEXT = 4.5
const NIGHT_CANVAS = SURFACE_INK
const NIGHT_PAPER = '#151b35'
const DAY_CANVAS = SURFACE_IVORY
const DAY_PAPER = '#fffdf8'
const WHITE = '#ffffff'

type Rgb = [number, number, number]

function toRgb(hex: string): Rgb {
  const n = Number.parseInt(hex.slice(1), 16)
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255]
}

function toHex([r, g, b]: Rgb): string {
  const h = (v: number) =>
    Math.round(Math.min(255, Math.max(0, v)))
      .toString(16)
      .padStart(2, '0')
  return `#${h(r)}${h(g)}${h(b)}`
}

/** Mezcla `a` con `b`: `t` = 0 deja `a`, `t` = 1 deja `b`. */
export function mixColors(a: string, b: string, t: number): string {
  const [ar, ag, ab] = toRgb(a)
  const [br, bg, bb] = toRgb(b)
  return toHex([ar + (br - ar) * t, ag + (bg - ag) * t, ab + (bb - ab) * t])
}

function toHsl(hex: string): [number, number, number] {
  const [r, g, b] = toRgb(hex).map((v) => v / 255) as Rgb
  const max = Math.max(r, g, b)
  const min = Math.min(r, g, b)
  const l = (max + min) / 2
  if (max === min) return [0, 0, l]
  const d = max - min
  const s = l > 0.5 ? d / (2 - max - min) : d / (max + min)
  let h: number
  if (max === r) h = (g - b) / d + (g < b ? 6 : 0)
  else if (max === g) h = (b - r) / d + 2
  else h = (r - g) / d + 4
  return [h * 60, s, l]
}

function fromHsl(h: number, s: number, l: number): string {
  const hue = ((h % 360) + 360) % 360
  const f = (n: number) => {
    const k = (n + hue / 30) % 12
    const a = s * Math.min(l, 1 - l)
    return l - a * Math.max(-1, Math.min(k - 3, 9 - k, 1))
  }
  return toHex([f(0) * 255, f(8) * 255, f(4) * 255])
}

/**
 * Contraste de color: el mismo tono y la luminosidad movida hacia el extremo hasta
 * superar 7:1 sobre el lienzo y el papel del modo. Un solo tono, sin otro color.
 */
function contrastTone(accent: string, canvas: string, paper: string, lighten: boolean): string {
  const [h, s] = toHsl(accent)
  const sat = Math.min(0.6, Math.max(0.3, s))
  const step = lighten ? 0.02 : -0.02
  let l = lighten ? 0.8 : 0.24
  let out = fromHsl(h, sat, l)
  for (let i = 0; i < 40; i += 1) {
    if (contrastRatio(out, canvas) >= 7 && contrastRatio(out, paper) >= 7) break
    l = Math.min(0.97, Math.max(0.03, l + step))
    out = fromHsl(h, sat, l)
  }
  return out
}

/** El cielo del día en el tono del negocio: hondo de noche, claro al mediodía. */
function skyTones(accent: string): DerivedMode['sky'] {
  const [h, s] = toHsl(accent)
  const sat = Math.min(0.6, Math.max(0.4, s))
  return {
    night: fromHsl(h, sat, 0.24),
    dawn: fromHsl(h - 10, sat, 0.56),
    morning: fromHsl(h - 4, sat, 0.7),
    noon: fromHsl(h, sat * 0.8, 0.9),
    afternoon: fromHsl(h + 4, sat, 0.7),
    dusk: fromHsl(h + 12, sat, 0.46),
  }
}

function deriveMode(accent: string, night: boolean): DerivedMode {
  const canvas = night ? NIGHT_CANVAS : DAY_CANVAS
  const paper = night ? NIGHT_PAPER : DAY_PAPER
  // Sobre el relleno de la acción: la superficie en Noche (tinta), blanco en Día.
  const onAction = night ? canvas : WHITE
  // Hover y pulsado se mueven hacia el texto de la acción, de modo que el contraste
  // con ella solo puede subir; nunca baja del que ya tenía el acento medido.
  const toward = night ? WHITE : '#000000'
  const contrast = contrastTone(accent, canvas, paper, night)
  return {
    accent,
    onAction,
    actionHover: mixColors(accent, toward, 0.16),
    actionActive: mixColors(accent, toward, 0.3),
    soft: mixColors(paper, accent, night ? 0.16 : 0.1),
    softActive: mixColors(paper, accent, night ? 0.28 : 0.2),
    contrast,
    sky: skyTones(accent),
    wash: mixColors(paper, accent, night ? 0.1 : 0.07),
  }
}

export function deriveAccentFamily(accent: BrandAccent): DerivedFamily {
  return { day: deriveMode(accent.ivory, false), night: deriveMode(accent.ink, true) }
}

/** Variables CSS que `paintBusinessAccent` escribe en <html> (nombre → valor). */
export function derivedCssVariables(accent: BrandAccent): Record<string, string> {
  const family = deriveAccentFamily(accent)
  const vars: Record<string, string> = {}
  for (const [suffix, mode] of [
    ['day', family.day],
    ['night', family.night],
  ] as const) {
    vars[`--business-accent-${suffix}`] = mode.accent
    vars[`--business-on-action-${suffix}`] = mode.onAction
    vars[`--business-action-hover-${suffix}`] = mode.actionHover
    vars[`--business-action-active-${suffix}`] = mode.actionActive
    vars[`--business-soft-${suffix}`] = mode.soft
    vars[`--business-soft-active-${suffix}`] = mode.softActive
    vars[`--business-contrast-${suffix}`] = mode.contrast
    vars[`--business-wash-${suffix}`] = mode.wash
    for (const [name, value] of Object.entries(mode.sky)) {
      vars[`--business-sky-${name}-${suffix}`] = value
    }
  }
  return vars
}

const NAMES = [
  'accent',
  'on-action',
  'action-hover',
  'action-active',
  'soft',
  'soft-active',
  'contrast',
  'wash',
  'sky-night',
  'sky-dawn',
  'sky-morning',
  'sky-noon',
  'sky-afternoon',
  'sky-dusk',
] as const

/** Todas las variables `--business-*` que se pintan y se retiran juntas. */
export const BUSINESS_VARIABLES: readonly string[] = NAMES.flatMap((n) => [
  `--business-${n}-day`,
  `--business-${n}-night`,
])

/**
 * Pinta en `root` el acento del negocio para los dos modos (DEC-188):
 * tokens.css toma `--business-accent-day` en Día y `--business-accent-night` en
 * Noche. `null` lo retira y deja el Alba de la marca.
 */
export function paintBusinessAccent(root: HTMLElement, accent: BrandAccent | null): void {
  for (const name of BUSINESS_VARIABLES) root.style.removeProperty(name)
  if (accent === null) return
  // DEC-194: del acento se derivan por código la acción, el hover, los fondos
  // suaves y el color de contraste (brandDerived.ts).
  for (const [name, value] of Object.entries(derivedCssVariables(accent))) {
    root.style.setProperty(name, value)
  }
}
