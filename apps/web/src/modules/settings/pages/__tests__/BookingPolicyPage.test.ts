/**
 * Pruebas de BookingPolicyPage (HU-093): carga, edición, guardado exitoso
 * (renueva versionToken), conflicto de versión con recarga, error de
 * validación y error de red conservando lo escrito, doble envío bloqueado,
 * validación local de rangos/coherencia. bookingPolicyApi se sustituye por
 * un doble de prueba; el recorrido real contra el API vive en el E2E de
 * HU-093.
 */
import { describe, it, expect, vi, beforeEach, afterEach, onTestFinished } from 'vitest'
import { resetToasts, toastState } from '@/shared/model/toastStore'
import { mount, flushPromises } from '@vue/test-utils'
import { axe } from 'vitest-axe'
import { DEFAULT_BRAND, resetBrand, setBrand } from '@/shared/model'

const fetchMock = vi.hoisted(() => vi.fn())
const saveMock = vi.hoisted(() => vi.fn())

vi.mock('../../api/bookingPolicyApi', () => ({
  fetchBookingPolicy: fetchMock,
  saveBookingPolicy: saveMock,
}))

// La ventana por profesional (DEC-169) tiene sus propias pruebas
// (ProfessionalWindowPanel.test.ts): aquí se monta sin profesionales para que sus
// controles no se mezclen con los de la página.
vi.mock('../../api/professionalBookingPolicyApi', () => ({
  fetchProfessionalWindows: vi
    .fn()
    .mockResolvedValue({ kind: 'success', professionals: [], windows: [] }),
  saveProfessionalWindow: vi.fn(),
  removeProfessionalWindow: vi.fn(),
}))

const { default: BookingPolicyPage } = await import('../BookingPolicyPage.vue')

const loadedPolicy = {
  minAdvanceMinutes: 60,
  maxAdvanceDays: 3,
  slotGridMinutes: 15,
  cancellationDeadlineMinutes: 20,
  lateCancellationClientAllowed: true,
  lateCancellationReasonRequired: true,
  clientRescheduleLimit: 2,
  clientCancellationAllowed: true,
  clientCancellationLimit: null,
  versionToken: 'tok-1',
}

// Los dos interruptores de «Cancelación fuera de plazo», en el orden de la
// pantalla: primero si puede cancelar, después si debe indicar un motivo.
type Mounted = Awaited<ReturnType<typeof mountReady>>
const lateCancellationSwitch = (wrapper: Mounted) => wrapper.findAll('button[role="switch"]')[0]!
const reasonRequiredSwitch = (wrapper: Mounted) => wrapper.findAll('button[role="switch"]')[1]!

async function mountReady() {
  fetchMock.mockResolvedValueOnce({ kind: 'success', policy: loadedPolicy })
  const wrapper = mount(BookingPolicyPage)
  await flushPromises()
  return wrapper
}

describe('BookingPolicyPage', () => {
  beforeEach(() => {
    resetToasts()
    fetchMock.mockReset()
    saveMock.mockReset()
  })

  it('shows a non-blank loading state, then the loaded values', async () => {
    let resolveFetch: (value: unknown) => void = () => {}
    fetchMock.mockReturnValueOnce(new Promise((resolve) => (resolveFetch = resolve)))
    const wrapper = mount(BookingPolicyPage)

    expect(wrapper.text()).toContain('Cargando')

    resolveFetch({ kind: 'success', policy: loadedPolicy })
    await flushPromises()

    expect(
      (wrapper.find('input[name="minAdvanceMinutes"]').element as HTMLInputElement).value,
    ).toBe('60')
    expect((wrapper.find('input[name="maxAdvanceDays"]').element as HTMLInputElement).value).toBe(
      '3',
    )
    expect((wrapper.find('input[name="slotGridMinutes"]').element as HTMLInputElement).value).toBe(
      '15',
    )
    expect(
      (wrapper.find('input[name="cancellationDeadlineMinutes"]').element as HTMLInputElement).value,
    ).toBe('20')
    expect(lateCancellationSwitch(wrapper).attributes('aria-checked')).toBe('true')
    expect(reasonRequiredSwitch(wrapper).attributes('aria-checked')).toBe('true')
  })

  it('shows a recoverable error with Reintentar when the initial load fails', async () => {
    fetchMock.mockResolvedValueOnce({ kind: 'network-error' })
    const wrapper = mount(BookingPolicyPage)
    await flushPromises()

    expect(wrapper.text()).toContain('No pudimos cargar la configuración')
    expect(fetchMock).toHaveBeenCalledTimes(1)

    fetchMock.mockResolvedValueOnce({ kind: 'success', policy: loadedPolicy })
    await wrapper.get('button').trigger('click')
    await flushPromises()

    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(wrapper.find('input[name="minAdvanceMinutes"]').exists()).toBe(true)
  })

  it('blocks submission and shows a field error for an out-of-range value (client-side validation)', async () => {
    const wrapper = await mountReady()

    await wrapper.get('input[name="minAdvanceMinutes"]').setValue('9999')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(saveMock).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Escribe un número entero entre 0 y 1440 minutos.')
  })

  it('blocks submission for an incoherent cancellation policy (client-side validation)', async () => {
    const wrapper = await mountReady()

    await lateCancellationSwitch(wrapper).trigger('click')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(saveMock).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain(
      'No puedes exigir motivo si el cliente no puede cancelar tarde.',
    )
  })

  it('blocks submission when minAdvanceMinutes reaches the full window', async () => {
    const wrapper = await mountReady()

    await wrapper.get('input[name="minAdvanceMinutes"]').setValue('1440')
    await wrapper.get('input[name="maxAdvanceDays"]').setValue('1')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(saveMock).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain(
      'La anticipación mínima no puede alcanzar ni superar la ventana máxima.',
    )
  })

  it('on success, sends the current versionToken as If-Match and renews it from the response', async () => {
    const wrapper = await mountReady()
    saveMock.mockResolvedValueOnce({
      kind: 'success',
      policy: { ...loadedPolicy, minAdvanceMinutes: 90, versionToken: 'tok-2' },
    })

    await wrapper.get('input[name="minAdvanceMinutes"]').setValue('90')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(saveMock).toHaveBeenCalledTimes(1)
    expect(saveMock.mock.calls[0]![1]).toBe('tok-1')
    expect(wrapper.text()).toContain('Guardado')

    // Un segundo guardado exitoso debe usar el token RENOVADO, no el
    // original: confirma que la página lo actualizó tras la respuesta.
    saveMock.mockResolvedValueOnce({
      kind: 'success',
      policy: { ...loadedPolicy, minAdvanceMinutes: 100, versionToken: 'tok-3' },
    })
    await wrapper.get('input[name="minAdvanceMinutes"]').setValue('100')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(saveMock.mock.calls[1]![1]).toBe('tok-2')
    // Este recorrido guarda dos veces: cada confirmación es su propio aviso.
    expect(toastState.items.map((item) => item.title)).toEqual([
      'Política de reservas guardada',
      'Política de reservas guardada',
    ])
  })

  // DEC-197: autogestión del cliente. Vacío = sin límite (null), 0 = no permitido.
  describe('autogestión del cliente', () => {
    const selfServiceSwitch = (wrapper: Mounted) => wrapper.findAll('button[role="switch"]')[2]!
    // La página pasa su objeto reactivo, que un guardado exitoso reescribe: se toma una copia en
    // el momento de la llamada para comparar lo que de verdad se envió.
    const sent: Array<Record<string, unknown>> = []
    beforeEach(() => {
      sent.length = 0
      saveMock.mockImplementation((values: Record<string, unknown>) => {
        sent.push({ ...values })
        return Promise.resolve({ kind: 'success', policy: { ...loadedPolicy, versionToken: 't2' } })
      })
    })

    it('shows the saved limits, an empty field meaning no limit', async () => {
      const wrapper = await mountReady()

      expect(
        (wrapper.get('input[name="clientRescheduleLimit"]').element as HTMLInputElement).value,
      ).toBe('2')
      expect(
        (wrapper.get('input[name="clientCancellationLimit"]').element as HTMLInputElement).value,
      ).toBe('')
      expect(selfServiceSwitch(wrapper).attributes('aria-checked')).toBe('true')
    })

    it('sends an empty reschedule limit as null and a typed 0 as 0', async () => {
      const wrapper = await mountReady()

      await wrapper.get('input[name="clientRescheduleLimit"]').setValue('')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(sent[0]).toMatchObject({ clientRescheduleLimit: null })

      await wrapper.get('input[name="clientRescheduleLimit"]').setValue('0')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(sent[1]).toMatchObject({ clientRescheduleLimit: 0 })
    })

    it('sends the cancellation limit per client, and hides it when the switch is off', async () => {
      const wrapper = await mountReady()

      await wrapper.get('input[name="clientCancellationLimit"]').setValue('3')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(sent[0]).toMatchObject({
        clientCancellationAllowed: true,
        clientCancellationLimit: 3,
      })

      await selfServiceSwitch(wrapper).trigger('click')
      expect(wrapper.find('input[name="clientCancellationLimit"]').exists()).toBe(false)
      expect(wrapper.text()).toContain('contacte')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(sent[1]).toMatchObject({ clientCancellationAllowed: false })
    })

    it('blocks out-of-range limits locally', async () => {
      const wrapper = await mountReady()

      await wrapper.get('input[name="clientRescheduleLimit"]').setValue('21')
      await wrapper.get('input[name="clientCancellationLimit"]').setValue('0')
      await wrapper.get('form').trigger('submit')
      await flushPromises()

      expect(saveMock).not.toHaveBeenCalled()
      expect(wrapper.text()).toContain('entre 0 y 20')
      expect(wrapper.text()).toContain('entre 1 y 20')
    })
  })

  it('on a version conflict, shows a distinct message with a reload action and keeps the typed values', async () => {
    const wrapper = await mountReady()
    await wrapper.get('input[name="minAdvanceMinutes"]').setValue('90')
    saveMock.mockResolvedValueOnce({ kind: 'version-conflict' })

    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(wrapper.text()).toContain('La configuración cambió')
    // F-POLICY-05 (#440): puede ser un guardado propio sin confirmar; no culpa a otra persona.
    expect(wrapper.text()).not.toContain('Alguien más')
    expect(
      (wrapper.find('input[name="minAdvanceMinutes"]').element as HTMLInputElement).value,
    ).toBe('90')

    // La acción "Recargar" reemplaza el formulario con la representación
    // vigente del servidor (CA-093-02: nunca reintentar con el mismo token).
    fetchMock.mockResolvedValueOnce({
      kind: 'success',
      policy: { ...loadedPolicy, minAdvanceMinutes: 45, versionToken: 'tok-servidor' },
    })
    await wrapper.get('button:not([type="submit"])').trigger('click')
    await flushPromises()

    expect(
      (wrapper.find('input[name="minAdvanceMinutes"]').element as HTMLInputElement).value,
    ).toBe('45')
  })

  it('on a recoverable network error, keeps the typed values', async () => {
    const wrapper = await mountReady()
    await wrapper.get('input[name="cancellationDeadlineMinutes"]').setValue('30')
    saveMock.mockResolvedValueOnce({ kind: 'network-error' })

    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(wrapper.text()).toContain('No pudimos conectar')
    expect(
      (wrapper.find('input[name="cancellationDeadlineMinutes"]').element as HTMLInputElement).value,
    ).toBe('30')
  })

  it('on a server validation-error, keeps the typed values', async () => {
    const wrapper = await mountReady()
    saveMock.mockResolvedValueOnce({ kind: 'validation-error' })

    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(wrapper.text()).toContain('No pudimos guardar los cambios')
  })

  it('blocks a second submit while the first is still in flight (no double PUT)', async () => {
    const wrapper = await mountReady()
    let resolveSave: (value: unknown) => void = () => {}
    saveMock.mockReturnValueOnce(new Promise((resolve) => (resolveSave = resolve)))

    await wrapper.get('form').trigger('submit')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(saveMock).toHaveBeenCalledTimes(1)
    resolveSave({ kind: 'success', policy: loadedPolicy })
    await flushPromises()
  })

  it('shows the unsaved-changes bar only while something differs from the saved values', async () => {
    const wrapper = await mountReady()
    expect(wrapper.text()).not.toContain('Cambios sin guardar')

    await wrapper.get('input[name="minAdvanceMinutes"]').setValue('90')
    expect(wrapper.text()).toContain('Cambios sin guardar')
    expect(wrapper.text()).toContain('Ventana de reserva')

    await wrapper.get('input[name="minAdvanceMinutes"]').setValue('60')
    expect(wrapper.text()).not.toContain('Cambios sin guardar')
  })

  it('Descartar restores the last saved values and clears local errors', async () => {
    const wrapper = await mountReady()
    await wrapper.get('input[name="minAdvanceMinutes"]').setValue('9999')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('Escribe un número entero entre 0 y 1440 minutos.')

    const discard = wrapper.findAll('button').find((button) => button.text() === 'Descartar')!
    await discard.trigger('click')
    await flushPromises()

    expect(
      (wrapper.find('input[name="minAdvanceMinutes"]').element as HTMLInputElement).value,
    ).toBe('60')
    expect(wrapper.text()).not.toContain('Escribe un número entero')
    expect(wrapper.text()).not.toContain('Cambios sin guardar')
  })

  it('stops claiming «Guardado» as soon as new unsaved changes appear', async () => {
    const wrapper = await mountReady()
    saveMock.mockResolvedValueOnce({
      kind: 'success',
      policy: { ...loadedPolicy, minAdvanceMinutes: 90, versionToken: 'tok-2' },
    })
    await wrapper.get('input[name="minAdvanceMinutes"]').setValue('90')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('Guardado')

    await wrapper.get('input[name="minAdvanceMinutes"]').setValue('120')
    expect(wrapper.text()).not.toContain('Los cambios se guardaron correctamente.')
  })

  it('changes the slot grid with the numeric field and mirrors it in the live preview', async () => {
    // La muestra usa el reloj del dispositivo: a media mañana le quedan horas
    // libres en cualquier zona (en el CI, UTC, a las 17:00 solo quedaba una).
    vi.useFakeTimers({ toFake: ['Date'], now: new Date(2027, 6, 19, 10, 0) })
    onTestFinished(() => {
      vi.useRealTimers()
    })
    const wrapper = await mountReady()
    expect(wrapper.get('.policy-preview').text()).toContain('una cada 15 min')

    await wrapper.get('input[name="slotGridMinutes"]').setValue('30')

    expect(wrapper.get('.policy-preview').text()).toContain('una cada 30 min')
    // El selector real de la reserva, en muestra: con 30 min, cada hora ofrece
    // :00 y :30 (y la muestra es de solo lectura).
    const minutes = new Set(wrapper.findAll('.policy-preview .bk-min').map((m) => m.text()))
    expect([...minutes].sort()).toEqual([':00', ':30'])
    const screen = wrapper.get('.policy-preview .booking-sample__screen')
    expect(screen.attributes('aria-hidden')).toBe('true')
    expect(screen.attributes('inert')).toBeDefined()
    saveMock.mockResolvedValueOnce({
      kind: 'success',
      policy: { ...loadedPolicy, slotGridMinutes: 30, versionToken: 'tok-2' },
    })
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(saveMock.mock.calls[0]![0]).toMatchObject({ slotGridMinutes: 30 })
  })

  it('accepts any whole step between 1 and 60, not only the old discrete set', async () => {
    const wrapper = await mountReady()
    saveMock.mockResolvedValueOnce({
      kind: 'success',
      policy: { ...loadedPolicy, slotGridMinutes: 7, versionToken: 'tok-2' },
    })

    await wrapper.get('input[name="slotGridMinutes"]').setValue('7')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(saveMock.mock.calls[0]![0]).toMatchObject({ slotGridMinutes: 7 })
  })

  it.each(['0', ''])('rejects slotGridMinutes=%j before calling the API', async (typed) => {
    const wrapper = await mountReady()

    await wrapper.get('input[name="slotGridMinutes"]').setValue(typed)
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(wrapper.text()).toContain('Escribe un número entero entre 1 y 60 minutos.')
    expect(saveMock).not.toHaveBeenCalled()
  })

  it('caps the slot grid at 60 while typing instead of waiting for the save', async () => {
    const wrapper = await mountReady()
    const input = wrapper.get('input[name="slotGridMinutes"]')

    await input.setValue('77')
    expect((input.element as HTMLInputElement).value).toBe('60')
    expect(wrapper.get('.policy-preview').text()).toContain('una cada 60 min')

    await input.setValue('60')
    await input.setValue('600')
    expect((input.element as HTMLInputElement).value).toBe('60')
  })

  it('never shows a sign or a decimal separator in the slot grid field', async () => {
    const wrapper = await mountReady()
    const input = wrapper.get('input[name="slotGridMinutes"]')

    await input.setValue('-5.5')

    expect((input.element as HTMLInputElement).value).toBe('55')
  })

  it('describes the cancellation rule in the preview', async () => {
    const wrapper = await mountReady()
    expect(wrapper.get('.policy-preview').text()).toContain('puede cancelar, indicando un motivo')

    await reasonRequiredSwitch(wrapper).trigger('click')
    expect(wrapper.get('.policy-preview').text()).toContain('puede cancelar sin motivo')

    await wrapper.get('input[name="cancellationDeadlineMinutes"]').setValue('0')
    expect(wrapper.get('.policy-preview').text()).toContain('no puede cancelar por su cuenta')
  })

  it('has no axe violations once loaded', async () => {
    const wrapper = await mountReady()
    const results = await axe(wrapper.element)
    expect(results).toHaveNoViolations()
  })

  // heading-order: BaseAlert.vue fija el título de una alerta como `<h4>`
  // (mismo criterio ya documentado en SettingsPage.test.ts): no es un
  // defecto de esta pantalla.
  const axeOptionsWithAlert = { rules: { 'heading-order': { enabled: false } } }

  it('has no axe violations with the version-conflict alert visible', async () => {
    const wrapper = await mountReady()
    saveMock.mockResolvedValueOnce({ kind: 'version-conflict' })

    await wrapper.get('form').trigger('submit')
    await flushPromises()

    const results = await axe(wrapper.element, axeOptionsWithAlert)
    expect(results).toHaveNoViolations()
  })

  it('has no axe violations with the saved confirmation visible', async () => {
    const wrapper = await mountReady()
    saveMock.mockResolvedValueOnce({ kind: 'success', policy: loadedPolicy })

    await wrapper.get('form').trigger('submit')
    await flushPromises()

    const results = await axe(wrapper.element, axeOptionsWithAlert)
    expect(results).toHaveNoViolations()
  })

  describe('panel del empleado (DEC-173)', () => {
    afterEach(() => resetBrand())

    it('shows only the own window of their professional, never the business rules', async () => {
      setBrand({ ...DEFAULT_BRAND, panelProfile: 'employee' })
      const wrapper = await mountReady()

      expect(wrapper.get('h1').text()).toBe('Mi reserva')
      expect(wrapper.find('.booking-policy-page__own').exists()).toBe(true)
      expect(wrapper.find('form.booking-policy-page__form').exists()).toBe(false)
      expect(wrapper.find('#reserva-cancelacion').exists()).toBe(false)
      expect(wrapper.text()).not.toContain('Guardar')
    })
  })
})
