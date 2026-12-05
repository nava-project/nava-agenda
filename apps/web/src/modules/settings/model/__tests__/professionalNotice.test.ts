import { describe, expect, it } from 'vitest'
import {
  channelUsesEmail,
  channelUsesWhatsApp,
  noticeEmailError,
  noticePhoneError,
  previewNoticeText,
  type ProfessionalNoticeInput,
} from '../professionalNotice'

const base: ProfessionalNoticeInput = {
  noticeEmail: '',
  noticePhone: '',
  channel: 'email',
  notifyNew: true,
  notifyCancelled: true,
  notifyRescheduled: true,
  digestEnabled: true,
  digestTime: '07:00',
  leadEnabled: true,
  leadMinutes: 30,
}

describe('noticeEmailError (DEC-198)', () => {
  it('exige el correo mientras haya algún aviso activo, hablando de quien corresponde', () => {
    expect(noticeEmailError(base, 'single', 'Luis')).toBe(
      'Para recibir avisos por correo falta tu correo.',
    )
    expect(noticeEmailError(base, 'person', 'Luis')).toBe(
      'Para recibir avisos por correo falta el correo de Luis.',
    )
  })

  it('con todo apagado el correo es opcional', () => {
    const off = {
      ...base,
      notifyNew: false,
      notifyCancelled: false,
      notifyRescheduled: false,
      digestEnabled: false,
      leadEnabled: false,
    }
    expect(noticeEmailError(off, 'single', 'Luis')).toBeUndefined()
  })

  it('rechaza un formato inválido y acepta uno válido', () => {
    expect(noticeEmailError({ ...base, noticeEmail: 'no-es-correo' }, 'single', '')).toBe(
      'Escribe un correo con formato válido.',
    )
    expect(noticeEmailError({ ...base, noticeEmail: ' ana@ejemplo.test ' }, 'single', '')).toBe(
      undefined,
    )
  })
})

describe('previewNoticeText', () => {
  it('reemplaza los marcadores con datos de ejemplo y descarta los desconocidos', () => {
    expect(previewNoticeText('{cliente} a las {hora} {nada}', 'Luis')).toBe(
      'Ana Pérez a las 3:30 p. m. ',
    )
    expect(previewNoticeText('Hola {profesional}', 'Luis')).toBe('Hola Luis')
  })
})

describe('canal de los avisos (DEC-200)', () => {
  it('dice qué contacto usa cada canal', () => {
    expect([
      channelUsesEmail('email'),
      channelUsesEmail('whatsapp'),
      channelUsesEmail('both'),
    ]).toEqual([true, false, true])
    expect([
      channelUsesWhatsApp('email'),
      channelUsesWhatsApp('whatsapp'),
      channelUsesWhatsApp('both'),
    ]).toEqual([false, true, true])
  })

  it('el correo solo se exige si el canal lo usa', () => {
    expect(noticeEmailError({ ...base, channel: 'whatsapp' }, 'single', 'Luis')).toBeUndefined()
    expect(noticeEmailError({ ...base, channel: 'both' }, 'single', 'Luis')).toContain(
      'falta tu correo',
    )
  })

  it('el teléfono se exige con WhatsApp o ambos, mientras haya algún aviso activo', () => {
    expect(noticePhoneError(base, 'single', 'Luis')).toBeUndefined()
    expect(noticePhoneError({ ...base, channel: 'whatsapp' }, 'single', 'Luis')).toBe(
      'Para recibir avisos por WhatsApp falta tu teléfono.',
    )
    expect(noticePhoneError({ ...base, channel: 'both' }, 'person', 'Luis')).toBe(
      'Para recibir avisos por WhatsApp falta el teléfono de Luis.',
    )
    const off = {
      ...base,
      channel: 'whatsapp' as const,
      notifyNew: false,
      notifyCancelled: false,
      notifyRescheduled: false,
      digestEnabled: false,
      leadEnabled: false,
    }
    expect(noticePhoneError(off, 'single', 'Luis')).toBeUndefined()
  })

  it('el teléfono debe estar en formato internacional', () => {
    const ok = { ...base, channel: 'whatsapp' as const, noticePhone: '+573001112233' }
    expect(noticePhoneError(ok, 'single', 'Luis')).toBeUndefined()
    expect(noticePhoneError({ ...ok, noticePhone: '3001112233' }, 'single', 'Luis')).toContain(
      'prefijo de país',
    )
  })
})
