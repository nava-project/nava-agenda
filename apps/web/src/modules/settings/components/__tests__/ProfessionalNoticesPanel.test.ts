/**
 * ProfessionalNoticesPanel y NoticeSettingsForm (DEC-198): los avisos por correo de quien atiende.
 */
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { axe } from 'vitest-axe'

const listMock = vi.hoisted(() => vi.fn())
const saveMock = vi.hoisted(() => vi.fn())
const templatesMock = vi.hoisted(() => vi.fn())
const saveTemplateMock = vi.hoisted(() => vi.fn())
const resetTemplateMock = vi.hoisted(() => vi.fn())
vi.mock('../../api/professionalNoticeApi', () => ({
  fetchProfessionalNotices: listMock,
  saveProfessionalNotice: saveMock,
  fetchNoticeTemplates: templatesMock,
  saveNoticeTemplate: saveTemplateMock,
  resetNoticeTemplate: resetTemplateMock,
}))

const { default: Panel } = await import('../ProfessionalNoticesPanel.vue')

function notice(id: string, name: string, email: string | null = null) {
  return {
    professionalId: id,
    professionalName: name,
    noticeEmail: email,
    notifyNew: true,
    notifyCancelled: true,
    notifyRescheduled: true,
    digestEnabled: true,
    digestTime: '07:00',
    leadEnabled: true,
    leadMinutes: 30,
  }
}

const template = {
  kind: 'new',
  subject: 'Nueva reserva: {cliente}',
  body: '{cliente} reservó {servicio} a las {hora}.',
  custom: false,
  defaultSubject: 'Nueva reserva: {cliente}',
  defaultBody: '{cliente} reservó {servicio} a las {hora}.',
  placeholders: ['cliente', 'servicio', 'hora'],
}

describe('ProfessionalNoticesPanel', () => {
  beforeEach(() => {
    for (const m of [listMock, saveMock, templatesMock, saveTemplateMock, resetTemplateMock])
      m.mockReset()
    templatesMock.mockResolvedValue({ kind: 'success', items: [template] })
    document.body.innerHTML = ''
  })

  it('con una sola persona muestra el formulario directo, con el correo de contacto ofrecido', async () => {
    listMock.mockResolvedValue({ kind: 'success', items: [notice('p1', 'Luis')] })
    const wrapper = mount(Panel, {
      props: { contactEmail: 'negocio@ejemplo.test' },
      attachTo: document.body,
    })
    await flushPromises()
    const input = wrapper.get<HTMLInputElement>('input[type="email"]')
    expect(input.element.value).toBe('negocio@ejemplo.test')
    expect(wrapper.text()).toContain('Resumen del día')
    expect(wrapper.text()).toContain('Textos de los avisos')
    expect(await axe(wrapper.element)).toHaveNoViolations()
  })

  it('no deja guardar con avisos activos y sin correo, y lo dice en el campo', async () => {
    listMock.mockResolvedValue({ kind: 'success', items: [notice('p1', 'Luis')] })
    const wrapper = mount(Panel, { attachTo: document.body })
    await flushPromises()
    await wrapper.get('input[type="email"]').setValue('')
    await wrapper.get('input[type="email"]').trigger('blur')
    await flushPromises()
    expect(wrapper.text()).toContain('Para recibir avisos por correo falta tu correo.')
    await wrapper.get('form').trigger('submit')
    expect(saveMock).not.toHaveBeenCalled()
  })

  it('guarda el correo y las preferencias de esa persona', async () => {
    listMock.mockResolvedValue({ kind: 'success', items: [notice('p1', 'Luis')] })
    saveMock.mockImplementation(async (_id: string, input: object) => ({
      kind: 'success',
      notice: { ...notice('p1', 'Luis'), ...input },
    }))
    const wrapper = mount(Panel, { attachTo: document.body })
    await flushPromises()
    await wrapper.get('input[type="email"]').setValue('luis@ejemplo.test')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(saveMock).toHaveBeenCalledWith(
      'p1',
      expect.objectContaining({
        noticeEmail: 'luis@ejemplo.test',
        digestTime: '07:00',
        leadMinutes: 30,
      }),
    )
    expect(wrapper.text()).toContain('Guardado.')
  })

  it('con varias personas lista a cada una con su estado y abre solo la elegida', async () => {
    listMock.mockResolvedValue({
      kind: 'success',
      items: [notice('p1', 'Luis', 'luis@ejemplo.test'), notice('p2', 'Ana')],
    })
    const wrapper = mount(Panel, { attachTo: document.body })
    await flushPromises()
    expect(wrapper.text()).toContain('Sin correo: no recibe avisos')
    expect(wrapper.findAll('form')).toHaveLength(0)
    await wrapper.findAll('button.notices__toggle')[1]!.trigger('click')
    expect(wrapper.findAll('form')).toHaveLength(1)
    expect(wrapper.get('form').text()).toContain('Ana')
  })

  it('un error al cargar ofrece reintentar', async () => {
    listMock.mockResolvedValueOnce({ kind: 'network-error' })
    const wrapper = mount(Panel, { attachTo: document.body })
    await flushPromises()
    expect(wrapper.text()).toContain('No pudimos conectar')
    listMock.mockResolvedValueOnce({ kind: 'success', items: [notice('p1', 'Luis')] })
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(wrapper.find('form').exists()).toBe(true)
  })

  it('un empleado (sin textos) ve sus avisos pero no el editor de textos', async () => {
    listMock.mockResolvedValue({ kind: 'success', items: [notice('p1', 'Luis')] })
    templatesMock.mockResolvedValue({ kind: 'forbidden' })
    const wrapper = mount(Panel, { attachTo: document.body })
    await flushPromises()
    expect(wrapper.text()).not.toContain('Textos de los avisos')
  })

  it('edita un texto con vista previa y lo restaura', async () => {
    listMock.mockResolvedValue({ kind: 'success', items: [notice('p1', 'Luis')] })
    saveTemplateMock.mockResolvedValue({
      kind: 'success',
      template: { ...template, subject: 'Reserva de {cliente}', custom: true },
    })
    resetTemplateMock.mockResolvedValue({ kind: 'success', template })
    const wrapper = mount(Panel, { attachTo: document.body })
    await flushPromises()
    await wrapper.get('button.templates__toggle').trigger('click')
    await wrapper.get('#template-new-subject').setValue('Reserva de {cliente}')
    expect(wrapper.text()).toContain('Reserva de Ana Pérez')
    const buttons = () => wrapper.findAll('.templates__actions button')
    await buttons()[0]!.trigger('click')
    await flushPromises()
    expect(saveTemplateMock).toHaveBeenCalledWith('new', 'Reserva de {cliente}', template.body)
    expect(wrapper.text()).toContain('Texto propio')
    await buttons()[1]!.trigger('click')
    await flushPromises()
    expect(resetTemplateMock).toHaveBeenCalledWith('new')
    expect(wrapper.text()).toContain('Texto original restaurado.')
  })
})
