import { describe, expect, it } from 'vitest'
import { fitWithin, prepareLogo } from '../prepareLogo'

describe('fitWithin', () => {
  it('reduces the long side to the limit and keeps the aspect ratio (a logo is not cropped)', () => {
    expect(fitWithin(2000, 500, 512)).toEqual({ width: 512, height: 128 })
    expect(fitWithin(500, 1000, 512)).toEqual({ width: 256, height: 512 })
  })

  it('never enlarges a small logo', () => {
    expect(fitWithin(200, 80, 512)).toEqual({ width: 200, height: 80 })
  })

  it('never returns a zero side', () => {
    expect(fitWithin(5000, 1, 512).height).toBe(1)
  })
})

describe('prepareLogo', () => {
  it('rejects a type that is not a raster image before reading it (no SVG)', async () => {
    const svg = new File(['<svg onload="x()"/>'], 'logo.svg', { type: 'image/svg+xml' })
    expect(await prepareLogo(svg)).toEqual({ kind: 'error', reason: 'unsupported-type' })
  })

  it('rejects a source file that is too heavy', async () => {
    const big = new File([new Uint8Array(13 * 1024 * 1024)], 'logo.png', { type: 'image/png' })
    expect(await prepareLogo(big)).toEqual({ kind: 'error', reason: 'too-large' })
  })
})
