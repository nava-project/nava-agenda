// Cliente del registro por invitación (issue #889, DEC-199; v2 en #893, DEC-201): comprobar el
// enlace, pedir el código y registrarse con él. Mismo criterio que `loginApi.ts`: la página
// recibe un outcome discriminado, nunca `Problem`, `status` HTTP crudo ni cabeceras. Se mapea
// por `status` y, en el 422 del registro, por el `code` de proyecto (`code-wrong`, …).
import { httpClient } from '@/shared/api/httpClient'
import { isProblem } from '@/shared/api/problem'
import type { BrandAccentKey } from '@/shared/model/brandPalette'
import type { LatLng } from '@/shared/model/mapPicker'

/** Tipo de cuenta que crea la invitación (DEC-134, DEC-201). */
export type SignupAccountType = 'empresa' | 'independiente'
/** Canal por el que se recibe el código. */
export type SignupChannel = 'email' | 'whatsapp'

export type SignupLinkOutcome =
  | { kind: 'valid'; accountType: SignupAccountType; channels: SignupChannel[] }
  | { kind: 'gone' }
  | { kind: 'rate-limited' }
  | { kind: 'network-error' }
  | { kind: 'unexpected-error' }

/**
 * Ubicación que declara el independiente al registrarse (DEC-202). Con `hasPlace` hay `address`; el
 * `point` es el ya resuelto (una sugerencia elegida, un pin movido o el que devolvió el envío del
 * código) y, si falta, el servidor ubica la dirección. Sin lugar, solo cuenta el domicilio.
 */
export interface SignupLocation {
  hasPlace: boolean
  address: string
  point: LatLng | null
  offersHomeService: boolean
}

export interface SignupForm {
  email: string
  phone: string
  fullName: string
  password: string
  passwordConfirmation: string
  businessName: string
  brandAccent: BrandAccentKey
  /** Logo ya reducido en el navegador (`prepareLogo`), o null. */
  logo: Blob | null
  /** Canal elegido para el código. */
  channel: SignupChannel
  /** Solo la cuenta independiente; la de empresa no pregunta por el lugar. */
  location?: SignupLocation
}

export type SignupCodeOutcome =
  | {
      kind: 'sent'
      expiresInSeconds: number
      resendInSeconds: number
      /** Punto que el servidor ubicó para la dirección del independiente; se reenvía al verificar. */
      point: LatLng | null
    }
  | { kind: 'gone' }
  | { kind: 'email-taken' }
  /** El servidor rechazó un campo; `detail` es su texto, ya redactado para la persona. */
  | { kind: 'validation-error'; detail: string | undefined }
  /** Reenvío demasiado pronto o demasiados códigos; `retryAfterSeconds` ya viene acotado. */
  | { kind: 'rate-limited'; retryAfterSeconds: number }
  /** El proveedor no pudo enviar el código (503). */
  | { kind: 'unavailable' }
  | { kind: 'network-error' }
  | { kind: 'unexpected-error'; requestId: string | undefined }

export type SignupOutcome =
  | { kind: 'created' }
  | { kind: 'gone' }
  | { kind: 'email-taken' }
  /** El código no coincide: puede volver a escribirlo. */
  | { kind: 'code-wrong' }
  /** El código venció, ya se usó o nunca se pidió: debe pedir otro. */
  | { kind: 'code-expired' }
  /** Se agotaron los intentos: debe pedir otro. */
  | { kind: 'code-locked' }
  /** El servidor rechazó un campo; `detail` es su texto, ya redactado para la persona. */
  | { kind: 'validation-error'; detail: string | undefined }
  | { kind: 'rate-limited' }
  | { kind: 'network-error' }
  | { kind: 'unexpected-error'; requestId: string | undefined }

const ACCOUNT_TYPES: SignupAccountType[] = ['empresa', 'independiente']

function parseChannels(raw: unknown): SignupChannel[] {
  const channels = Array.isArray(raw)
    ? raw.filter((c): c is SignupChannel => c === 'email' || c === 'whatsapp')
    : []
  // El correo siempre existe: aunque la respuesta venga rara, la pantalla no queda sin canal.
  return channels.length > 0 ? channels : ['email']
}

/** ¿El enlace sigue vigente y de qué tipo es? No lo consume. */
export async function checkSignupLink(token: string): Promise<SignupLinkOutcome> {
  try {
    const { data, response } = await httpClient.GET('/public/signup/{token}', {
      params: { path: { token } },
    })
    if (response.status === 200 && data) {
      const accountType = ACCOUNT_TYPES.find((t) => t === data.accountType)
      if (!accountType) return { kind: 'unexpected-error' }
      return { kind: 'valid', accountType, channels: parseChannels(data.channels) }
    }
    if (response.status === 410) return { kind: 'gone' }
    if (response.status === 429) return { kind: 'rate-limited' }
    return { kind: 'unexpected-error' }
  } catch {
    return { kind: 'network-error' }
  }
}

/** Campos de ubicación del cuerpo JSON: solo si el independiente respondió (la empresa no los envía). */
function locationJson(location: SignupLocation | undefined) {
  if (!location) return {}
  if (!location.hasPlace) return { hasPhysicalLocation: false }
  return {
    hasPhysicalLocation: true,
    address: location.address,
    ...(location.point
      ? { latitude: location.point.latitude, longitude: location.point.longitude }
      : {}),
  }
}

/** Valida el formulario y envía el código al contacto elegido. No crea nada. */
export async function requestSignupCode(
  token: string,
  form: SignupForm,
): Promise<SignupCodeOutcome> {
  try {
    const { data, error, response } = await httpClient.POST('/public/signup/{token}/code', {
      params: { path: { token } },
      body: {
        email: form.email.trim(),
        phone: form.phone,
        fullName: form.fullName.trim(),
        password: form.password,
        passwordConfirmation: form.passwordConfirmation,
        businessName: form.businessName.trim(),
        brandAccent: form.brandAccent,
        channel: form.channel,
        offersHomeService: form.location?.offersHomeService ?? false,
        ...locationJson(form.location),
      },
    })
    if (response.status === 200 && data) {
      return {
        kind: 'sent',
        expiresInSeconds: data.expiresInSeconds,
        resendInSeconds: data.resendInSeconds,
        point:
          typeof data.latitude === 'number' && typeof data.longitude === 'number'
            ? { latitude: data.latitude, longitude: data.longitude }
            : null,
      }
    }
    const problem = isProblem(error) ? error : undefined
    switch (response.status) {
      case 409:
        return { kind: 'email-taken' }
      case 410:
        return { kind: 'gone' }
      case 400:
      case 422:
        return { kind: 'validation-error', detail: problem?.detail }
      case 429: {
        const header = Number(response.headers.get('Retry-After'))
        return {
          kind: 'rate-limited',
          retryAfterSeconds: Number.isFinite(header) && header > 0 ? Math.ceil(header) : 60,
        }
      }
      case 503:
        return { kind: 'unavailable' }
      default:
        return { kind: 'unexpected-error', requestId: problem?.requestId }
    }
  } catch {
    return { kind: 'network-error' }
  }
}

/** Verifica el código y, solo si es el correcto, crea la cuenta y gasta el enlace. */
export async function registerWithInvite(
  token: string,
  form: SignupForm,
  code: string,
): Promise<SignupOutcome> {
  const body = new FormData()
  body.set('email', form.email.trim())
  body.set('phone', form.phone)
  body.set('fullName', form.fullName.trim())
  body.set('password', form.password)
  body.set('passwordConfirmation', form.passwordConfirmation)
  body.set('businessName', form.businessName.trim())
  body.set('brandAccent', form.brandAccent)
  body.set('channel', form.channel)
  body.set('code', code)
  const location = form.location
  if (location) {
    body.set('hasPhysicalLocation', String(location.hasPlace))
    body.set('offersHomeService', String(location.offersHomeService))
    if (location.hasPlace) {
      body.set('address', location.address)
      if (location.point) {
        body.set('latitude', String(location.point.latitude))
        body.set('longitude', String(location.point.longitude))
      }
    }
  }
  if (form.logo)
    body.set('logo', form.logo, form.logo.type === 'image/jpeg' ? 'logo.jpg' : 'logo.png')

  try {
    const { error, response } = await httpClient.POST('/public/signup/{token}', {
      params: { path: { token } },
      // openapi-typescript tipa el multipart como objeto; fetch envía el FormData tal cual y
      // pone él mismo la cabecera con el límite (boundary).
      body: body as unknown as {
        email: string
        phone: string
        fullName: string
        password: string
        passwordConfirmation: string
        channel: SignupChannel
        code: string
      },
      bodySerializer: (value: unknown) => value as FormData,
    })
    if (response.status === 201) return { kind: 'created' }
    const problem = isProblem(error) ? error : undefined
    switch (response.status) {
      case 409:
        return { kind: 'email-taken' }
      case 410:
        return { kind: 'gone' }
      case 400:
        return { kind: 'validation-error', detail: problem?.detail }
      case 422:
        switch (problem?.code) {
          case 'code-wrong':
            return { kind: 'code-wrong' }
          case 'code-expired':
            return { kind: 'code-expired' }
          case 'code-locked':
            return { kind: 'code-locked' }
          default:
            return { kind: 'validation-error', detail: problem?.detail }
        }
      case 429:
        return { kind: 'rate-limited' }
      default:
        return { kind: 'unexpected-error', requestId: problem?.requestId }
    }
  } catch {
    return { kind: 'network-error' }
  }
}
