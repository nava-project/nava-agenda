// Cliente del logo del negocio (DEC-195): PUT y DELETE /private/settings/brand/logo. Mismo
// criterio que brandApi.ts: outcome discriminado, mapeo por `status`, nunca por el texto.
import { httpClient } from '@/shared/api/httpClient'

export type UploadLogoOutcome =
  | { kind: 'success'; logoUpdatedAt: string }
  | { kind: 'validation-error' }
  | { kind: 'network-error' }
  | { kind: 'unexpected-error' }

export type RemoveLogoOutcome =
  { kind: 'success' } | { kind: 'network-error' } | { kind: 'unexpected-error' }

export async function uploadBusinessLogo(logo: Blob): Promise<UploadLogoOutcome> {
  try {
    const { data, response } = await httpClient.PUT('/private/settings/brand/logo', {
      // openapi-typescript tipa un cuerpo `format: binary` como `string`, pero fetch envía
      // un Blob tal cual: bodySerializer lo deja pasar y la cabecera declara su tipo real.
      body: logo as unknown as string,
      bodySerializer: (body: unknown) => body as Blob,
      headers: { 'Content-Type': logo.type },
    })
    if (response.ok && data) return { kind: 'success', logoUpdatedAt: data.logoUpdatedAt }
    // 400 (cuerpo por encima del límite general) y 422 (formato o dimensiones) son del archivo.
    if (response.status === 400 || response.status === 422) return { kind: 'validation-error' }
    return { kind: 'unexpected-error' }
  } catch {
    return { kind: 'network-error' }
  }
}

export async function removeBusinessLogo(): Promise<RemoveLogoOutcome> {
  try {
    const { response } = await httpClient.DELETE('/private/settings/brand/logo')
    return response.ok ? { kind: 'success' } : { kind: 'unexpected-error' }
  } catch {
    return { kind: 'network-error' }
  }
}
