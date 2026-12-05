// Cliente de los avisos a quien atiende por correo y WhatsApp (DEC-198, DEC-200):
// `GET /private/settings/professional-notices`,
// `PUT /private/settings/professional-notices/{professionalId}` y las plantillas
// `…/professional-notice-templates[/{kind}]`.
import { httpClient } from '@/shared/api/httpClient'
import type { components } from '@/shared/api/generated/openapi'
import {
  isNoticeLeadMinutes,
  type NoticeChannel,
  type ListNoticesOutcome,
  type ListTemplatesOutcome,
  type NoticeKind,
  type NoticeTemplate,
  type ProfessionalNotice,
  type ProfessionalNoticeInput,
  type SaveNoticeOutcome,
  type SaveTemplateOutcome,
} from '../model/professionalNotice'

type NoticeWire = components['schemas']['ProfessionalNoticeSettings']
type TemplateWire = components['schemas']['ProfessionalNoticeTemplate']

function toNotice(wire: NoticeWire): ProfessionalNotice | null {
  if (!isNoticeLeadMinutes(wire.leadMinutes)) return null
  return { ...wire, leadMinutes: wire.leadMinutes, channel: wire.channel as NoticeChannel }
}

function toTemplate(wire: TemplateWire): NoticeTemplate {
  return { ...wire, placeholders: [...wire.placeholders] }
}

export async function fetchProfessionalNotices(): Promise<ListNoticesOutcome> {
  try {
    const { data, response } = await httpClient.GET('/private/settings/professional-notices')
    if (response.ok && data) {
      const items = data.items.map(toNotice)
      if (items.every((item): item is ProfessionalNotice => item !== null)) {
        return { kind: 'success', items, whatsappAvailable: data.whatsappAvailable === true }
      }
    }
    return { kind: 'unexpected-error' }
  } catch {
    return { kind: 'network-error' }
  }
}

export async function saveProfessionalNotice(
  professionalId: string,
  input: ProfessionalNoticeInput,
): Promise<SaveNoticeOutcome> {
  try {
    const { data, response } = await httpClient.PUT(
      '/private/settings/professional-notices/{professionalId}',
      { params: { path: { professionalId } }, body: input },
    )
    if (response.status === 422) return { kind: 'validation-error' }
    const notice = response.ok && data ? toNotice(data) : null
    return notice ? { kind: 'success', notice } : { kind: 'unexpected-error' }
  } catch {
    return { kind: 'network-error' }
  }
}

export async function fetchNoticeTemplates(): Promise<ListTemplatesOutcome> {
  try {
    const { data, response } = await httpClient.GET(
      '/private/settings/professional-notice-templates',
    )
    if (response.status === 403) return { kind: 'forbidden' }
    if (response.ok && data) return { kind: 'success', items: data.items.map(toTemplate) }
    return { kind: 'unexpected-error' }
  } catch {
    return { kind: 'network-error' }
  }
}

export async function saveNoticeTemplate(
  kind: NoticeKind,
  subject: string,
  body: string,
): Promise<SaveTemplateOutcome> {
  try {
    const { data, response } = await httpClient.PUT(
      '/private/settings/professional-notice-templates/{kind}',
      { params: { path: { kind } }, body: { subject, body } },
    )
    if (response.status === 422) return { kind: 'validation-error' }
    return response.ok && data
      ? { kind: 'success', template: toTemplate(data) }
      : { kind: 'unexpected-error' }
  } catch {
    return { kind: 'network-error' }
  }
}

export async function resetNoticeTemplate(kind: NoticeKind): Promise<SaveTemplateOutcome> {
  try {
    const { data, response } = await httpClient.DELETE(
      '/private/settings/professional-notice-templates/{kind}',
      { params: { path: { kind } } },
    )
    return response.ok && data
      ? { kind: 'success', template: toTemplate(data) }
      : { kind: 'unexpected-error' }
  } catch {
    return { kind: 'network-error' }
  }
}
