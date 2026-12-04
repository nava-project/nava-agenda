import { describe, expect, it, vi } from 'vitest'
import { defineComponent, ref } from 'vue'
import { mount } from '@vue/test-utils'

const loadPublicProfile = vi.fn()
const publicProfileFor = vi.fn()
vi.mock('@/modules/public-booking', () => ({ loadPublicProfile, publicProfileFor }))

const { useBusinessDayHours } = await import('../useBusinessDayHours')

function setup(initial: string | null) {
  const slug = ref<string | null>(initial)
  let hours!: ReturnType<typeof useBusinessDayHours>
  mount(
    defineComponent({
      setup() {
        hours = useBusinessDayHours(() => slug.value)
        return () => null
      },
    }),
  )
  return { slug, hours: () => hours }
}

describe('useBusinessDayHours', () => {
  it('lee el perfil público del enlace y da los tramos del día del turno en la zona del negocio', () => {
    loadPublicProfile.mockReset()
    publicProfileFor.mockReturnValue({
      openingHours: [{ dayOfWeek: 'MONDAY', opens: '05:00', closes: '22:00' }],
    })
    const { hours } = setup('vibras-barberia')

    expect(loadPublicProfile).toHaveBeenCalledWith('vibras-barberia')
    // 2026-12-07 21:45 UTC = lunes 4:45 p. m. en Bogotá.
    expect(hours()('2026-12-07T21:45:00Z', 'America/Bogota')).toEqual([{ start: 300, end: 1320 }])
  })

  it('sin enlace o con el perfil aún sin llegar devuelve null: la regla usa su ventana por defecto', () => {
    loadPublicProfile.mockReset()
    publicProfileFor.mockReturnValue(null)
    const sinEnlace = setup(null)
    expect(loadPublicProfile).not.toHaveBeenCalled()
    expect(sinEnlace.hours()('2026-12-07T21:45:00Z', 'America/Bogota')).toBeNull()

    const sinPerfil = setup('vibras-barberia')
    expect(sinPerfil.hours()('2026-12-07T21:45:00Z', 'America/Bogota')).toBeNull()
  })
})
