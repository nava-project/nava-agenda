/**
 * SignupPage (issue #889, DEC-199): enlace vigente → formulario; enlace usado/vencido →
 * aviso único; validación en cliente sin llamar al API; correo repetido en su campo con el
 * enlace aún vigente; éxito con «Iniciar sesión» y la línea de Configuración › Enlace, sin
 * iniciar sesión sola. `signupApi` es un doble: el recorrido real vive en la prueba E2E.
 */
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import { axe } from 'vitest-axe'
import { resetToasts, toastState } from '@/shared/model/toastStore'

const checkMock = vi.hoisted(() => vi.fn())
const registerMock = vi.hoisted(() => vi.fn())
vi.mock('../../api/signupApi', () => ({
  checkSignupLink: checkMock,
  registerWithInvite: registerMock,
}))

const { default: SignupPage } = await import('../SignupPage.vue')

const axeOptions = {
  rules: {
    region: { enabled: false },
    'color-contrast': { enabled: false },
    'heading-order': { enabled: false },
  },
}
const TOKEN = 'a'.repeat(43)

async function mountPage() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/registro/:token', name: 'registro', component: { template: '<div />' } },
      { path: '/acceso', name: 'acceso', component: { template: '<div>acceso</div>' } },
    ],
  })
  await router.push({ name: 'registro', params: { token: TOKEN } })
  await router.isReady()
  const wrapper = mount(SignupPage, {
    props: { token: TOKEN },
    global: { plugins: [router] },
    attachTo: document.body,
  })
  await flushPromises()
  return { wrapper, router }
}

async function fillValid(wrapper: VueWrapper) {
  await wrapper.get('input[name="email"]').setValue('ana@ejemplo.test')
  await wrapper.get('input[name="phone"]').setValue('3001112233')
  await wrapper.get('input[name="fullName"]').setValue('Ana Pérez')
  await wrapper.get('input[name="password"]').setValue('una-clave-larga')
}

describe('SignupPage', () => {
  beforeEach(() => {
    checkMock.mockReset()
    registerMock.mockReset()
    resetToasts()
    document.body.innerHTML = ''
  })

  it('un enlace vencido, usado o inexistente muestra un único aviso y ningún formulario', async () => {
    checkMock.mockResolvedValue({ kind: 'gone' })
    const { wrapper } = await mountPage()
    expect(wrapper.get('h1').text()).toBe('Este enlace ya no está disponible')
    expect(wrapper.find('form').exists()).toBe(false)
    expect(await axe(wrapper.element as HTMLElement, axeOptions)).toHaveNoViolations()
  })

  it('con el enlace vigente muestra el formulario con los campos opcionales y los seis colores', async () => {
    checkMock.mockResolvedValue({ kind: 'valid' })
    const { wrapper } = await mountPage()
    expect(wrapper.get('h1').text()).toBe('Crea tu cuenta')
    for (const name of [
      'email',
      'phone',
      'fullName',
      'password',
      'businessName',
      'companyName',
      'logo',
    ]) {
      expect(wrapper.find(`input[name="${name}"]`).exists(), name).toBe(true)
    }
    expect(wrapper.findAll('input[name="brandAccent"]')).toHaveLength(6)
    expect(
      (wrapper.get('input[name="brandAccent"][value="brass"]').element as HTMLInputElement).checked,
    ).toBe(true)
    expect(await axe(wrapper.element as HTMLElement, axeOptions)).toHaveNoViolations()
  })

  it('un envío incompleto marca los campos y no llama al API', async () => {
    checkMock.mockResolvedValue({ kind: 'valid' })
    const { wrapper } = await mountPage()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(registerMock).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Escribe tu correo.')
    expect(wrapper.text()).toContain('Escribe tu nombre.')
    expect(wrapper.text()).toContain('Escribe tu número de teléfono.')
    expect(wrapper.text()).toContain('Escribe la contraseña nueva.')
  })

  it('envía el formulario con el teléfono en E.164 y el color elegido', async () => {
    checkMock.mockResolvedValue({ kind: 'valid' })
    registerMock.mockResolvedValue({ kind: 'created' })
    const { wrapper } = await mountPage()
    await fillValid(wrapper)
    await wrapper.get('input[name="brandAccent"][value="emerald"]').setValue(true)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(registerMock).toHaveBeenCalledTimes(1)
    const [token, sent] = registerMock.mock.calls[0]!
    expect(token).toBe(TOKEN)
    expect(sent).toMatchObject({
      email: 'ana@ejemplo.test',
      phone: '+573001112233',
      fullName: 'Ana Pérez',
      brandAccent: 'emerald',
      businessName: '',
      companyName: '',
      logo: null,
    })
  })

  it('al terminar muestra «Iniciar sesión» y la línea de Configuración › Enlace, sin iniciar sesión', async () => {
    checkMock.mockResolvedValue({ kind: 'valid' })
    registerMock.mockResolvedValue({ kind: 'created' })
    const { wrapper, router } = await mountPage()
    await fillValid(wrapper)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('h1').text()).toBe('Tu cuenta está lista')
    expect(wrapper.text()).toContain('Configuración › Enlace')
    expect(wrapper.find('input[name="password"]').exists()).toBe(false)
    expect(await axe(wrapper.element as HTMLElement, axeOptions)).toHaveNoViolations()
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.name).toBe('acceso')
  })

  it('un correo repetido se dice junto al campo y el formulario sigue disponible', async () => {
    checkMock.mockResolvedValue({ kind: 'valid' })
    registerMock.mockResolvedValue({ kind: 'email-taken' })
    const { wrapper } = await mountPage()
    await fillValid(wrapper)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('Ya existe una cuenta con ese correo')
    expect(wrapper.find('form').exists()).toBe(true)
    expect(wrapper.get('input[name="email"]').attributes('aria-invalid')).toBe('true')
  })

  it('si el enlace se agota entre la carga y el envío, muestra el aviso del enlace', async () => {
    checkMock.mockResolvedValue({ kind: 'valid' })
    registerMock.mockResolvedValue({ kind: 'gone' })
    const { wrapper } = await mountPage()
    await fillValid(wrapper)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('h1').text()).toBe('Este enlace ya no está disponible')
  })

  it.each([
    [
      { kind: 'validation-error', detail: 'la contraseña debe tener al menos 10 caracteres' },
      'la contraseña debe tener al menos 10 caracteres',
    ],
    [{ kind: 'rate-limited' }, 'Demasiados intentos'],
  ])('un rechazo del servidor se muestra en el formulario (%j)', async (outcome, text) => {
    checkMock.mockResolvedValue({ kind: 'valid' })
    registerMock.mockResolvedValue(outcome)
    const { wrapper } = await mountPage()
    await fillValid(wrapper)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain(text)
    expect(wrapper.find('form').exists()).toBe(true)
  })

  it('un fallo de red avisa con «Reintentar» y conserva lo escrito', async () => {
    checkMock.mockResolvedValue({ kind: 'valid' })
    registerMock.mockResolvedValue({ kind: 'network-error' })
    const { wrapper } = await mountPage()
    await fillValid(wrapper)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(toastState.items.some((t) => t.title === 'No pudimos conectar')).toBe(true)
    expect((wrapper.get('input[name="email"]').element as HTMLInputElement).value).toBe(
      'ana@ejemplo.test',
    )
  })

  it('si no puede comprobar el enlace ofrece reintentar', async () => {
    checkMock
      .mockResolvedValueOnce({ kind: 'rate-limited' })
      .mockResolvedValueOnce({ kind: 'valid' })
    const { wrapper } = await mountPage()
    expect(wrapper.get('h1').text()).toBe('No pudimos comprobar tu enlace')
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(wrapper.get('h1').text()).toBe('Crea tu cuenta')
  })
})
