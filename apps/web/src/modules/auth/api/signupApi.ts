// Cliente del registro por invitación (issue #889, DEC-199): GET y POST de
// /public/signup/{token}. Mismo criterio que `loginApi.ts`: la página recibe un outcome
// discriminado, nunca `Problem`, `status` HTTP crudo ni cabeceras. Se mapea por `status`.
import { httpClient } from '@/shared/api/httpClient'
import { isProblem } from '@/shared/api/problem'
import type { BrandAccentKey } from '@/shared/model/brandPalette'

export type SignupLinkOutcome =
  | { kind: 'valid' }
  | { kind: 'gone' }
  | { kind: 'rate-limited' }
  | { kind: 'network-error' }
  | { kind: 'unexpected-error' }

export interface SignupForm {
  email: string
  phone: string
  fullName: string
  password: string
  businessName: string
  companyName: string
  brandAccent: BrandAccentKey
  /** Logo ya reducido en el navegador (`prepareLogo`), o null. */
  logo: Blob | null
}

export type SignupOutcome =
  | { kind: 'created' }
  | { kind: 'gone' }
  | { kind: 'email-taken' }
  /** El servidor rechazó un campo; `detail` es su texto, ya redactado para la persona. */
  | { kind: 'validation-error'; detail: string | undefined }
  | { kind: 'rate-limited' }
  | { kind: 'network-error' }
  | { kind: 'unexpected-error'; requestId: string | undefined }

/** ¿El enlace sigue vigente? No lo consume. */
export async function checkSignupLink(token: string): Promise<SignupLinkOutcome> {
  try {
    const { response } = await httpClient.GET('/public/signup/{token}', {
      params: { path: { token } },
    })
    if (response.status === 204) return { kind: 'valid' }
    if (response.status === 410) return { kind: 'gone' }
    if (response.status === 429) return { kind: 'rate-limited' }
    return { kind: 'unexpected-error' }
  } catch {
    return { kind: 'network-error' }
  }
}

export async function registerWithInvite(token: string, form: SignupForm): Promise<SignupOutcome> {
  const body = new FormData()
  body.set('email', form.email.trim())
  body.set('phone', form.phone)
  body.set('fullName', form.fullName.trim())
  body.set('password', form.password)
  body.set('businessName', form.businessName.trim())
  body.set('companyName', form.companyName.trim())
  body.set('brandAccent', form.brandAccent)
  if (form.logo)
    body.set('logo', form.logo, form.logo.type === 'image/jpeg' ? 'logo.jpg' : 'logo.png')

  try {
    const { error, response } = await httpClient.POST('/public/signup/{token}', {
      params: { path: { token } },
      // openapi-typescript tipa el multipart como objeto; fetch envía el FormData tal cual y
      // pone él mismo la cabecera con el límite (boundary).
      body: body as unknown as { email: string; phone: string; fullName: string; password: string },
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
      case 422:
        return { kind: 'validation-error', detail: problem?.detail }
      case 429:
        return { kind: 'rate-limited' }
      default:
        return { kind: 'unexpected-error', requestId: problem?.requestId }
    }
  } catch {
    return { kind: 'network-error' }
  }
}
