import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import PublicFrame from '../PublicFrame.vue'

afterEach(() => {
  document.documentElement.removeAttribute('style')
})

describe('PublicFrame · color del negocio (DEC-194)', () => {
  it('pinta la familia derivada del acento en <html> y la retira al desmontarse', () => {
    const w = mount(PublicFrame, { props: { businessName: 'Vibras', brandAccent: 'emerald' } })
    const root = document.documentElement.style
    expect(root.getPropertyValue('--business-accent-day')).toBe('#1c6a4d')
    expect(root.getPropertyValue('--business-action-hover-day')).toMatch(/^#/)
    expect(root.getPropertyValue('--business-contrast-night')).toMatch(/^#/)
    w.unmount()
    expect(root.getPropertyValue('--business-accent-day')).toBe('')
  })

  it('cambia el color cuando cambia el negocio', async () => {
    const w = mount(PublicFrame, { props: { brandAccent: 'emerald' } })
    await w.setProps({ brandAccent: 'copper' })
    expect(document.documentElement.style.getPropertyValue('--business-accent-day')).toBe('#8b4a1e')
    w.unmount()
  })

  it('sin acento, o con Alba, no escribe nada y deja el sistema de siempre', () => {
    const w = mount(PublicFrame, { props: { brandAccent: null } })
    expect(document.documentElement.style.getPropertyValue('--business-accent-day')).toBe('')
    w.unmount()
    const alba = mount(PublicFrame, { props: { brandAccent: 'brass' } })
    expect(document.documentElement.style.getPropertyValue('--business-accent-day')).toBe('')
    alba.unmount()
  })
})
