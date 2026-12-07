import type { Vocabulary } from '@/shared/model'

// Vocabulario cerrado de estados_citas.md §2, mismo texto que
// `booking.Status` en el backend (nunca números, DEC-016/estados-citas.md
// §11).
export type AppointmentStatus =
  'confirmed' | 'completed' | 'cancelled_by_customer' | 'cancelled_by_professional' | 'no_show'

export type AppointmentOrigin = 'public' | 'manual' | 'nexos'

// Dirección de un turno a domicilio (DEC-131, HU-103). Dato personal del cliente
// (RN-DAT-02): solo viaja por el API privado y se muestra al personal.
export type HomeService = {
  address: string
  latitude: number
  longitude: number
}

// DailyAgendaEntry (HU-062, CA-062-05) es la proyección mínima que la
// agenda diaria muestra: nunca teléfono, correo, nota ni customerId.
export type DailyAgendaEntry = {
  id: string
  attendeeName: string
  startsAt: string
  endsAt: string
  /**
   * Hasta cuándo ocupa de verdad la agenda (DEC-193, contrato 3.1.0): endsAt,
   * salvo un no_show marcado dentro de su franja, que ocupa hasta el minuto de
   * la marca. null si no ocupa (cancelado). Opcional solo para los datos de
   * prueba anteriores al campo: sin él, el turno se lee como ocupando entero.
   */
  occupiedUntil?: string | null
  status: AppointmentStatus
  origin: AppointmentOrigin
  serviceName: string
  durationMinutes: number
  priceAmount: string
  currency: string
  homeService: HomeService | null
}

// Etiquetas en español de los cinco estados (CA-062-03): la interfaz nunca
// muestra el texto técnico en inglés de la API.
const FIXED_STATUS_LABELS: Record<
  Exclude<AppointmentStatus, 'cancelled_by_professional'>,
  string
> = {
  confirmed: 'Confirmado',
  completed: 'Completado',
  cancelled_by_customer: 'Cancelado por el cliente',
  no_show: 'No asistió',
}

// El estado técnico `cancelled_by_professional` no se renombra (DEC-016, contrato); su
// etiqueta nombra a quien atiende con la palabra del negocio (DEC-110, DEC-119).
export function appointmentStatusLabel(status: AppointmentStatus, v: Vocabulary): string {
  return status === 'cancelled_by_professional'
    ? `Cancelado ${v.byTheProfessional}`
    : FIXED_STATUS_LABELS[status]
}

// Variante de BaseBadge para cada uno de los cinco estados (CA-062-03):
// cada etiqueta lleva color Y texto, nunca solo color. Debe ir por la prop
// `variant`, no por una clase CSS externa: BaseBadge calcula
// --badge-surface/--badge-text/--badge-border a partir de `variant` y los
// aplica por `:style` en línea (shared/ui/BaseBadge.vue) — un estilo en
// línea siempre gana sobre cualquier clase CSS externa que intente
// redefinir esa misma custom property, así que una clase
// "base-badge--status-confirmed" añadida por fuera nunca tenía efecto
// (bug preexistente: cada insignia salía con la paleta neutra por
// defecto sin importar el estado, issue #189).
export const APPOINTMENT_STATUS_BADGE_VARIANT: Record<
  AppointmentStatus,
  'neutral' | 'success' | 'warning' | 'danger' | 'info'
> = {
  confirmed: 'info',
  completed: 'success',
  cancelled_by_customer: 'neutral',
  cancelled_by_professional: 'danger',
  no_show: 'warning',
}

// isTerminalStatus separa las citas activas de las terminales
// (RN-CIT-04/estados-citas.md §2.2): las terminales conservan su fila y
// legibilidad (nunca desaparecen), pero HU-062 puede atenuarlas.
export function isTerminalStatus(status: AppointmentStatus): boolean {
  return status !== 'confirmed'
}
