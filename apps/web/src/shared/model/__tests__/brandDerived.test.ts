/**
 * Los colores derivados del acento (DEC-194) cumplen WCAG 2.2 AA en las seis
 * claves y los dos modos: si cambia la fórmula o la paleta y algún par baja de
 * AA, falla aquí.
 */
import { describe, expect, it } from 'vitest'
import { BRAND_ACCENTS, contrastRatio, SURFACE_INK, SURFACE_IVORY } from '../brandPalette'
import { BUSINESS_VARIABLES, deriveAccentFamily, paintBusinessAccent } from '../brandDerived'

const AA_TEXT = 4.5
const AA_UI = 3

describe.each(BRAND_ACCENTS.map((a) => [a.key, a] as const))(
  'familia derivada de %s',
  (_k, accent) => {
    const family = deriveAccentFamily(accent)
    for (const [label, mode, canvas, paper] of [
      ['Día', family.day, SURFACE_IVORY, '#fffdf8'],
      ['Noche', family.night, SURFACE_INK, '#151b35'],
    ] as const) {
      it(`${label}: acción, hover y pulsado llevan su texto en AA`, () => {
        for (const fill of [mode.accent, mode.actionHover, mode.actionActive]) {
          expect(contrastRatio(mode.onAction, fill)).toBeGreaterThanOrEqual(AA_TEXT)
        }
      })

      it(`${label}: el foco es del mismo tono, se lee sobre lienzo y papel y difiere del acento`, () => {
        expect(contrastRatio(mode.contrast, canvas)).toBeGreaterThanOrEqual(7)
        expect(contrastRatio(mode.contrast, paper)).toBeGreaterThanOrEqual(7)
        expect(mode.contrast).not.toBe(mode.accent)
      })

      it(`${label}: el cielo y el lavado salen solo del tono del negocio`, () => {
        expect(Object.keys(mode.sky)).toHaveLength(6)
        for (const color of [...Object.values(mode.sky), mode.wash]) {
          expect(color).toMatch(/^#[0-9a-f]{6}$/)
        }
        // El lavado de los bloques de horas deja leer el texto de la página encima.
        expect(contrastRatio(mode.wash, paper)).toBeLessThan(1.5)
      })

      it(`${label}: el borde suave se distingue de su fondo`, () => {
        expect(contrastRatio(mode.accent, mode.soft)).toBeGreaterThanOrEqual(AA_UI)
        expect(contrastRatio(mode.accent, mode.softActive)).toBeGreaterThanOrEqual(AA_UI)
      })
    }
  },
)

describe('paintBusinessAccent', () => {
  it('pinta toda la familia y la retira junta', () => {
    const root = document.createElement('div')
    paintBusinessAccent(root, BRAND_ACCENTS[1]!)
    for (const name of BUSINESS_VARIABLES) expect(root.style.getPropertyValue(name)).toMatch(/^#/)
    paintBusinessAccent(root, null)
    for (const name of BUSINESS_VARIABLES) expect(root.style.getPropertyValue(name)).toBe('')
  })
})
