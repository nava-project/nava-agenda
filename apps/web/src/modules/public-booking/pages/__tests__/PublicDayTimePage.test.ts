/**
 * PublicDayTimePage («Día y hora», DEC-188): una sola lectura de disponibilidad
 * para todos los profesionales (DEC-162); el profesional es un filtro con
 * «Cualquiera» por defecto y oculto si solo hay uno; días con su luz libre
 * real; horas por Mañana/Tarde/Noche con nombre completo para el lector; el
 * pase dice quién atiende y lleva a «Tus datos» con ese profesional.
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { nextTick, ref } from 'vue'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { axe } from 'vitest-axe'

const replaceMock = vi.hoisted(() => vi.fn())
// La gracia del cargador mide el tiempo real: aquí la red simulada responde al
// instante y la gracia lo trata así; las pruebas que la miden usan fake timers (#834).
vi.mock('@/shared/composables/useLoaderGrace', async (original) =>
  (await import('@/shared/composables/__tests__/instantLoaderGrace')).instantLoaderGrace(
    await original(),
  ),
)

vi.mock('vue-router', async (original) => ({
  ...(await original<typeof import('vue-router')>()),
  useRouter: () => ({ replace: replaceMock }),
}))

const listProfessionalsMock = vi.hoisted(() => vi.fn())
vi.mock('../../api/listPublicProfessionalsApi', () => ({
  listPublicProfessionals: listProfessionalsMock,
}))
const availabilityMock = vi.hoisted(() => vi.fn())
vi.mock('../../api/listPublicServiceAvailabilityApi', () => ({
  listPublicServiceAvailability: availabilityMock,
}))
const servicesMock = vi.hoisted(() => vi.fn())
vi.mock('../../model/publicServices', () => ({ loadPublicServices: servicesMock }))
vi.mock('../../model/publicProfile', () => ({
  loadPublicProfile: vi.fn().mockResolvedValue({ kind: 'not-found' }),
  publicProfileFor: () => null,
}))
// Las reseñas tienen su propia suite.
vi.mock('../../components/ProfessionalReviews.vue', () => ({
  default: { template: '<div class="reviews-stub" />' },
}))

const { default: PublicDayTimePage } = await import('../PublicDayTimePage.vue')
const { bookingChromeKey } = await import('../../model/bookingChrome')
const { chosenStartFor, markReturnFromDetails, rememberChosenStart, resetChosenStarts } =
  await import('../../model/chosenStart')

const ANA = {
  id: 'pro-ana',
  fullName: 'Ana Ruiz',
  description: 'Cortes clásicos.',
  photoUpdatedAt: null,
  rating: null,
  ratingCount: 0,
}
const BETO = {
  id: 'pro-beto',
  fullName: 'Beto Gil',
  description: null,
  photoUpdatedAt: null,
  rating: null,
  ratingCount: 0,
}
const SERVICE = {
  id: 'svc',
  name: 'Corte clásico',
  description: null,
  durationMinutes: 45,
  price: '35000.00',
  currency: 'COP',
}

// Lunes 14 y martes 15 de enero de 2030 en Bogotá.
const slots = [
  { professionalId: ANA.id, startsAt: '2030-01-14T09:00:00-05:00' },
  { professionalId: BETO.id, startsAt: '2030-01-14T09:00:00-05:00' },
  { professionalId: BETO.id, startsAt: '2030-01-14T14:00:00-05:00' },
  { professionalId: ANA.id, startsAt: '2030-01-15T18:30:00-05:00' },
]

function respond(professionals = [ANA, BETO], available = slots) {
  servicesMock.mockResolvedValue({ kind: 'success', services: [SERVICE] })
  listProfessionalsMock.mockResolvedValue({ kind: 'success', professionals })
  availabilityMock.mockResolvedValue({
    kind: 'success',
    availability: {
      slots: available,
      durationMinutes: 45,
      timezone: 'America/Bogota',
      slotGridMinutes: 15,
    },
  })
}

function mountPage(professionalId: string | null = null, date: string | null = null) {
  return mount(PublicDayTimePage, {
    props: { slug: 'barberia', serviceId: 'svc', professionalId, date },
    attachTo: document.body,
    global: {
      stubs: {
        RouterLink: {
          props: ['to'],
          template: '<a href="#" :data-to="JSON.stringify(to)"><slot /></a>',
        },
      },
    },
  })
}

const hours = (w: VueWrapper) => w.findAll('[role="radiogroup"][aria-label="Hora"] [role="radio"]')
const days = (w: VueWrapper) => w.findAll('[role="radiogroup"][aria-label="Día"] [role="radio"]')
const chip = (w: VueWrapper, name: string) =>
  w.findAll('.bk-chip').find((c) => c.text().includes(name))!

beforeEach(() => {
  replaceMock.mockReset()
  listProfessionalsMock.mockReset()
  availabilityMock.mockReset()
  servicesMock.mockReset()
  resetChosenStarts()
  document.body.innerHTML = ''
})

describe('PublicDayTimePage', () => {
  it('shows silhouettes while loading', () => {
    servicesMock.mockReturnValue(new Promise(() => {}))
    listProfessionalsMock.mockReturnValue(new Promise(() => {}))
    availabilityMock.mockReturnValue(new Promise(() => {}))
    const wrapper = mountPage()
    expect(wrapper.get('main').attributes('aria-busy')).toBe('true')
    expect(wrapper.get('h1').text()).toBe('Cargando las horas libres…')
  })

  it('keeps «Cargando las horas libres…» in view once it could be seen, instead of flashing it (#820)', async () => {
    vi.useFakeTimers()
    try {
      respond()
      const late = availabilityMock.getMockImplementation()
      // Las horas llegan a los 350 ms, justo después de que el cargador aparece.
      availabilityMock.mockImplementation(
        (...args: unknown[]) => new Promise((ok) => setTimeout(() => ok(late?.(...args)), 350)),
      )
      const wrapper = mountPage()
      await vi.advanceTimersByTimeAsync(350)
      expect(wrapper.get('main').attributes('aria-busy')).toBe('true')
      await vi.advanceTimersByTimeAsync(240)
      expect(wrapper.get('main').attributes('aria-busy')).toBe('true')
      await vi.advanceTimersByTimeAsync(20)
      expect(wrapper.get('h1').text()).toBe('Elige día y hora')
    } finally {
      vi.useRealTimers()
    }
  })

  it('shows the hours at once when they arrive before the loader appears (#820)', async () => {
    vi.useFakeTimers()
    try {
      respond()
      const late = availabilityMock.getMockImplementation()
      // Las horas llegan a los 200 ms, antes de que el cargador aparezca.
      availabilityMock.mockImplementation(
        (...args: unknown[]) => new Promise((ok) => setTimeout(() => ok(late?.(...args)), 200)),
      )
      const wrapper = mountPage()
      await vi.advanceTimersByTimeAsync(200)
      expect(wrapper.get('h1').text()).toBe('Elige día y hora')
    } finally {
      vi.useRealTimers()
    }
  })

  it('reads availability once for every professional and offers «Cualquiera» by default', async () => {
    respond()
    const wrapper = mountPage()
    await flushPromises()

    expect(availabilityMock).toHaveBeenCalledTimes(1)
    expect(availabilityMock).toHaveBeenCalledWith('barberia', 'svc')
    expect(chip(wrapper, 'Cualquiera').attributes('aria-checked')).toBe('true')
    // 9:00 la ofrecen los dos y aparece una sola vez.
    expect(hours(wrapper).map((h) => h.attributes('aria-label'))).toEqual([
      expect.stringMatching(/^9:00\s?a\.\s?m\., mañana$/),
      expect.stringMatching(/^2:00\s?p\.\s?m\., tarde$/),
    ])
    expect(wrapper.findAll('.bk-hours__label').map((l) => l.text())).toEqual(['Mañana', 'Tarde'])
  })

  it('tells each day its real count of free hours and draws its light from it', async () => {
    respond()
    const wrapper = mountPage()
    await flushPromises()
    const [monday, tuesday] = days(wrapper)
    expect(monday!.attributes('aria-label')).toMatch(/14 de enero de 2030, 2 horarios libres$/)
    expect(tuesday!.attributes('aria-label')).toMatch(/15 de enero de 2030, 1 horario libre$/)
    expect(monday!.attributes('aria-checked')).toBe('true')
  })

  it('filters by a professional without asking the server again, and keeps it in the URL', async () => {
    respond()
    const wrapper = mountPage()
    await flushPromises()

    await chip(wrapper, 'Ana Ruiz').trigger('click')
    expect(availabilityMock).toHaveBeenCalledTimes(1)
    expect(replaceMock).toHaveBeenCalledWith({
      name: 'reserva-publica-horario',
      params: { slug: 'barberia', serviceId: 'svc' },
      query: { profesional: ANA.id },
    })
    expect(hours(wrapper)).toHaveLength(1)
    expect(wrapper.text()).toContain('Cortes clásicos.')
  })

  it('builds the pass as you choose and assigns «Cualquiera» to the first free professional', async () => {
    respond()
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.find('a.bk-cta').exists()).toBe(false)

    await hours(wrapper)[0]!.trigger('click')
    const chosen = hours(wrapper)[0]!
    expect(chosen.attributes('aria-checked')).toBe('true')
    // La elegida es el chip de su minuto en la fila de su hora, que dice a. m./p. m.
    expect(chosen.text()).toBe(':00')
    expect(chosen.attributes('aria-label')).toMatch(/^9:00\s?a\.\s?m\., mañana$/)
    const row = wrapper.get('.bk-hrow--chosen')
    expect(row.get('.bk-hrow__hour').text()).toMatch(/^9\s?a\.\s?m\.$/)

    const pase = wrapper.get('.bk-pase')
    expect(pase.text()).toContain('Corte clásico')
    expect(pase.text()).toContain('35.000')
    expect(pase.text()).toContain('Con Ana Ruiz')
    expect(pase.text()).toMatch(/9:00\s?a\.\s?m\. – 9:45\s?a\.\s?m\./)

    const next = JSON.parse(wrapper.get('a.bk-cta').attributes('data-to')!)
    expect(next).toEqual({
      name: 'reserva-publica-cliente',
      params: {
        slug: 'barberia',
        serviceId: 'svc',
        professionalId: ANA.id,
        startsAt: '2030-01-14T09:00:00-05:00',
      },
      query: { cualquiera: '1' },
    })
  })

  it('says «Seguir con tus datos» without a text arrow (#745)', async () => {
    respond()
    const wrapper = mountPage()
    await flushPromises()
    await hours(wrapper)[0]!.trigger('click')
    const cta = wrapper.get('a.bk-cta')
    expect(cta.text()).toContain('Seguir con tus datos')
    expect(cta.text()).not.toContain('→')
  })

  it('keeps the day arrows in their own column, after the days, never over them (#745)', async () => {
    respond()
    const wrapper = mountPage()
    await flushPromises()
    const wrap = wrapper.get('.bk-days-wrap')
    const children = wrap.element.children
    expect(children[0]!.classList.contains('bk-days')).toBe(true)
    expect(children[1]!.classList.contains('bk-days__navs')).toBe(true)
    // Al empezar no hay días hacia atrás: la flecha se apaga en su sitio.
    const before = wrapper.get('.bk-days__nav--before')
    expect(before.attributes('disabled')).toBeDefined()
    expect(before.attributes('aria-hidden')).toBe('true')
  })

  it('keeps a professional chosen in the URL and sends it on without «cualquiera»', async () => {
    respond()
    const wrapper = mountPage(BETO.id)
    await flushPromises()
    expect(chip(wrapper, 'Beto Gil').attributes('aria-checked')).toBe('true')
    await hours(wrapper)[1]!.trigger('click')
    const next = JSON.parse(wrapper.get('a.bk-cta').attributes('data-to')!)
    expect(next.params.professionalId).toBe(BETO.id)
    expect(next.query).toEqual({})
  })

  it('keeps the scrolling day strip out of the Tab order: only the active day is a stop', async () => {
    respond()
    const wrapper = mountPage()
    await flushPromises()
    // Firefox da parada propia a un contenedor desplazable sin tabindex (#773).
    expect(wrapper.get('.bk-days').attributes('tabindex')).toBe('-1')
    expect(wrapper.findAll('.bk-day[tabindex="0"]')).toHaveLength(1)
  })

  it('makes the professional chips a single Tab stop that arrows move through', async () => {
    respond()
    const wrapper = mountPage()
    await flushPromises()
    const chips = wrapper.findAll('.bk-chip')
    expect(chips.map((c) => c.attributes('tabindex'))).toEqual(['0', '-1', '-1'])
    await wrapper.get('.bk-chips').trigger('keydown', { key: 'ArrowRight' })
    expect(replaceMock).toHaveBeenLastCalledWith({
      name: 'reserva-publica-horario',
      params: { slug: 'barberia', serviceId: 'svc' },
      query: { profesional: ANA.id },
    })
  })

  it('says the month once and again only when it changes', async () => {
    respond()
    const wrapper = mountPage()
    await flushPromises()
    const months = days(wrapper).map((d) => d.get('.bk-day__month').text())
    expect(months[0]).not.toBe('')
    expect(months.slice(1).every((m) => m === '')).toBe(true)
  })

  it('hides the chips when a single professional attends, and says who', async () => {
    respond(
      [ANA],
      slots.filter((s) => s.professionalId === ANA.id),
    )
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.find('.bk-chips').exists()).toBe(false)
    expect(wrapper.get('.bk-attends').text()).toContain('Te atiende Ana Ruiz')
  })

  it('offers to look with anyone when the chosen professional has no free hours', async () => {
    respond(
      [ANA, BETO],
      slots.filter((s) => s.professionalId === ANA.id),
    )
    const wrapper = mountPage(BETO.id)
    await flushPromises()
    expect(wrapper.text()).toContain('Beto Gil no tiene horas libres en los próximos días.')
    await wrapper
      .findAll('button')
      .find((b) => b.text() === 'Ver con cualquiera')!
      .trigger('click')
    expect(hours(wrapper).length).toBeGreaterThan(0)
  })

  it('says so when the service has no professionals', async () => {
    respond([], [])
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.text()).toContain('no tiene profesionales disponibles en este momento')
  })

  it('moves between days and hours with the arrow keys, selecting as it goes', async () => {
    respond()
    const wrapper = mountPage()
    await flushPromises()

    await wrapper.get('[aria-label="Día"]').trigger('keydown', { key: 'ArrowRight' })
    expect(days(wrapper)[1]!.attributes('aria-checked')).toBe('true')
    expect(hours(wrapper)).toHaveLength(1)
    expect(wrapper.findAll('.bk-hours__label').map((l) => l.text())).toEqual(['Noche'])

    await wrapper.get('[aria-label="Día"]').trigger('keydown', { key: 'Home' })
    await wrapper.get('[aria-label="Hora"]').trigger('keydown', { key: 'ArrowRight' })
    expect(hours(wrapper)[1]!.attributes('aria-checked')).toBe('true')
    expect(document.activeElement).toBe(hours(wrapper)[1]!.element)
  })

  it('shows the uniform not-found guidance for an unknown link', async () => {
    respond()
    availabilityMock.mockResolvedValue({ kind: 'not-found' })
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('Este enlace no lleva a ninguna agenda')
  })

  it('has no accessibility violations with an hour chosen', async () => {
    respond()
    const wrapper = mountPage()
    await flushPromises()
    await hours(wrapper)[0]!.trigger('click')
    expect(await axe(wrapper.element)).toHaveNoViolations()
  })

  // H7 (#824): al volver de «Tus datos», la hora elegida vuelve marcada.
  describe('a day asked in the link (?fecha=, #904)', () => {
    const activeDay = (w: VueWrapper) =>
      days(w)
        .find((d) => d.attributes('aria-checked') === 'true')!
        .attributes('aria-label')
    const notice = (w: VueWrapper) => w.find('.bk-daytime__lost')

    it('opens on that day, without choosing an hour or reading anything else', async () => {
      respond()
      const wrapper = mountPage(null, '2030-01-15')
      await flushPromises()
      expect(activeDay(wrapper)).toContain('15 de enero')
      expect(wrapper.get('.bk-day-title').text()).toContain('15 de enero')
      expect(wrapper.find('.bk-pase__when').exists()).toBe(false)
      expect(notice(wrapper).exists()).toBe(false)
      expect(availabilityMock).toHaveBeenCalledTimes(1)
    })

    it('says so when that day has no free hours, and drops the notice once a day is chosen', async () => {
      respond()
      const wrapper = mountPage(null, '2030-01-16')
      await flushPromises()
      expect(activeDay(wrapper)).toContain('14 de enero')
      expect(notice(wrapper).text()).toBe(
        'No hay horas libres el miércoles 16 de enero de 2030. Elige otro día.',
      )
      await days(wrapper)[1]!.trigger('click')
      expect(notice(wrapper).exists()).toBe(false)
      expect(activeDay(wrapper)).toContain('15 de enero')
    })

    it('names the professional of the link when it is them who have no hours that day', async () => {
      respond([ANA, BETO], slots.slice(0, 3))
      const wrapper = mountPage(ANA.id, '2030-01-15')
      await flushPromises()
      expect(notice(wrapper).text()).toContain('Ana Ruiz no tiene horas libres el martes 15')
      await chip(wrapper, 'Cualquiera').trigger('click')
      expect(notice(wrapper).exists()).toBe(false)
    })

    it.each(['mañana', '2030-02-30', '15/01/2030', ''])(
      'ignores %j, which is not a date, without a notice',
      async (value) => {
        respond()
        const wrapper = mountPage(null, value)
        await flushPromises()
        expect(activeDay(wrapper)).toContain('14 de enero')
        expect(notice(wrapper).exists()).toBe(false)
      },
    )

    it('keeps the hour already chosen over the day of the link', async () => {
      respond()
      rememberChosenStart('barberia', 'svc', '2030-01-14T14:00:00-05:00')
      const wrapper = mountPage(null, '2030-01-15')
      await flushPromises()
      expect(activeDay(wrapper)).toContain('14 de enero')
      expect(wrapper.find('.bk-pase__when').exists()).toBe(true)
    })

    it('scrolls only the day strip to reach a day that starts out of view', async () => {
      // jsdom no mide: la tira ve de 0 a 200 y el día activo cae en 500.
      const rect = vi
        .spyOn(HTMLElement.prototype, 'getBoundingClientRect')
        .mockImplementation(function (this: HTMLElement) {
          const strip = this.classList.contains('bk-days')
          const left = strip ? 0 : 500
          const width = strip ? 200 : 64
          return { left, right: left + width, width } as DOMRect
        })
      const scrollTo = vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
      try {
        respond()
        const wrapper = mountPage(null, '2030-01-15')
        await flushPromises()
        expect(wrapper.get('.bk-days').element.scrollLeft).toBe(432)
        expect(scrollTo).not.toHaveBeenCalled()
      } finally {
        rect.mockRestore()
        scrollTo.mockRestore()
      }
    })
  })

  describe('coming back from «Tus datos»', () => {
    const checkedHour = (w: VueWrapper) =>
      hours(w).find((h) => h.attributes('aria-checked') === 'true')

    it('remembers the chosen hour and brings it back marked, on its day, with the pase ready', async () => {
      respond()
      const first = mountPage('pro-ana')
      await flushPromises()
      await days(first)[1]!.trigger('click')
      await hours(first)[0]!.trigger('click')
      expect(chosenStartFor('barberia', 'svc')).toBe('2030-01-15T18:30:00-05:00')
      first.unmount()

      const back = mountPage('pro-ana')
      await flushPromises()
      expect(days(back)[1]!.attributes('aria-checked')).toBe('true')
      expect(checkedHour(back)?.attributes('aria-label')).toMatch(/6:30\s?p\.\s?m\./)
      expect(back.get('a.bk-cta').text()).toContain('Seguir con tus datos')
      expect(back.find('.bk-daytime__lost').exists()).toBe(false)
    })

    it('forgets an hour that is no longer free and says so without a dialog', async () => {
      rememberChosenStart('barberia', 'svc', '2030-01-14T14:00:00-05:00')
      respond(
        [ANA, BETO],
        slots.filter((s) => s.startsAt !== '2030-01-14T14:00:00-05:00'),
      )
      const wrapper = mountPage()
      await flushPromises()
      expect(checkedHour(wrapper)).toBeUndefined()
      expect(wrapper.find('a.bk-cta').exists()).toBe(false)
      const notice = wrapper.get('.bk-daytime__lost')
      expect(notice.attributes('role')).toBe('status')
      expect(notice.text()).toBe('La hora que habías elegido ya no está libre. Elige otra.')
      expect(wrapper.find('[role="dialog"], [role="alertdialog"]').exists()).toBe(false)
      expect(chosenStartFor('barberia', 'svc')).toBeNull()

      await hours(wrapper)[0]!.trigger('click')
      expect(wrapper.find('.bk-daytime__lost').exists()).toBe(false)
    })

    it('brings the recovered hour into view when the screen starts at the top, and leaves a visible one alone', async () => {
      const scrollTo = vi.fn()
      vi.stubGlobal('scrollTo', scrollTo)
      const realRect = HTMLElement.prototype.getBoundingClientRect
      let hourTop = 900
      HTMLElement.prototype.getBoundingClientRect = function (this: HTMLElement) {
        if (this.matches('.bk-min[aria-checked="true"]'))
          return { top: hourTop, bottom: hourTop + 44, height: 44 } as DOMRect
        return realRect.call(this)
      }
      try {
        rememberChosenStart('barberia', 'svc', '2030-01-14T14:00:00-05:00')
        markReturnFromDetails('barberia', 'svc')
        respond()
        const first = mountPage()
        await flushPromises()
        expect(scrollTo).toHaveBeenCalledTimes(1)
        expect(scrollTo.mock.calls[0]![0]).toMatchObject({ behavior: 'instant' })
        first.unmount()

        scrollTo.mockClear()
        hourTop = 200
        markReturnFromDetails('barberia', 'svc')
        mountPage()
        await flushPromises()
        expect(scrollTo).not.toHaveBeenCalled()
      } finally {
        HTMLElement.prototype.getBoundingClientRect = realRect
        vi.unstubAllGlobals()
      }
    })

    it('entering again from Servicios keeps the hour marked but starts at the top (E3)', async () => {
      const scrollTo = vi.fn()
      vi.stubGlobal('scrollTo', scrollTo)
      const realRect = HTMLElement.prototype.getBoundingClientRect
      HTMLElement.prototype.getBoundingClientRect = function (this: HTMLElement) {
        if (this.matches('.bk-min[aria-checked="true"]'))
          return { top: 900, bottom: 944, height: 44 } as DOMRect
        return realRect.call(this)
      }
      try {
        // Sin marca de vuelta: es una entrada hacia adelante.
        rememberChosenStart('barberia', 'svc', '2030-01-14T14:00:00-05:00')
        respond()
        const wrapper = mountPage()
        await flushPromises()
        expect(checkedHour(wrapper)).toBeDefined()
        expect(wrapper.get('a.bk-cta').text()).toContain('Seguir con tus datos')
        expect(scrollTo).not.toHaveBeenCalled()
      } finally {
        HTMLElement.prototype.getBoundingClientRect = realRect
        vi.unstubAllGlobals()
      }
    })

    it('brings the «no longer free» notice into view, since the old position leads nowhere', async () => {
      const scrollTo = vi.fn()
      vi.stubGlobal('scrollTo', scrollTo)
      const realRect = HTMLElement.prototype.getBoundingClientRect
      HTMLElement.prototype.getBoundingClientRect = function (this: HTMLElement) {
        if (this.matches('.bk-daytime__lost'))
          return { top: -420, bottom: -400, height: 20 } as DOMRect
        return realRect.call(this)
      }
      try {
        rememberChosenStart('barberia', 'svc', '2030-01-14T14:00:00-05:00')
        respond(
          [ANA, BETO],
          slots.filter((s) => s.startsAt !== '2030-01-14T14:00:00-05:00'),
        )
        mountPage()
        await flushPromises()
        expect(scrollTo).toHaveBeenCalledTimes(1)
        expect(scrollTo.mock.calls[0]![0]).toMatchObject({ behavior: 'instant' })
      } finally {
        HTMLElement.prototype.getBoundingClientRect = realRect
        vi.unstubAllGlobals()
      }
    })

    it('does not bring back an hour of another service', async () => {
      rememberChosenStart('barberia', 'otro', '2030-01-14T09:00:00-05:00')
      respond()
      const wrapper = mountPage()
      await flushPromises()
      expect(checkedHour(wrapper)).toBeUndefined()
      expect(wrapper.find('.bk-daytime__lost').exists()).toBe(false)
    })
  })

  describe('the phone pase while the step slides in (H9, #827)', () => {
    function mountInShell(desktop: boolean) {
      vi.stubGlobal('matchMedia', (query: string) => ({
        matches: desktop,
        media: query,
        addEventListener: () => {},
        removeEventListener: () => {},
      }))
      const dock = document.createElement('div')
      dock.className = 'bk-fixed-dock'
      document.body.append(dock)
      const wrapper = mount(PublicDayTimePage, {
        props: { slug: 'barberia', serviceId: 'svc', professionalId: null },
        attachTo: document.body,
        global: {
          provide: {
            [bookingChromeKey as symbol]: { completed: ref(false), fixedDock: '.bk-fixed-dock' },
          },
          stubs: { RouterLink: { props: ['to'], template: '<a href="#"><slot /></a>' } },
        },
      })
      return { wrapper, dock }
    }

    afterEach(() => {
      vi.unstubAllGlobals()
      document.querySelectorAll('.bk-fixed-dock').forEach((d) => d.remove())
    })

    it('lives outside the main that slides, from the skeleton to the content', async () => {
      respond()
      const { wrapper, dock } = mountInShell(false)
      await nextTick()
      await nextTick()
      // Ya con el esqueleto: el pase fijo no está dentro del `main` que se desliza.
      expect(wrapper.get('main').attributes('aria-busy')).toBe('true')
      expect(dock.querySelector('.bk-pase--skeleton')).not.toBeNull()
      expect(wrapper.get('main').element.querySelector('.bk-pase')).toBeNull()

      await flushPromises()
      const pase = dock.querySelector('aside.bk-pase')
      expect(pase?.getAttribute('aria-label')).toBe('Tu cita')
      expect(wrapper.get('main').element.querySelector('.bk-pase')).toBeNull()
      wrapper.unmount()
      // Se va con su pantalla.
      expect(dock.querySelector('.bk-pase')).toBeNull()
    })

    it('stays in its column on desktop, where it is sticky', async () => {
      respond()
      const { wrapper, dock } = mountInShell(true)
      await flushPromises()
      expect(wrapper.get('main').element.querySelector('aside.bk-pase')).not.toBeNull()
      expect(dock.childElementCount).toBe(0)
    })
  })
})
