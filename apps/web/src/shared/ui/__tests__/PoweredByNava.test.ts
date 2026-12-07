// #906: la firma medía 4,33:1 en claro por atenuarse con `opacity`. jsdom no calcula
// colores, así que se fija sobre el CSS del componente y los valores de los tokens.
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const read = (path: string) => readFileSync(resolve(__dirname, path), 'utf-8')
const component = read('../PoweredByNava.vue')
const tokens = read('../../../styles/tokens.css')

function theme(selector: string): (name: string) => string {
  const start = tokens.indexOf(`${selector} {`)
  const block = tokens.slice(start, tokens.indexOf('\n}', start))
  return (name) => {
    const value = new RegExp(`--${name}:\\s*(#[0-9a-f]{6});`).exec(block)?.[1]
    expect(value, `--${name} en ${selector}`).toBeDefined()
    return value!
  }
}

function luminance(hex: string): number {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
  })
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!
}

function contrast(a: string, b: string): number {
  const [low, high] = [luminance(a), luminance(b)].sort((x, y) => x - y)
  return (high! + 0.05) / (low! + 0.05)
}

describe('PoweredByNava: contraste', () => {
  it('no se atenúa con opacidad ni usa un token de color que no existe', () => {
    expect(component).not.toMatch(/opacity\s*:/)
    for (const [, name] of component.matchAll(/var\((--color-[a-z-]+)/g)) {
      expect(tokens, name).toContain(`${name}:`)
    }
  })

  it.each([':root', ":root[data-app-theme='ink']"])('llega a 4,5:1 en %s', (selector) => {
    const token = theme(selector)
    // Pie de la reserva pública y del turno del cliente.
    expect(contrast(token('color-text-secondary'), token('color-canvas'))).toBeGreaterThan(4.5)
    // Cabecera del panel (variante `inverted`).
    expect(contrast(token('color-on-strong-muted'), token('color-chrome-surface'))).toBeGreaterThan(
      4.5,
    )
  })
})
