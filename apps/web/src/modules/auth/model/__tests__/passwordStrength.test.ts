/**
 * Heurística de la barra de seguridad (issue #893, DEC-201): cuatro niveles coherentes con
 * DEC-063. Solo el mínimo de 10 caracteres separa «débil» de lo demás por política; el resto es
 * orientación.
 */
import { describe, it, expect } from 'vitest'
import { evaluatePasswordStrength } from '../passwordStrength'

const level = (password: string, email = '') => evaluatePasswordStrength(password, email).level

describe('evaluatePasswordStrength', () => {
  it('sin contraseña no hay nivel ni texto', () => {
    expect(evaluatePasswordStrength('')).toEqual({ level: 0, label: '', tip: '' })
  })

  it('menos de 10 caracteres es débil, también si es variada (DEC-063)', () => {
    expect(level('a')).toBe(1)
    expect(level('Xk3$pL9z!')).toBe(1) // 9 caracteres
    expect(evaluatePasswordStrength('Xk3$pL9z!').tip).toContain('al menos 10')
  })

  it.each([
    ['la contraseña igual al correo', 'ana.perez@ejemplo.test', 'ana.perez@ejemplo.test'],
    ['una clave común', 'qwertyuiop', ''],
    ['«contraseña» sin tildes ni mayúsculas', 'CONTRASEÑA', ''],
    ['un solo carácter repetido', 'aaaaaaaaaaaa', ''],
    ['un trozo repetido', 'abcabcabcabcabc', ''],
    ['una secuencia', '1234567890123', ''],
    ['una secuencia descendente', 'zyxwvutsrqpo', ''],
    ['tres caracteres distintos', 'abababcabcab', ''],
  ])('%s es débil', (_name, password, email) => {
    expect(level(password, email)).toBe(1)
  })

  it('diez caracteres sin nada evidente es aceptable', () => {
    expect(level('limonadas7')).toBe(2)
    expect(evaluatePasswordStrength('limonadas7').label).toBe('Aceptable')
  })

  it('doce caracteres variados es buena', () => {
    expect(level('jirafa-azul42')).toBe(3)
    expect(evaluatePasswordStrength('jirafa-azul42').label).toBe('Buena')
  })

  it('diez caracteres con tres clases y variedad es buena aunque sea corta', () => {
    expect(level('Mo7ra-Fuga')).toBe(3)
  })

  it('16 caracteres o más con variedad es fuerte, también una frase en minúsculas', () => {
    expect(level('tres tigres tristes comen trigo')).toBe(4)
    expect(level('Mo7ra-Fuga-luna-22')).toBe(4)
    expect(evaluatePasswordStrength('tres tigres tristes comen trigo').label).toBe('Fuerte')
    expect(evaluatePasswordStrength('tres tigres tristes comen trigo').tip).toBe('')
  })

  it('una palabra común dentro de una clave larga la deja en aceptable, nunca por encima', () => {
    expect(level('mi-clave-de-nava-agenda-2026')).toBe(2)
    expect(evaluatePasswordStrength('mi-clave-de-nava-agenda-2026').tip).toContain(
      'palabras comunes',
    )
  })

  it('usar parte del correo la deja en aceptable', () => {
    expect(level('anaperez-2026-ok-x', 'anaperez@ejemplo.test')).toBe(2)
    expect(evaluatePasswordStrength('anaperez-2026-ok-x', 'anaperez@ejemplo.test').tip).toContain(
      'correo',
    )
  })

  it('crece con la longitud: más caracteres nunca baja el nivel', () => {
    let previous = 0
    for (const password of ['limonadas7', 'limonadas7-azul', 'limonadas7-azul-y-roja-9']) {
      const current = level(password)
      expect(current).toBeGreaterThanOrEqual(previous)
      previous = current
    }
  })

  it('es pura y estable', () => {
    expect(evaluatePasswordStrength('jirafa-azul42', 'a@b.co')).toEqual(
      evaluatePasswordStrength('jirafa-azul42', 'a@b.co'),
    )
  })
})
