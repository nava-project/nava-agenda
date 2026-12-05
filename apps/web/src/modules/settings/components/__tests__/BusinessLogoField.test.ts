import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const uploadMock = vi.hoisted(() => vi.fn())
const removeMock = vi.hoisted(() => vi.fn())
const prepareMock = vi.hoisted(() => vi.fn())
vi.mock('../../api/logoApi', () => ({
  uploadBusinessLogo: uploadMock,
  removeBusinessLogo: removeMock,
}))
vi.mock('@/shared/model/prepareLogo', async (original) => ({
  ...(await original<typeof import('@/shared/model/prepareLogo')>()),
  prepareLogo: prepareMock,
}))

const { default: BusinessLogoField } = await import('../BusinessLogoField.vue')

function mountField(logoUpdatedAt: string | null = null) {
  return mount(BusinessLogoField, { props: { logoUpdatedAt, businessName: 'Vibras' } })
}
async function pick(wrapper: ReturnType<typeof mountField>) {
  const input = wrapper.get('[data-testid="logo-input"]')
  const file = new File(['x'], 'logo.png', { type: 'image/png' })
  Object.defineProperty(input.element, 'files', { value: [file], configurable: true })
  await input.trigger('change')
  await flushPromises()
}

describe('BusinessLogoField', () => {
  beforeEach(() => {
    uploadMock.mockReset()
    removeMock.mockReset()
    prepareMock.mockReset()
    URL.revokeObjectURL = vi.fn()
  })

  it('without a logo offers «Elegir logo», shows the monogram and no remove button', () => {
    const wrapper = mountField()
    expect(wrapper.text()).toContain('Elegir logo')
    expect(wrapper.text()).not.toContain('Quitar logo')
    expect(wrapper.get('.logo-field__monogram').text()).toBe('V')
  })

  it('uploads the prepared logo at once, announces it and emits the new version', async () => {
    prepareMock.mockResolvedValue({
      kind: 'ready',
      blob: new Blob(['x'], { type: 'image/png' }),
      previewUrl: 'blob:preview',
    })
    uploadMock.mockResolvedValue({ kind: 'success', logoUpdatedAt: '2026-12-04T15:00:00Z' })
    const wrapper = mountField()

    await pick(wrapper)

    expect(uploadMock).toHaveBeenCalledOnce()
    expect(wrapper.emitted('update:logoUpdatedAt')).toEqual([['2026-12-04T15:00:00Z']])
    expect(wrapper.get('[role="status"]').text()).toContain('Logo guardado')
  })

  it.each([
    ['unsupported-type', 'PNG, JPG o WebP'],
    ['too-small', '32 × 32'],
  ])('explains a %s failure without calling the server', async (reason, text) => {
    prepareMock.mockResolvedValue({ kind: 'error', reason })
    const wrapper = mountField()

    await pick(wrapper)

    expect(uploadMock).not.toHaveBeenCalled()
    expect(wrapper.get('[role="status"]').text()).toContain(text)
    expect(wrapper.emitted('update:logoUpdatedAt')).toBeUndefined()
  })

  it('keeps the current logo and reports it when the server rejects the image', async () => {
    prepareMock.mockResolvedValue({
      kind: 'ready',
      blob: new Blob(['x'], { type: 'image/png' }),
      previewUrl: 'blob:p',
    })
    uploadMock.mockResolvedValue({ kind: 'validation-error' })
    const wrapper = mountField('2026-12-01T00:00:00Z')

    await pick(wrapper)

    expect(wrapper.emitted('update:logoUpdatedAt')).toBeUndefined()
    expect(wrapper.get('[role="status"]').text()).toContain('no aceptó')
    expect(wrapper.get('img').attributes('src')).toContain('v=2026-12-01')
  })

  it('removes the logo at once and emits null', async () => {
    removeMock.mockResolvedValue({ kind: 'success' })
    const wrapper = mountField('2026-12-01T00:00:00Z')

    const remove = wrapper.findAll('button').find((b) => b.text() === 'Quitar logo')!
    await remove.trigger('click')
    await flushPromises()

    expect(removeMock).toHaveBeenCalledOnce()
    expect(wrapper.emitted('update:logoUpdatedAt')).toEqual([[null]])
    expect(wrapper.get('[role="status"]').text()).toContain('Logo quitado')
  })
})
