// Avisos a quien atiende (DEC-198, DEC-200) y los resultados de leerlos y guardarlos, mismo
// criterio que `reminderSettingsOutcome.ts`: sin `Problem`, `status` HTTP crudo ni cabeceras.
// Un 401 real lo intercepta `installSessionHandling`.

export const NOTICE_LEAD_OPTIONS = [15, 30, 60, 120] as const
export type NoticeLeadMinutes = (typeof NOTICE_LEAD_OPTIONS)[number]

export function isNoticeLeadMinutes(value: unknown): value is NoticeLeadMinutes {
  return typeof value === 'number' && (NOTICE_LEAD_OPTIONS as readonly number[]).includes(value)
}

/** Por dónde recibe los avisos; WhatsApp solo cuando el despliegue lo ofrece. */
export type NoticeChannel = 'email' | 'whatsapp' | 'both'

export const NOTICE_CHANNEL_OPTIONS: readonly { value: NoticeChannel; label: string }[] = [
  { value: 'email', label: 'Correo' },
  { value: 'whatsapp', label: 'WhatsApp' },
  { value: 'both', label: 'Ambos' },
]

export function channelUsesEmail(channel: NoticeChannel): boolean {
  return channel !== 'whatsapp'
}

export function channelUsesWhatsApp(channel: NoticeChannel): boolean {
  return channel !== 'email'
}

/** Los avisos de UN profesional. */
export interface ProfessionalNotice {
  professionalId: string
  professionalName: string
  noticeEmail: string | null
  /** Teléfono E.164, sin verificar, de los avisos por WhatsApp. */
  noticePhone: string | null
  channel: NoticeChannel
  notifyNew: boolean
  notifyCancelled: boolean
  notifyRescheduled: boolean
  digestEnabled: boolean
  /** `HH:MM`, en cuartos de hora, en la zona del negocio. */
  digestTime: string
  leadEnabled: boolean
  leadMinutes: NoticeLeadMinutes
}

/** Lo que se envía al guardar: todo menos quién es. */
export type ProfessionalNoticeInput = Omit<
  ProfessionalNotice,
  'professionalId' | 'professionalName'
>

export type NoticeKind = 'new' | 'cancelled' | 'rescheduled' | 'reminder' | 'digest'

export interface NoticeTemplate {
  kind: NoticeKind
  subject: string
  body: string
  custom: boolean
  defaultSubject: string
  defaultBody: string
  /** Marcadores que admite, sin llaves. */
  placeholders: string[]
}

export type ListNoticesOutcome =
  | { kind: 'success'; items: ProfessionalNotice[]; whatsappAvailable: boolean }
  | { kind: 'network-error' }
  | { kind: 'unexpected-error' }

export type SaveNoticeOutcome =
  | { kind: 'success'; notice: ProfessionalNotice }
  | { kind: 'validation-error' }
  | { kind: 'network-error' }
  | { kind: 'unexpected-error' }

export type ListTemplatesOutcome =
  | { kind: 'success'; items: NoticeTemplate[] }
  | { kind: 'forbidden' }
  | { kind: 'network-error' }
  | { kind: 'unexpected-error' }

export type SaveTemplateOutcome =
  | { kind: 'success'; template: NoticeTemplate }
  | { kind: 'validation-error' }
  | { kind: 'network-error' }
  | { kind: 'unexpected-error' }

const EMAIL_SHAPE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/

/** ¿Hay algún aviso activo? Entonces el contacto del canal elegido es obligatorio. */
export function anyNoticeEnabled(input: ProfessionalNoticeInput): boolean {
  return (
    input.notifyNew ||
    input.notifyCancelled ||
    input.notifyRescheduled ||
    input.digestEnabled ||
    input.leadEnabled
  )
}

/** Mensaje que se muestra bajo el campo del correo, o `undefined` si todo está bien. */
export function noticeEmailError(
  input: ProfessionalNoticeInput,
  who: 'single' | 'person',
  professionalName: string,
): string | undefined {
  if (!channelUsesEmail(input.channel)) return undefined
  const email = (input.noticeEmail ?? '').trim()
  if (!email) {
    if (!anyNoticeEnabled(input)) return undefined
    return who === 'single'
      ? 'Para recibir avisos por correo falta tu correo.'
      : `Para recibir avisos por correo falta el correo de ${professionalName}.`
  }
  if (email.length > 254 || !EMAIL_SHAPE.test(email)) {
    return 'Escribe un correo con formato válido.'
  }
  return undefined
}

const PHONE_SHAPE = /^\+[1-9][0-9]{7,14}$/

/** Mensaje que se muestra bajo el teléfono de WhatsApp, o `undefined` si todo está bien. */
export function noticePhoneError(
  input: ProfessionalNoticeInput,
  who: 'single' | 'person',
  professionalName: string,
): string | undefined {
  if (!channelUsesWhatsApp(input.channel)) return undefined
  const phone = (input.noticePhone ?? '').trim()
  if (!phone) {
    if (!anyNoticeEnabled(input)) return undefined
    return who === 'single'
      ? 'Para recibir avisos por WhatsApp falta tu teléfono.'
      : `Para recibir avisos por WhatsApp falta el teléfono de ${professionalName}.`
  }
  if (!PHONE_SHAPE.test(phone)) return 'Escribe un teléfono válido, con su prefijo de país.'
  return undefined
}

/** Valores de muestra para la vista previa de un texto, como los que pondrá el worker. */
export function previewNoticeText(text: string, professionalName: string): string {
  const sample: Record<string, string> = {
    cliente: 'Ana Pérez',
    servicio: 'Corte clásico',
    hora: '3:30 p. m.',
    fecha: 'lunes 7 de diciembre',
    profesional: professionalName || 'tu nombre',
    minutos: '30',
    turnos: '3 turnos',
  }
  return text.replace(/\{([^{}]*)\}/g, (_, name: string) => sample[name] ?? '').replace('m..', 'm.')
}

export const NOTICE_KIND_LABELS: Record<NoticeKind, { title: string; when: string }> = {
  new: { title: 'Reserva nueva', when: 'Cuando un cliente reserva un turno' },
  cancelled: { title: 'Cancelación', when: 'Cuando un cliente cancela su turno' },
  rescheduled: { title: 'Cambio de hora', when: 'Cuando un cliente cambia la hora de su turno' },
  reminder: { title: 'Aviso previo', when: 'Antes de cada turno' },
  digest: { title: 'Resumen del día', when: 'Cada mañana, con los turnos del día' },
}
