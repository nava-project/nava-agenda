import { describe, expect, it } from 'vitest'
import {
  noticeEmailError,
  previewNoticeText,
  type ProfessionalNoticeInput,
} from '../professionalNotice'

const base: ProfessionalNoticeInput = {
  noticeEmail: '',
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
