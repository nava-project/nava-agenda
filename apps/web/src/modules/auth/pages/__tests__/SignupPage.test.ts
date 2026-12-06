/**
 * SignupPage (issues #889 y #893, DEC-199 y DEC-201): enlace vigente → formulario adaptado al tipo
 * de cuenta; enlace usado/vencido → aviso único; validación en cliente (con la confirmación de
 * contraseña en vivo) sin llamar al API; «Enviar código» → pantalla del código → solo al
 * verificarlo se crea la cuenta; código incorrecto, vencido y agotado sin salir del paso;
 * «Cambiar el correo» sin perder lo escrito; reenvío con cuenta regresiva; éxito sin iniciar sesión.
 * `signupApi` es un doble: el recorrido real vive en la prueba E2E.
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import { axe } from 'vitest-axe'
import { resetToasts, toastState } from '@/shared/model/toastStore'

const checkMock = vi.hoisted(() => vi.fn())
const codeMock = vi.hoisted(() => vi.fn())
const registerMock = vi.hoisted(() => vi.fn())
vi.mock('../../api/signupApi', () => ({
  checkSignupLink: checkMock,
  requestSignupCode: codeMock,
  registerWithInvite: registerMock,
}))

const { default: SignupPage } = await import('../SignupPage.vue')
const { default: OtpInput } = await import('@/shared/ui/OtpInput.vue')

const axeOptions = {
  rules: {
    region: { enabled: false },
    'color-contrast': { enabled: false },
    'heading-order': { enabled: false },
  },
}
const TOKEN = 'a'.repeat(43)
const EMPRESA = { kind: 'valid', accountType: 'empresa', channels: ['email'] }
const SENT = { kind: 'sent', expiresInSeconds: 600, resendInSeconds: 60 }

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

async function fillValid(wrapper: VueWrapper, confirmation = 'una-clave-larga') {
  await wrapper.get('input[name="email"]').setValue('ana@ejemplo.test')
  await wrapper.get('input[name="phone"]').setValue('3001112233')
  await wrapper.get('input[name="fullName"]').setValue('Ana Pérez')
  await wrapper.get('input[name="password"]').setValue('una-clave-larga')
  await wrapper.get('input[name="passwordConfirmation"]').setValue(confirmation)
}

async function toCodeStep(wrapper: VueWrapper) {
  codeMock.mockResolvedValue(SENT)
  await fillValid(wrapper)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
}

async function typeCode(wrapper: VueWrapper, value: string) {
  wrapper.findComponent(OtpInput).vm.$emit('update:modelValue', value)
  await flushPromises()
}

describe('SignupPage', () => {
  beforeEach(() => {
    checkMock.mockReset()
    codeMock.mockReset()
    registerMock.mockReset()
    resetToasts()
    document.body.innerHTML = ''
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('un enlace vencido, usado o inexistente muestra un único aviso y ningún formulario', async () => {
    checkMock.mockResolvedValue({ kind: 'gone' })
    const { wrapper } = await mountPage()
    expect(wrapper.get('h1').text()).toBe('Este enlace ya no está disponible')
    expect(wrapper.find('form').exists()).toBe(false)
    expect(await axe(wrapper.element as HTMLElement, axeOptions)).toHaveNoViolations()
  })

  it('con el enlace vigente muestra el formulario nuevo: confirmación, barra, sin «Empresa» y los seis colores', async () => {
    checkMock.mockResolvedValue(EMPRESA)
    const { wrapper } = await mountPage()
    expect(wrapper.get('h1').text()).toBe('Crea tu cuenta')
    for (const name of [
      'email',
      'phone',
      'fullName',
      'password',
      'passwordConfirmation',
      'businessName',
      'logo',
    ]) {
      expect(wrapper.find(`input[name="${name}"]`).exists(), name).toBe(true)
    }
    expect(wrapper.find('input[name="companyName"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('Empresa')
    expect(wrapper.text()).toContain('Confirmar contraseña')
    expect(wrapper.find('.strength').exists()).toBe(true)
    expect(wrapper.findAll('input[name="brandAccent"]')).toHaveLength(6)
    expect(
      (wrapper.get('input[name="brandAccent"][value="brass"]').element as HTMLInputElement).checked,
    ).toBe(true)
    expect(wrapper.get('button[type="submit"]').text()).toBe('Enviar código')
    expect(await axe(wrapper.element as HTMLElement, axeOptions)).toHaveNoViolations()
  })

  it('con una invitación de independiente la pantalla adapta sus textos', async () => {
    checkMock.mockResolvedValue({
      kind: 'valid',
      accountType: 'independiente',
      channels: ['email'],
    })
    const { wrapper } = await mountPage()
    expect(wrapper.text()).toContain('trabajar por tu cuenta')
    expect(wrapper.text()).toContain('Tu marca (opcional)')
    expect(wrapper.text()).toContain('Nombre con el que te encuentran')
    expect(wrapper.text()).not.toContain('a tu equipo')
  })

  it('con una invitación de empresa los textos hablan del equipo', async () => {
    checkMock.mockResolvedValue(EMPRESA)
    const { wrapper } = await mountPage()
    expect(wrapper.text()).toContain('a tu equipo')
    expect(wrapper.text()).toContain('Tu negocio (opcional)')
  })

  it('un envío incompleto marca los campos y no pide el código', async () => {
    checkMock.mockResolvedValue(EMPRESA)
    const { wrapper } = await mountPage()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(codeMock).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Escribe tu correo.')
    expect(wrapper.text()).toContain('Escribe tu nombre.')
    expect(wrapper.text()).toContain('Escribe tu número de teléfono.')
    expect(wrapper.text()).toContain('Escribe la contraseña nueva.')
    expect(wrapper.text()).toContain('Confirma tu contraseña.')
  })

  it('la confirmación avisa EN VIVO si no coincide y deja de avisar al corregirla', async () => {
    checkMock.mockResolvedValue(EMPRESA)
    const { wrapper } = await mountPage()
    await wrapper.get('input[name="password"]').setValue('una-clave-larga')
    await wrapper.get('input[name="passwordConfirmation"]').setValue('una-clave-larg')
    expect(wrapper.text()).toContain('Las contraseñas no coinciden.')
    expect(wrapper.get('input[name="passwordConfirmation"]').attributes('aria-invalid')).toBe(
      'true',
    )
    await wrapper.get('input[name="passwordConfirmation"]').setValue('una-clave-larga')
    expect(wrapper.text()).not.toContain('Las contraseñas no coinciden.')
    // Cambiar la contraseña después también vuelve a comparar.
    await wrapper.get('input[name="password"]').setValue('otra-clave-larga')
    expect(wrapper.text()).toContain('Las contraseñas no coinciden.')
  })

  it('al enviar con contraseñas distintas no pide el código y enfoca el campo', async () => {
    checkMock.mockResolvedValue(EMPRESA)
    const { wrapper } = await mountPage()
    await fillValid(wrapper, 'otra-clave-larga')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(codeMock).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Las contraseñas no coinciden.')
  })

  it('la barra de seguridad sube con la contraseña y lo dice con palabras', async () => {
    checkMock.mockResolvedValue(EMPRESA)
    const { wrapper } = await mountPage()
    const input = wrapper.get('input[name="password"]')
    for (const [password, segments, label] of [
      ['corta', 1, 'Débil'],
      ['limonadas7', 2, 'Aceptable'],
      ['jirafa-azul42', 3, 'Buena'],
      ['tres tigres tristes comen trigo', 4, 'Fuerte'],
    ] as const) {
      await input.setValue(password)
      expect(wrapper.findAll('.strength__segment--on'), password).toHaveLength(segments)
      expect(wrapper.get('.strength').text()).toContain(`Seguridad: ${label}`)
    }
  })

  it('«Enviar código» pide el código con el teléfono en E.164 y pasa a la pantalla del código sin crear nada', async () => {
    checkMock.mockResolvedValue(EMPRESA)
    const { wrapper } = await mountPage()
    await wrapper.get('input[name="brandAccent"][value="emerald"]').setValue(true)
    await toCodeStep(wrapper)
    expect(codeMock).toHaveBeenCalledTimes(1)
    const [token, sent] = codeMock.mock.calls[0]!
    expect(token).toBe(TOKEN)
    expect(sent).toMatchObject({
      email: 'ana@ejemplo.test',
      phone: '+573001112233',
      fullName: 'Ana Pérez',
      passwordConfirmation: 'una-clave-larga',
      brandAccent: 'emerald',
      businessName: '',
      channel: 'email',
      logo: null,
    })
    expect(sent).not.toHaveProperty('companyName')
    expect(registerMock).not.toHaveBeenCalled()
    expect(wrapper.get('h1').text()).toBe('Confirma tu correo')
    expect(wrapper.text()).toContain('ana@ejemplo.test')
    expect(wrapper.text()).toContain('Vale 10 minutos')
    expect(await axe(wrapper.element as HTMLElement, axeOptions)).toHaveNoViolations()
  })

  it('solo ofrece WhatsApp si el enlace lo permite, y lo elegido viaja al servidor', async () => {
    checkMock.mockResolvedValue({
      kind: 'valid',
      accountType: 'empresa',
      channels: ['email', 'whatsapp'],
    })
    const { wrapper } = await mountPage()
    expect(wrapper.findAll('input[name="channel"]')).toHaveLength(2)
    expect(
      (wrapper.get('input[name="channel"][value="email"]').element as HTMLInputElement).checked,
    ).toBe(true)
    await wrapper.get('input[name="channel"][value="whatsapp"]').setValue(true)
    await toCodeStep(wrapper)
    expect(codeMock.mock.calls[0]![1]).toMatchObject({ channel: 'whatsapp' })
    expect(wrapper.get('h1').text()).toBe('Confirma tu número')
    expect(wrapper.text()).toContain('por WhatsApp')
    expect(wrapper.text()).toContain('+57 300 111 2233')
  })

  it('sin WhatsApp no hay selector de canal y se explica que el código llega al correo', async () => {
    checkMock.mockResolvedValue(EMPRESA)
    const { wrapper } = await mountPage()
    expect(wrapper.find('input[name="channel"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('Te enviaremos un código de 6 dígitos a tu correo')
  })

  it('con el código correcto crea la cuenta y muestra «Iniciar sesión», sin iniciar sesión sola', async () => {
    checkMock.mockResolvedValue(EMPRESA)
    registerMock.mockResolvedValue({ kind: 'created' })
    const { wrapper, router } = await mountPage()
    await toCodeStep(wrapper)
    await typeCode(wrapper, '482913')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(registerMock).toHaveBeenCalledTimes(1)
    const [token, sent, code] = registerMock.mock.calls[0]!
    expect(token).toBe(TOKEN)
    expect(sent).toMatchObject({ email: 'ana@ejemplo.test', channel: 'email' })
    expect(code).toBe('482913')
    expect(wrapper.get('h1').text()).toBe('Tu cuenta está lista')
    expect(wrapper.text()).toContain('Configuración › Enlace')
    expect(wrapper.find('input[name="password"]').exists()).toBe(false)
    expect(await axe(wrapper.element as HTMLElement, axeOptions)).toHaveNoViolations()
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.name).toBe('acceso')
  })

  describe('lugar de atención del independiente (DEC-202)', () => {
    const INDEPENDIENTE = { kind: 'valid', accountType: 'independiente', channels: ['email'] }
    const choose = async (wrapper: VueWrapper, value: 'yes' | 'no') => {
      await wrapper.get(`input[name="hasPlace"][value="${value}"]`).setValue(true)
      await flushPromises()
    }

    it('la empresa no ve nada del lugar', async () => {
      checkMock.mockResolvedValue(EMPRESA)
      const { wrapper } = await mountPage()
      expect(wrapper.find('input[name="hasPlace"]').exists()).toBe(false)
      expect(wrapper.text()).not.toContain('Atiendo a domicilio')
      await toCodeStep(wrapper)
      expect(codeMock.mock.calls[0]![1].location).toBeUndefined()
    })

    it('el independiente ve la pregunta sin opción elegida y el domicilio apagado, aparte', async () => {
      checkMock.mockResolvedValue(INDEPENDIENTE)
      const { wrapper } = await mountPage()
      expect(wrapper.text()).toContain('¿Tienes un lugar donde atiendes que quieras mostrar?')
      const radios = wrapper.findAll<HTMLInputElement>('input[name="hasPlace"]')
      expect(radios).toHaveLength(2)
      expect(radios.every((r) => !r.element.checked)).toBe(true)
      expect(wrapper.find('input[name="address"]').exists()).toBe(false)
      const home = wrapper.get('button[role="switch"]')
      expect(home.attributes('aria-checked')).toBe('false')
      expect(wrapper.text()).toContain('Atiendo a domicilio')
      expect(await axe(wrapper.element as HTMLElement, axeOptions)).toHaveNoViolations()
    })

    it('sin responder no pide el código y lo dice junto a la pregunta', async () => {
      checkMock.mockResolvedValue(INDEPENDIENTE)
      const { wrapper } = await mountPage()
      await fillValid(wrapper)
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(codeMock).not.toHaveBeenCalled()
      expect(wrapper.get('#signup-place-error').text()).toContain('Elige si tienes un lugar')
    })

    it('«Sí» muestra la dirección, exige escribirla y viaja con el código', async () => {
      checkMock.mockResolvedValue(INDEPENDIENTE)
      codeMock.mockResolvedValue(SENT)
      const { wrapper } = await mountPage()
      await fillValid(wrapper)
      await choose(wrapper, 'yes')
      expect(wrapper.find('input[name="address"]').exists()).toBe(true)
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(codeMock).not.toHaveBeenCalled()
      expect(wrapper.text()).toContain('Escribe la dirección de tu lugar de atención.')

      await wrapper.get('input[name="address"]').setValue('  Calle 10 # 5-20,   Bogotá ')
      await wrapper.get('button[role="switch"]').trigger('click')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(codeMock.mock.calls[0]![1].location).toEqual({
        hasPlace: true,
        address: 'Calle 10 # 5-20, Bogotá',
        point: null,
        offersHomeService: true,
      })
    })

    it('«No» no envía dirección aunque se haya escrito antes, y el domicilio sigue siendo suyo', async () => {
      checkMock.mockResolvedValue(INDEPENDIENTE)
      codeMock.mockResolvedValue(SENT)
      const { wrapper } = await mountPage()
      await fillValid(wrapper)
      await choose(wrapper, 'yes')
      await wrapper.get('input[name="address"]').setValue('Calle vieja 1')
      await choose(wrapper, 'no')
      expect(wrapper.find('input[name="address"]').exists()).toBe(false)
      expect(wrapper.text()).toContain('Configuración › Ubicación')
      await wrapper.get('button[role="switch"]').trigger('click')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(codeMock.mock.calls[0]![1].location).toEqual({
        hasPlace: false,
        address: '',
        point: null,
        offersHomeService: true,
      })
    })

    it('el punto que ubicó el servidor se reenvía al verificar, y se descarta si cambia la dirección', async () => {
      checkMock.mockResolvedValue(INDEPENDIENTE)
      registerMock.mockResolvedValue({ kind: 'created' })
      codeMock.mockResolvedValue({ ...SENT, point: { latitude: 4.6532, longitude: -74.0836 } })
      const { wrapper } = await mountPage()
      await fillValid(wrapper)
      await choose(wrapper, 'yes')
      await wrapper.get('input[name="address"]').setValue('Calle 10 # 5-20, Bogotá')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      await typeCode(wrapper, '482913')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(registerMock.mock.calls[0]![1].location).toMatchObject({
        hasPlace: true,
        point: { latitude: 4.6532, longitude: -74.0836 },
      })
    })

    it('una dirección que no se ubica se corrige en su campo sin pasar al código', async () => {
      checkMock.mockResolvedValue(INDEPENDIENTE)
      codeMock.mockResolvedValue({
        kind: 'validation-error',
        detail:
          'no pudimos ubicar esa dirección en el mapa; escríbela completa (calle, número y ciudad)',
      })
      const { wrapper } = await mountPage()
      await fillValid(wrapper)
      await choose(wrapper, 'yes')
      await wrapper.get('input[name="address"]').setValue('zzz')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(wrapper.get('h1').text()).toBe('Crea tu cuenta')
      expect(wrapper.find('#signup-form-error').exists()).toBe(false)
      expect(wrapper.text()).toContain('no pudimos ubicar esa dirección')
      expect(wrapper.get('input[name="address"]').attributes('aria-invalid')).toBe('true')
    })

    it('un rechazo que no habla de la dirección va arriba del formulario', async () => {
      checkMock.mockResolvedValue(INDEPENDIENTE)
      codeMock.mockResolvedValue({ kind: 'validation-error', detail: 'la contraseña es muy común' })
      const { wrapper } = await mountPage()
      await fillValid(wrapper)
      await choose(wrapper, 'yes')
      await wrapper.get('input[name="address"]').setValue('Calle 1 # 2-3')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(wrapper.get('#signup-form-error').text()).toContain('la contraseña es muy común')
    })
  })

  it('la cuenta independiente termina diciendo que su perfil de profesional ya existe', async () => {
    checkMock.mockResolvedValue({
      kind: 'valid',
      accountType: 'independiente',
      channels: ['email'],
    })
    registerMock.mockResolvedValue({ kind: 'created' })
    const { wrapper } = await mountPage()
    // El independiente responde primero si tiene un lugar que mostrar (DEC-202).
    await wrapper.get('input[name="hasPlace"][value="no"]').setValue(true)
    await toCodeStep(wrapper)
    await typeCode(wrapper, '482913')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('Tu perfil de profesional ya está creado')
  })

  it('un código incompleto no llama al servidor', async () => {
    checkMock.mockResolvedValue(EMPRESA)
    const { wrapper } = await mountPage()
    await toCodeStep(wrapper)
    await typeCode(wrapper, '4829')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(registerMock).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('6 dígitos numéricos')
  })

  it.each([
    ['code-wrong', 'El código no es correcto'],
    ['code-expired', 'venció'],
    ['code-locked', 'Agotaste los intentos'],
  ])('«%s» se dice bajo las casillas y no sale del paso del código', async (kind, text) => {
    checkMock.mockResolvedValue(EMPRESA)
    registerMock.mockResolvedValue({ kind })
    const { wrapper } = await mountPage()
    await toCodeStep(wrapper)
    await typeCode(wrapper, '000000')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain(text)
    expect(wrapper.get('h1').text()).toBe('Confirma tu correo')
    expect(wrapper.findComponent(OtpInput).props('error')).toContain(text)
    expect(await axe(wrapper.element as HTMLElement, axeOptions)).toHaveNoViolations()
    // Al corregir el código el aviso se retira.
    await typeCode(wrapper, '1')
    expect(wrapper.findComponent(OtpInput).props('error')).toBeFalsy()
  })

  it('«Cambiar el correo» vuelve al formulario con todo lo escrito', async () => {
    checkMock.mockResolvedValue(EMPRESA)
    const { wrapper } = await mountPage()
    await toCodeStep(wrapper)
    const change = wrapper.findAll('button').find((b) => b.text() === 'Cambiar el correo')
    expect(change).toBeDefined()
    await change!.trigger('click')
    await flushPromises()
    expect(wrapper.get('h1').text()).toBe('Crea tu cuenta')
    expect((wrapper.get('input[name="email"]').element as HTMLInputElement).value).toBe(
      'ana@ejemplo.test',
    )
    expect((wrapper.get('input[name="fullName"]').element as HTMLInputElement).value).toBe(
      'Ana Pérez',
    )
    expect((wrapper.get('input[name="password"]').element as HTMLInputElement).value).toBe(
      'una-clave-larga',
    )
    expect(
      (wrapper.get('input[name="passwordConfirmation"]').element as HTMLInputElement).value,
    ).toBe('una-clave-larga')
  })

  it('con WhatsApp el regreso dice «Cambiar el número»', async () => {
    checkMock.mockResolvedValue({
      kind: 'valid',
      accountType: 'empresa',
      channels: ['email', 'whatsapp'],
    })
    const { wrapper } = await mountPage()
    await wrapper.get('input[name="channel"][value="whatsapp"]').setValue(true)
    await toCodeStep(wrapper)
    expect(wrapper.findAll('button').some((b) => b.text() === 'Cambiar el número')).toBe(true)
  })

  it('el reenvío espera con cuenta regresiva y, al poder, envía otro código y avisa que el anterior ya no sirve', async () => {
    vi.useFakeTimers()
    checkMock.mockResolvedValue(EMPRESA)
    const { wrapper } = await mountPage()
    await toCodeStep(wrapper)
    const resend = () => wrapper.findAll('button').find((b) => b.text().startsWith('Reenviar'))!
    expect(resend().text()).toBe('Reenviar en 60 s')
    expect(resend().attributes('disabled')).toBeDefined()
    await vi.advanceTimersByTimeAsync(45_000)
    expect(resend().text()).toBe('Reenviar en 15 s')
    await vi.advanceTimersByTimeAsync(15_000)
    expect(resend().text()).toBe('Reenviar código')
    expect(resend().attributes('disabled')).toBeUndefined()

    await typeCode(wrapper, '123456')
    await resend().trigger('click')
    await flushPromises()
    expect(codeMock).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('Te enviamos otro código')
    expect(wrapper.findComponent(OtpInput).props('modelValue')).toBe('')
    expect(resend().text()).toBe('Reenviar en 60 s')
  })

  it('si el servidor pide esperar más, la cuenta regresiva usa sus segundos', async () => {
    vi.useFakeTimers()
    checkMock.mockResolvedValue(EMPRESA)
    const { wrapper } = await mountPage()
    await toCodeStep(wrapper)
    await vi.advanceTimersByTimeAsync(60_000)
    codeMock.mockResolvedValue({ kind: 'rate-limited', retryAfterSeconds: 300 })
    await wrapper
      .findAll('button')
      .find((b) => b.text() === 'Reenviar código')!
      .trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Reenviar en 300 s')
    expect(wrapper.text()).toContain('demasiados códigos')
  })

  it('un correo repetido (al pedir el código) se dice junto al campo y el formulario sigue disponible', async () => {
    checkMock.mockResolvedValue(EMPRESA)
    codeMock.mockResolvedValue({ kind: 'email-taken' })
    const { wrapper } = await mountPage()
    await fillValid(wrapper)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('Ya existe una cuenta con ese correo')
    expect(wrapper.find('form').exists()).toBe(true)
    expect(wrapper.get('input[name="email"]').attributes('aria-invalid')).toBe('true')
    expect(registerMock).not.toHaveBeenCalled()
  })

  it('un correo repetido al verificar vuelve al formulario con el error en su campo', async () => {
    checkMock.mockResolvedValue(EMPRESA)
    registerMock.mockResolvedValue({ kind: 'email-taken' })
    const { wrapper } = await mountPage()
    await toCodeStep(wrapper)
    await typeCode(wrapper, '482913')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('h1').text()).toBe('Crea tu cuenta')
    expect(wrapper.get('input[name="email"]').attributes('aria-invalid')).toBe('true')
  })

  it('si el enlace se agota entre la carga y el envío, muestra el aviso del enlace', async () => {
    checkMock.mockResolvedValue(EMPRESA)
    codeMock.mockResolvedValue({ kind: 'gone' })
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
    [{ kind: 'rate-limited', retryAfterSeconds: 42 }, 'Espera 42 segundos'],
    [{ kind: 'unavailable' }, 'No pudimos enviar el código'],
  ])('un rechazo al pedir el código se muestra en el formulario (%j)', async (outcome, text) => {
    checkMock.mockResolvedValue(EMPRESA)
    codeMock.mockResolvedValue(outcome)
    const { wrapper } = await mountPage()
    await fillValid(wrapper)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain(text)
    expect(wrapper.get('h1').text()).toBe('Crea tu cuenta')
  })

  it('un rechazo de campo al verificar (p. ej. el logo) vuelve al formulario con el texto del servidor', async () => {
    checkMock.mockResolvedValue(EMPRESA)
    registerMock.mockResolvedValue({
      kind: 'validation-error',
      detail: 'el logo debe ser una imagen válida',
    })
    const { wrapper } = await mountPage()
    await toCodeStep(wrapper)
    await typeCode(wrapper, '482913')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('h1').text()).toBe('Crea tu cuenta')
    expect(wrapper.text()).toContain('el logo debe ser una imagen válida')
  })

  it('un fallo de red al pedir el código avisa con «Reintentar» y conserva lo escrito', async () => {
    checkMock.mockResolvedValue(EMPRESA)
    codeMock.mockResolvedValue({ kind: 'network-error' })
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
    checkMock.mockResolvedValueOnce({ kind: 'rate-limited' }).mockResolvedValueOnce(EMPRESA)
    const { wrapper } = await mountPage()
    expect(wrapper.get('h1').text()).toBe('No pudimos comprobar tu enlace')
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(wrapper.get('h1').text()).toBe('Crea tu cuenta')
  })
})
