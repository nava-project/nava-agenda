// El horario del día de un turno, para la regla de su tarjeta (#885). «Mi turno» no lo recibe con el
// turno: lo lee del perfil público del negocio (el mismo, ya derivado de las jornadas, DEC-196) por
// su enlace. Sin enlace o mientras llega, devuelve `null` y la regla muestra su ventana por defecto.
import { watch } from 'vue'
import { loadPublicProfile, publicProfileFor } from '@/modules/public-booking'
import { openIntervalsOnDate } from '@/shared/model/openingHours'
import { getCivilDateInTimezone } from '@/shared/time/civilDate'
import type { OpenInterval } from '@/shared/time/ticketMoment'

export function useBusinessDayHours(slug: () => string | null) {
  watch(
    slug,
    (value) => {
      if (value) void loadPublicProfile(value)
    },
    { immediate: true },
  )
  return (startsAt: string, timezone: string): OpenInterval[] | null => {
    const value = slug()
    const profile = value ? publicProfileFor(value) : null
    if (!profile) return null
    return openIntervalsOnDate(
      profile.openingHours,
      getCivilDateInTimezone(timezone, new Date(startsAt)),
    )
  }
}
