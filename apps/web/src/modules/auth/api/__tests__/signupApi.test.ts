/**
 * Cliente del registro por invitación (issues #889 y #893): mapeo por `status` (y por el `code`
 * de proyecto en el 422 del registro, nunca por el texto salvo el de validación, redactado por el
 * servidor para la persona) y forma de las solicitudes: el token solo en la ruta, el código en el
 * multipart y los campos recortados.
 */
import { describe, it, expect, beforeEach, vi } from 'vitest'

const getMock = vi.hoisted(() => vi.fn())
const postMock = vi.hoisted(() => vi.fn())
vi.mock('@/shared/api/httpClient', () => ({ httpClient: { GET: getMock, POST: postMock } }))

const { checkSignupLink, requestSignupCode, registerWithInvite } = await import('../signupApi')

const TOKEN = 'a'.repeat(43)
const res = (
  status: number,
  error?: unknown,
  data?: unknown,
  headers?: Record<string, string>,
) => ({
  data,
  error,
  response: new Response(null, { status: status === 204 ? 204 : status, headers }),
})
const problem = (status: number, detail = 'detalle', code = 'c') => ({
  type: 't',
  title: 't',
  status,
  detail,
  instance: 'i',
  code,
  requestId: 'req-9',
})

const form = {
  email: ' ana@ejemplo.test ',
  phone: '+573001112233',
  fullName: ' Ana Pérez ',
  password: 'una-clave-larga',
  passwordConfirmation: 'una-clave-larga',
  businessName: ' Vibras ',
  brandAccent: 'emerald' as const,
  logo: null,
  channel: 'email' as const,
}

describe('signupApi · checkSignupLink', () => {
  beforeEach(() => {
    getMock.mockReset()
    postMock.mockReset()
  })

  it('un enlace vigente trae el tipo de cuenta y los canales', async () => {
    getMock.mockResolvedValue(
      res(200, undefined, { accountType: 'independiente', channels: ['email', 'whatsapp'] }),
    )
    expect(await checkSignupLink(TOKEN)).toEqual({
      kind: 'valid',
      accountType: 'independiente',
      channels: ['email', 'whatsapp'],
    })
    expect(getMock).toHaveBeenCalledWith('/public/signup/{token}', {
      params: { path: { token: TOKEN } },
    })
  })

  it('sin canales en la respuesta la pantalla conserva el correo', async () => {
    getMock.mockResolvedValue(res(200, undefined, { accountType: 'empresa', channels: [] }))
    expect(await checkSignupLink(TOKEN)).toMatchObject({ kind: 'valid', channels: ['email'] })
  })

  it('un tipo desconocido es un error inesperado', async () => {
    getMock.mockResolvedValue(res(200, undefined, { accountType: 'jefe', channels: ['email'] }))
    expect(await checkSignupLink(TOKEN)).toEqual({ kind: 'unexpected-error' })
  })

  it.each([
    [410, 'gone'],
    [429, 'rate-limited'],
    [500, 'unexpected-error'],
  ])('checkSignupLink %i → %s', async (status, kind) => {
    getMock.mockResolvedValue(res(status))
    expect((await checkSignupLink(TOKEN)).kind).toBe(kind)
  })

  it('checkSignupLink distingue un fallo de red', async () => {
    getMock.mockRejectedValue(new TypeError('fetch failed'))
    expect(await checkSignupLink(TOKEN)).toEqual({ kind: 'network-error' })
  })
})

describe('signupApi · requestSignupCode', () => {
  beforeEach(() => {
    postMock.mockReset()
  })

  it('envía el formulario recortado, sin logo, y devuelve la vigencia y la espera', async () => {
    postMock.mockResolvedValue(res(200, undefined, { expiresInSeconds: 600, resendInSeconds: 60 }))
    expect(await requestSignupCode(TOKEN, form)).toEqual({
      kind: 'sent',
      expiresInSeconds: 600,
      resendInSeconds: 60,
    })
    const [path, init] = postMock.mock.calls[0]!
    expect(path).toBe('/public/signup/{token}/code')
    expect(init.params.path.token).toBe(TOKEN)
    expect(init.body).toEqual({
      email: 'ana@ejemplo.test',
      phone: '+573001112233',
      fullName: 'Ana Pérez',
      password: 'una-clave-larga',
      passwordConfirmation: 'una-clave-larga',
      businessName: 'Vibras',
      brandAccent: 'emerald',
      channel: 'email',
    })
  })

  it.each([
    [409, 'email-taken'],
    [410, 'gone'],
    [503, 'unavailable'],
    [500, 'unexpected-error'],
  ])('%i → %s', async (status, kind) => {
    postMock.mockResolvedValue(res(status, problem(status)))
    expect((await requestSignupCode(TOKEN, form)).kind).toBe(kind)
  })

  it.each([400, 422])('%i conserva el texto de validación', async (status) => {
    postMock.mockResolvedValue(res(status, problem(status, 'las contraseñas no coinciden')))
    expect(await requestSignupCode(TOKEN, form)).toEqual({
      kind: 'validation-error',
      detail: 'las contraseñas no coinciden',
    })
  })

  it('429 trae los segundos de Retry-After, o 60 si falta o es absurdo', async () => {
    postMock.mockResolvedValue(res(429, problem(429), undefined, { 'Retry-After': '42' }))
    expect(await requestSignupCode(TOKEN, form)).toEqual({
      kind: 'rate-limited',
      retryAfterSeconds: 42,
    })
    postMock.mockResolvedValue(res(429, problem(429)))
    expect(await requestSignupCode(TOKEN, form)).toEqual({
      kind: 'rate-limited',
      retryAfterSeconds: 60,
    })
    postMock.mockResolvedValue(res(429, problem(429), undefined, { 'Retry-After': '-3' }))
    expect(await requestSignupCode(TOKEN, form)).toEqual({
      kind: 'rate-limited',
      retryAfterSeconds: 60,
    })
  })

  it('un fallo de red se distingue', async () => {
    postMock.mockRejectedValue(new TypeError('fetch failed'))
    expect(await requestSignupCode(TOKEN, form)).toEqual({ kind: 'network-error' })
  })
})

describe('signupApi · registerWithInvite', () => {
  beforeEach(() => {
    postMock.mockReset()
  })

  it('envía multipart recortado con el código y sin logo ausente', async () => {
    postMock.mockResolvedValue(res(201))
    expect(await registerWithInvite(TOKEN, form, '482913')).toEqual({ kind: 'created' })
    const [path, init] = postMock.mock.calls[0]!
    expect(path).toBe('/public/signup/{token}')
    expect(init.params.path.token).toBe(TOKEN)
    const body = init.bodySerializer(init.body) as FormData
    expect(body).toBeInstanceOf(FormData)
    expect(body.get('email')).toBe('ana@ejemplo.test')
    expect(body.get('fullName')).toBe('Ana Pérez')
    expect(body.get('businessName')).toBe('Vibras')
    expect(body.get('brandAccent')).toBe('emerald')
    expect(body.get('passwordConfirmation')).toBe('una-clave-larga')
    expect(body.get('channel')).toBe('email')
    expect(body.get('code')).toBe('482913')
    expect(body.has('companyName')).toBe(false)
    expect(body.has('logo')).toBe(false)
  })

  it('adjunta el logo con su tipo', async () => {
    postMock.mockResolvedValue(res(201))
    await registerWithInvite(
      TOKEN,
      { ...form, logo: new Blob(['x'], { type: 'image/png' }) },
      '482913',
    )
    const body = postMock.mock.calls[0]![1].bodySerializer(
      postMock.mock.calls[0]![1].body,
    ) as FormData
    const logo = body.get('logo') as File
    expect(logo.name).toBe('logo.png')
    expect(logo.type).toBe('image/png')
  })

  it.each([
    [409, 'conflict', 'email-taken'],
    [410, 'link-gone', 'gone'],
    [429, 'rate-limited', 'rate-limited'],
    [500, 'internal-error', 'unexpected-error'],
    [422, 'code-wrong', 'code-wrong'],
    [422, 'code-expired', 'code-expired'],
    [422, 'code-locked', 'code-locked'],
  ])('registerWithInvite %i (%s) → %s', async (status, code, kind) => {
    postMock.mockResolvedValue(res(status, problem(status, 'x', code)))
    expect((await registerWithInvite(TOKEN, form, '482913')).kind).toBe(kind)
  })

  it.each([400, 422])('%i conserva el texto de validación', async (status) => {
    postMock.mockResolvedValue(
      res(
        status,
        problem(status, 'la contraseña debe tener al menos 10 caracteres', 'validation-error'),
      ),
    )
    expect(await registerWithInvite(TOKEN, form, '482913')).toEqual({
      kind: 'validation-error',
      detail: 'la contraseña debe tener al menos 10 caracteres',
    })
  })

  it('pasa el requestId del error inesperado', async () => {
    postMock.mockResolvedValue(res(500, problem(500)))
    expect(await registerWithInvite(TOKEN, form, '482913')).toEqual({
      kind: 'unexpected-error',
      requestId: 'req-9',
    })
  })

  it('distingue un fallo de red', async () => {
    postMock.mockRejectedValue(new TypeError('fetch failed'))
    expect(await registerWithInvite(TOKEN, form, '482913')).toEqual({ kind: 'network-error' })
  })
})
