/**
 * PasswordStrengthMeter (issue #893, DEC-201): los cuatro tramos se llenan según el nivel y el
 * texto lo dice con palabras, sin depender del color.
 */
import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import { axe } from 'vitest-axe'
import PasswordStrengthMeter from '../PasswordStrengthMeter.vue'

const filled = (wrapper: ReturnType<typeof mount>) =>
  wrapper.findAll('.strength__segment--on').length

describe('PasswordStrengthMeter', () => {
  it('sin contraseña no llena ningún tramo y explica qué hará', () => {
    const wrapper = mount(PasswordStrengthMeter, { props: { password: '' } })
    expect(filled(wrapper)).toBe(0)
    expect(wrapper.text()).toContain('Escribe tu contraseña')
  })

  it.each([
    ['corta', 1, 'Débil'],
    ['limonadas7', 2, 'Aceptable'],
    ['jirafa-azul42', 3, 'Buena'],
    ['tres tigres tristes comen trigo', 4, 'Fuerte'],
  ])('«%s» llena %i tramos y dice «%s»', (password, segments, label) => {
    const wrapper = mount(PasswordStrengthMeter, { props: { password } })
    expect(wrapper.findAll('.strength__segment')).toHaveLength(4)
    expect(filled(wrapper)).toBe(segments)
    expect(wrapper.text()).toContain(`Seguridad: ${label}`)
  })

  it('tiene en cuenta el correo y da una pista para mejorar', () => {
    const wrapper = mount(PasswordStrengthMeter, {
      props: { password: 'anaperez-2026-ok-x', email: 'anaperez@ejemplo.test' },
    })
    expect(wrapper.text()).toContain('Aceptable')
    expect(wrapper.text()).toContain('correo')
  })

  it('anuncia el nivel en una región viva y no tiene violaciones de accesibilidad', async () => {
    const wrapper = mount(PasswordStrengthMeter, {
      props: { password: 'jirafa-azul42' },
      attachTo: document.body,
    })
    expect(wrapper.get('[role="status"]').attributes('aria-live')).toBe('polite')
    expect(
      await axe(wrapper.element as HTMLElement, {
        rules: { region: { enabled: false }, 'color-contrast': { enabled: false } },
      }),
    ).toHaveNoViolations()
    wrapper.unmount()
  })
})
