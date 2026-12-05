/**
 * Cliente del registro por invitación (issue #889): mapeo por `status` (nunca por `detail`
 * salvo el texto de validación, redactado por el servidor para la persona) y forma de la
 * solicitud: multipart con los campos, el logo solo si existe y el token solo en la ruta.
 */
import { describe, it, expect, beforeEach, vi } from 'vitest'

const getMock = vi.hoisted(() => vi.fn())
const postMock = vi.hoisted(() => vi.fn())
vi.mock('@/shared/api/httpClient', () => ({ httpClient: { GET: getMock, POST: postMock } }))

const { checkSignupLink, registerWithInvite } = await import('../signupApi')

const TOKEN = 'a'.repeat(43)
const res = (status: number, error?: unknown) => ({
  data: undefined,
  error,
  response: new Response(null, { status: status === 204 ? 204 : status }),
})
const problem = (status: number, detail = 'detalle') => ({
  type: 't',
  title: 't',
  status,
  detail,
  instance: 'i',
  code: 'c',
  requestId: 'req-9',
})

const form = {
  email: ' ana@ejemplo.test ',
  phone: '+573001112233',
  fullName: ' Ana Pérez ',
  password: 'una-clave-larga',
  businessName: ' Vibras ',
  companyName: '',
  brandAccent: 'emerald' as const,
  logo: null,
}

describe('signupApi', () => {
  beforeEach(() => {
    getMock.mockReset()
    postMock.mockReset()
  })

  it.each([
    [204, 'valid'],
    [410, 'gone'],
    [429, 'rate-limited'],
    [500, 'unexpected-error'],
  ])('checkSignupLink %i → %s', async (status, kind) => {
    getMock.mockResolvedValue(res(status))
    expect((await checkSignupLink(TOKEN)).kind).toBe(kind)
    expect(getMock).toHaveBeenCalledWith('/public/signup/{token}', {
      params: { path: { token: TOKEN } },
    })
  })

  it('checkSignupLink distingue un fallo de red', async () => {
    getMock.mockRejectedValue(new TypeError('fetch failed'))
    expect(await checkSignupLink(TOKEN)).toEqual({ kind: 'network-error' })
  })

  it('registerWithInvite envía multipart recortado y sin logo ausente', async () => {
    postMock.mockResolvedValue(res(201))
    expect(await registerWithInvite(TOKEN, form)).toEqual({ kind: 'created' })
    const [path, init] = postMock.mock.calls[0]!
    expect(path).toBe('/public/signup/{token}')
    expect(init.params.path.token).toBe(TOKEN)
    const body = init.bodySerializer(init.body) as FormData
    expect(body).toBeInstanceOf(FormData)
    expect(body.get('email')).toBe('ana@ejemplo.test')
    expect(body.get('fullName')).toBe('Ana Pérez')
    expect(body.get('businessName')).toBe('Vibras')
    expect(body.get('brandAccent')).toBe('emerald')
    expect(body.has('logo')).toBe(false)
  })

  it('registerWithInvite adjunta el logo con su tipo', async () => {
    postMock.mockResolvedValue(res(201))
    await registerWithInvite(TOKEN, { ...form, logo: new Blob(['x'], { type: 'image/png' }) })
    const body = postMock.mock.calls[0]![1].bodySerializer(
      postMock.mock.calls[0]![1].body,
    ) as FormData
    const logo = body.get('logo') as File
    expect(logo.name).toBe('logo.png')
    expect(logo.type).toBe('image/png')
  })

  it.each([
    [409, 'email-taken'],
    [410, 'gone'],
    [429, 'rate-limited'],
    [500, 'unexpected-error'],
  ])('registerWithInvite %i → %s', async (status, kind) => {
    postMock.mockResolvedValue(res(status, problem(status)))
    expect((await registerWithInvite(TOKEN, form)).kind).toBe(kind)
  })

  it.each([400, 422])('registerWithInvite %i conserva el texto de validación', async (status) => {
    postMock.mockResolvedValue(
      res(status, problem(status, 'la contraseña debe tener al menos 10 caracteres')),
    )
    expect(await registerWithInvite(TOKEN, form)).toEqual({
      kind: 'validation-error',
      detail: 'la contraseña debe tener al menos 10 caracteres',
    })
  })

  it('registerWithInvite pasa el requestId del error inesperado', async () => {
    postMock.mockResolvedValue(res(500, problem(500)))
    expect(await registerWithInvite(TOKEN, form)).toEqual({
      kind: 'unexpected-error',
      requestId: 'req-9',
    })
  })

  it('registerWithInvite distingue un fallo de red', async () => {
    postMock.mockRejectedValue(new TypeError('fetch failed'))
    expect(await registerWithInvite(TOKEN, form)).toEqual({ kind: 'network-error' })
  })
})
