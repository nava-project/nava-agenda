# Registro de cambios del contrato OpenAPI

Formato basado en [Keep a Changelog](https://keepachangelog.com/es-ES/1.1.0/).
Ver [`nava-docs/agenda/06-api/estandar-openapi.md`](https://github.com/nava-project/nava-docs/blob/main/agenda/06-api/estandar-openapi.md)
sección 18 para qué cuenta como cambio compatible o incompatible.


## 5.8.0 · 2026-12-24

### Agregado (compatible)

- `POST /integrations/nexos/businesses/{slug}/home-address`: busca la dirección de un domicilio y devuelve un
  `addressToken` (#915).
- `homeService` opcional en `POST /integrations/nexos/businesses/{slug}/appointments`, con `addressToken` o
  `sharedLocation`. Sin él, la solicitud y la respuesta no cambian.
- Códigos `home-service-not-offered`, `address-not-found`, `address-incomplete`, `address-lookup-unavailable`, `address-token-invalid` y
  `address-token-expired`.

## 5.7.0 · 2026-12-07

### Agregado (compatible)

- `customer.phoneVerified` en `POST /integrations/nexos/businesses/{slug}/appointments` (DEC-206).

### Cambiado

- Una cita de Nexos solo se une a una ficha existente con el teléfono verificado. El contacto escrito al reservar
  (Nexos y reserva pública) se guarda en la cita: sus avisos por correo van ahí y el detalle lo muestra.

## 5.6.1 · 2026-12-07

### Cambiado

- La reserva pública no sobrescribe el contacto de una ficha existente (DEC-205). Sin cambios de forma en la solicitud
  ni en la respuesta.

## 5.6.0 · 2026-12-06

### Agregado (compatible)

- Ubicación del independiente en el registro por invitación (issue #895, DEC-202): `POST /public/signup/{token}/code`
  y `POST /public/signup/{token}` aceptan `hasPhysicalLocation` (obligatorio solo con una invitación `independiente`),
  `address`, `latitude`, `longitude` y `offersHomeService`. La respuesta `200` del envío del código trae `latitude` y
  `longitude` cuando la dirección se ubicó, para reenviarlas al verificar. Una dirección que no se puede ubicar es
  `422` antes de enviar el código. La invitación `empresa` no los envía (`422`).

## 5.5.0 · 2026-12-06

### Agregado

- Registro por invitación v2 (issue #893, DEC-201): `POST /public/signup/{token}/code` (`requestSignupCode`) valida el
  formulario y envía un código de 6 dígitos por correo o WhatsApp sin crear nada; respuestas `200`
  `{expiresInSeconds, resendInSeconds}`, `409` (correo con cuenta), `429` (espera de 60 s entre envíos, 3 por
  contacto cada 15 minutos y límite por IP, con `Retry-After`) y `503` (falló el proveedor). Problemas nuevos
  `code-wrong`, `code-expired` y `code-locked` (422).

### Cambiado (incompatible; la API y la web se despliegan juntas y el registro no tiene clientes externos)

- `GET /public/signup/{token}` responde `200 {accountType, channels}` en lugar de `204`: el tipo de cuenta
  (`empresa` o `independiente`) y los canales del código (`email`, `whatsapp`).
- `POST /public/signup/{token}` exige `passwordConfirmation`, `channel` y `code` y crea la cuenta solo si el
  código es el correcto; un `independiente` nace con rol `independiente` y su ficha de profesional vinculada.
  Se elimina `companyName`. El `422` puede ser `validation-error`, `code-wrong`, `code-expired` o `code-locked`.

## 5.4.0 · 2026-12-05

### Agregado (compatible)

- WhatsApp como segundo canal de los avisos al profesional (issue #891, DEC-200): `GET
  /private/settings/professional-notices` devuelve `whatsappAvailable` y, por profesional,
  `noticePhone` y `channel` (`email`, `whatsapp` o `both`); `PUT
  /private/settings/professional-notices/{professionalId}` acepta `noticePhone` y `channel`
  (E.164; si falta el contacto del canal con algún aviso activo, o WhatsApp no está disponible, `422`).

## 5.3.0 · 2026-12-05

### Agregado (compatible)

- Registro por invitación (issue #889, DEC-199): `GET /public/signup/{token}` (¿el enlace sigue vigente?, 204 o
  410) y `POST /public/signup/{token}` (`multipart/form-data`: correo, teléfono, nombre, contraseña, y
  opcionales nombre del negocio, empresa, color de la paleta y logo; crea dueño y negocio y consume el
  enlace). Respuestas nuevas: 410 `link-gone` (enlace inexistente, usado o vencido, sin distinguir la
  causa), 409 por correo repetido y 429 por demasiados envíos desde la misma IP (la comprobación del enlace no cuenta).

## 5.2.0 · 2026-12-05

### Agregado (compatible)

- Avisos por correo a quien atiende (issue #887, DEC-198): `GET /private/settings/professional-notices`,
  `PUT /private/settings/professional-notices/{professionalId}` (correo y preferencias: reserva nueva,
  cancelación y cambio de hora del cliente, resumen del día y aviso previo) y
  `GET /private/settings/professional-notice-templates`, `PUT` y `DELETE
  /private/settings/professional-notice-templates/{kind}` (texto propio con marcadores o restaurar el de
  fábrica).

## 5.1.0 · 2026-12-04

### Agregado (compatible)

- `CustomerAppointmentResponse` agrega `businessSlug` (enlace público, nullable) y
  `professionalPhotoUrl` (ruta pública de la foto de quien atiende, nullable), issue #885:
  «Mi turno» muestra la misma foto circular de la reserva, ofrece «Reservar otro turno» tras
  cancelar y lee del perfil público el horario del día para la regla.

## 5.0.0 · 2026-12-04

### Cambiado (incompatible)

- `PUT /private/settings/booking-policy` exige tres campos nuevos, issue #883, `DEC-197`:
  `clientRescheduleLimit` (entero 0–20 o `null`), `clientCancellationAllowed` (booleano) y
  `clientCancellationLimit` (entero 1–20 o `null`). Incompatible (sección 18): campos
  obligatorios nuevos en una petición; un cliente que no los envíe recibe 400. Su único
  consumidor es Configuración, que se actualiza en el mismo cambio. `BookingPolicyResponse`
  los devuelve (compatible).
- `rescheduleRemaining` de `CustomerAppointmentResponse` pasa a admitir `null` (sin tope) y su
  máximo sube de 2 a 20: el tope ya no es fijo. Incompatible para quien asuma un entero.
- Se agrega `selfCancellationAvailable` (booleano obligatorio) a `CustomerAppointmentResponse`.
  Compatible: campo de respuesta nuevo.

## 4.0.0 · 2026-12-04

### Eliminado (incompatible)

- `GET` y `PUT /private/settings/opening-hours` y sus esquemas y respuestas (`OpeningHoursSettings`,
  `ReplaceOpeningHoursRequest`, `OpeningHoursSettingsSuccess`, `OpeningHoursValidationProblem`),
  issue #880, `DEC-196`: el horario de atención ya no se captura, se deriva de las jornadas de
  los profesionales. Incompatible (sección 18): se retiran operaciones. Su único consumidor es
  la interfaz de Configuración, que se actualiza en el mismo cambio.

### Cambiado

- `openingHours`, `closedOnHolidays` y `today` de `PublicBusinessProfile` conservan su forma, pero
  ahora se derivan de las jornadas, las excepciones y el calendario de festivos de los
  profesionales ofrecidos en la reserva. `closedOnHolidays` es verdadero solo si todos cierran los
  festivos. Compatible: la forma no cambia.

## 3.3.0 · 2026-12-04

### Agregado

- Logo del negocio, issue #878, `DEC-195`: `PUT`, `GET` y `DELETE /private/settings/brand/logo` y
  `GET /public/businesses/{slug}/logo`. Compatible (sección 18): operaciones nuevas.
- `logoUpdatedAt` (nullable) en `BrandResponse` y en `PublicBusinessProfile`: la versión del logo.
  Compatible: campo de respuesta nuevo.
- `logoUrl` (nullable) en `CustomerAppointmentResponse` (`GET /customer/appointments/{token}`): la
  ruta pública del logo para «Mi turno». Compatible: campo de respuesta nuevo.
- `logoUpdatedAt` (nullable) en `business` de `SessionContextResponse` (`GET /private/auth/session`):
  para que la cabecera del panel muestre el logo. Compatible: campo de respuesta nuevo.

## 3.2.0 · 2026-12-04

### Agregado

- `brandAccent` en `CustomerAppointmentResponse` (`GET /customer/appointments/{token}`), issue #876,
  `DEC-194`: la clave de acento del negocio, para que «Mi turno», cancelar y cambiar la hora usen
  el color del negocio. Compatible (sección 18): campo de respuesta nuevo.

## 3.1.0 · 2026-11-25

### Agregado

- `occupiedUntil` en `DailyAgendaEntry` (`listDailyAgenda`)
  y en `AppointmentDetailResponse` (`GET /private/appointments/{appointmentId}`), issue #854,
  `DEC-193`: hasta cuándo ocupa de verdad la agenda el turno. Es `endsAt`, salvo un `no_show`
  marcado dentro de su franja, que ocupa hasta el minuto de la marca; `null` si no ocupa
  (cancelado).

### Cambiado

- `markAppointmentNoShow`: el turno ocupa agenda solo hasta el minuto en que se marca (enmienda
  CA-067-04). El resto de su franja se ofrece en `listManualAvailability` y en la disponibilidad
  pública.
- `correctAppointmentStatus`: un `no_show` corregido a `completed` vuelve a ocupar su franja
  entera y responde `409 conflict` si otro turno ya tomó el tramo liberado. El `detail` del
  `409` por cruce cambia a «otro turno ya ocupa parte de esta franja; corrige primero ese
  turno».
- Compatible (sección 18 del estándar): un campo de respuesta nuevo, sin cambiar la forma ni
  los códigos existentes. El cliente decide por `code`, nunca por `detail`.

## 3.0.0 · 2026-11-23

### Cambiado (incompatible)

- `GET /private/me/professional` (`getMyProfessional`, issue #721, `DEC-192`, que
  enmienda la respuesta `404` de `DEC-100`): «sin ficha» deja de ser un error.
  - Siempre responde `200` con `MyProfessionalResponse`, que es
    `{ "professional": ProfessionalResponse | null }`: `null` si el usuario no tiene
    profesional vinculado.
  - Antes el `200` traía el profesional en la raíz del cuerpo y «sin ficha» respondía
    `404`, que el navegador registraba como error de red en la consola de Profesionales.
  - Se retira el `404` de la operación.
- Incompatible porque cambia la forma del cuerpo de éxito y retira un código
  (sección 18 del estándar).
- Consumidores afectados: solo el panel web (`fetchMyProfessional` en `staffApi.ts`),
  que viaja en el mismo artefacto y despliegue que el API. Ninguna integración externa
  usa esta operación privada de sesión de panel.
- Transición: ninguna. API y panel cambian juntos en un mismo despliegue.
- `PUT` y `DELETE` de la misma ruta no cambian.

## 2.3.0 · 2026-11-21

### Agregado

- `GET /private/appointments/{appointmentId}` (`getAppointmentDetail`, issue #776):
  `AppointmentDetailResponse` gana `serviceId` (uuid, siempre presente), el servicio de
  la cita. El panel lo usa con `professionalId` para pedir los inicios libres al
  reprogramar (`listManualAvailability` con `excludeAppointmentId`). `serviceName`,
  `durationMinutes` y el precio siguen siendo el snapshot. Compatible: campo nuevo en
  una respuesta.

## 2.2.0 · 2026-11-21

### Agregado

- `GET /private/professionals/{professionalId}/services/{serviceId}/availability`
  (`listManualAvailability`, issue #776): parámetro opcional `excludeAppointmentId`
  para reprogramar. Con un turno `confirmed` del mismo negocio, profesional y servicio,
  su intervalo deja de ocupar (su misma hora vuelve) y el cálculo usa su duración
  congelada, que `durationMinutes` refleja (`DEC-190` enmendada). Cualquier otro valor
  se ignora: la respuesta es la misma que sin el parámetro, y el `404` sigue siendo
  solo para el profesional o el servicio. Compatible: parámetro opcional nuevo.

## 2.1.0 · 2026-11-21

### Agregado

- `GET /private/professionals/{professionalId}/services/{serviceId}/availability`
  (`listManualAvailability`, issue #717): los inicios libres para registrar un turno
  manual, en un tramo de fechas civiles `from`–`to` (máximo 31 días). Usa el mismo
  cálculo que la disponibilidad pública, sin la anticipación mínima ni la ventana
  máxima (`RN-DIS-04`), y no depende de que el enlace público esté publicado. Nunca
  ofrece un inicio en el pasado: el primero posible es «ahora» truncado al minuto.
  Rango inválido: `422`. Servicio no asignado o ajeno: `404`, igual que `POST /private/appointments`. Respuesta con el esquema `AvailabilityResponse`.
  Compatible: operación nueva.

## 2.0.0 · 2026-11-18

Cierre de la transición de `DEC-183` (issue #685): el contrato deja solo los nombres
actuales. Nava Nexos (Odin) migró a las rutas y campos nuevos (nava-project/nava-nexos#19,
desplegado y comprobado en producción), y en los registros del API no hay llamadas a
las rutas viejas desde entonces.

### Retirado (incompatible)

- La cookie de sesión con el nombre anterior, `barberia_session`, ya no se acepta
  ni se borra (issue #685; `SessionCookie`, `SetCookieSession`,
  `ClearCookieSession`). Motivo: el propietario pidió dejar solo los nombres
  actuales. Consumidores afectados: ninguno. Las 6 sesiones abiertas se emitieron
  y usaron antes de que `agenda.nava.wtf` entrara en servicio, con cookie
  host-only de `nava.wtf`, que nunca llega al dominio nuevo.
- Alias deprecados de Odin: `POST /integrations/odin/barbershops/{slug}/customer-appointments/lookup`
  y `…/customer-access/challenge` (`lookupCustomerAppointmentsForOdinDeprecated`,
  `requestCustomerAccessCodeForOdinDeprecated`) y el parámetro `OdinBusinessSlug`.
  Usar `/integrations/odin/businesses/{slug}/…`.
- Las 7 lecturas públicas con la ruta anterior, `GET /public/barbershops/{slug}`,
  `…/services`, `…/reviews`, `…/barbers`, `…/services/{serviceId}/barbers`,
  `…/services/{serviceId}/availability` y
  `…/services/{serviceId}/barbers/{barberId}/availability`. Usar `/public/businesses/{slug}/…`.
- Campos deprecados `OdinAppointment.barberName` (usar `professionalName`) y
  `ProfessionalAvailabilitySlotResponse.barberId` (usar `professionalId`).
- Consumidor afectado: solo Nava Nexos, que ya usa la forma nueva.

## 1.1.0 · 2026-11-18

### Cambiado (compatible)

- La cookie de sesión pasa a llamarse `nava_agenda_session` (`DEC-183`, issue #662;
  `SessionCookie`, `SetCookieSession`, `ClearCookieSession`). Las sesiones abiertas
  no se cierran: si falta la cookie nueva, el servidor acepta `barberia_session`
  con las mismas reglas; al iniciar o renovar la sesión escribe la nueva y borra la
  vieja, y al cerrar sesión borra las dos. El navegador gestiona la cookie por su
  cuenta (HttpOnly), así que ningún cliente tiene que cambiar.

## 1.0.0 · 2026-11-18

### Cambiado (incompatible)

- Nava Agenda deja de ser solo para barberías (`DEC-183`, issue #661): el contrato
  habla de negocios (`businesses`) y profesionales (`professionals`). `info.title`
  pasa a «API de Nava Agenda». Rutas, parámetros, campos, esquemas, respuestas y
  `operationId` se renombran según la tabla; el comportamiento no cambia. El
  frontend y el API cambian en el mismo despliegue, así que no hay periodo de
  transición salvo para Odin (abajo).

| Antes | Ahora |
| --- | --- |
| `/public/barbershops/{slug}/…` | `/public/businesses/{slug}/…` |
| `…/barbers` y `…/barbers/{barberId}/…` (públicas y privadas) | `…/professionals` y `…/professionals/{professionalId}/…` |
| `/private/barbers…` | `/private/professionals…` |
| `/private/me/barber` | `/private/me/professional` |
| `/private/settings/barbershop` | `/private/settings/business` |
| `/private/settings/booking-policy/barbers…` | `/private/settings/booking-policy/professionals…` |
| `/integrations/odin/barbershops/{slug}/…` | `/integrations/odin/businesses/{slug}/…` (la vieja queda como alias deprecado) |
| parámetro `barberId` | `professionalId` |
| campos `barberId`, `barberName`, `barberFullName`, `barberLinked` | `professionalId`, `professionalName`, `professionalFullName`, `professionalLinked` |
| campos `barbershop`, `barbershopId`, `barbershopName`, `barbershopContactEmail`, `barbershopContactPhone` | `business`, `businessId`, `businessName`, `businessContactEmail`, `businessContactPhone` |
| estado `cancelled_by_barber` | `cancelled_by_professional` |
| evento de historial `appointment_cancelled_by_barber` | `appointment_cancelled_by_professional` |
| esquemas y respuestas `Barber*`, `PublicBarber*`, `MyBarber*`, `*Barber*` | `Professional*`, `PublicProfessional*`, `MyProfessional*`, `*Professional*` (archivos incluidos) |
| esquemas y respuestas `BarbershopSettings*`, `UpdateBarbershopSettingsRequest`, `PublicBarbershopProfile*` | `BusinessSettings*`, `UpdateBusinessSettingsRequest`, `PublicBusinessProfile*` |
| `operationId` con `Barber`/`Barbershop` (`listBarbers`, `createBarber`, `getBarbershopSettings`, `resolvePublicBarbershop`, `cancelAppointmentByBarber`…) | el mismo con `Professional`/`Business` (`listProfessionals`, `createProfessional`, `getBusinessSettings`, `resolvePublicBusiness`, `cancelAppointmentByProfessional`…) |
| `paths/barber-services.yaml` | `paths/professional-services.yaml` |

- Los turnos ya cancelados por el profesional y su historial guardado pasan al
  valor nuevo con la migración `20261122090000_rename_cancelled_by_professional.sql`:
  ningún cliente del contrato ve el valor viejo.
- No cambian: la cookie `barberia_session`, el esquema `OdinServiceToken`, los slugs
  públicos ni los enlaces `/reservar/{slug}/mi-turno/{accessRef}`.

### Obsoleto

- `POST /integrations/odin/barbershops/{slug}/customer-appointments/lookup` y
  `POST /integrations/odin/barbershops/{slug}/customer-access/challenge` siguen
  respondiendo igual que sus rutas nuevas, marcadas `deprecated: true`
  (`lookupCustomerAppointmentsForOdinDeprecated`,
  `requestCustomerAccessCodeForOdinDeprecated`), hasta que Odin confirme el cambio.
- `OdinAppointment.barberName` (`deprecated`) se sigue enviando con el mismo valor
  que el campo nuevo `professionalName`, también hasta que Odin lo confirme.
- Odin también lee rutas públicas con la forma vieja. Quedan como alias temporales,
  `deprecated: true` y con los mismos handlers, hasta que Odin migre:
  `GET /public/barbershops/{slug}`, `…/services`, `…/reviews`, `…/barbers`,
  `…/services/{serviceId}/barbers`, `…/services/{serviceId}/availability` y
  `…/services/{serviceId}/barbers/{barberId}/availability` (cada `operationId` es el
  de la ruta nueva con el sufijo `Deprecated`). La foto y las reseñas por profesional,
  el reto de acceso y la confirmación no tienen alias: Odin no las usa.
- `ProfessionalAvailabilitySlotResponse.barberId` (`deprecated`): cada hueco del
  agregado `GET …/services/{serviceId}/availability` repite `professionalId` con el
  nombre viejo, que Odin lee, por la ruta nueva y por el alias. Ningún otro campo que
  Odin lee cambió de nombre.

## 0.59.0 · 2026-11-17

### Agregado

- `GET` y `PUT /private/settings/opening-hours` (`HU-107`, `DEC-182`, issue #654): el
  horario de atención propio del local, que el dueño edita en Configuración. La
  escritura reemplaza la semana completa; varios tramos por día (máximo 4), sin
  solape, `closes` hasta `24:00`, y `closedOnHolidays` para los festivos colombianos.
  Una cuenta de empleado recibe `403`.
- En `GET /public/barbershops/{slug}`: `openingHours` (lista vacía si no está
  configurado), `closedOnHolidays` y `today` (lo que rige hoy en la zona del local,
  con el festivo aplicado; `null` sin horario). Esquemas nuevos `DayOfWeek`,
  `OpeningHoursSegment`, `PublicOpeningToday` y `PublicOpeningInterval`. Compatible:
  son campos nuevos de respuesta.

## 0.58.0 · 2026-11-17

### Cambiado

- `POST /integrations/odin/barbershops/{slug}/customer-access/challenge` (`DEC-181`,
  issue #651): `purpose` pasa a opcional y admite el valor nuevo `manage`, que es el
  valor por defecto. Con `manage` el turno debe admitir cancelar **o** cambiar la hora,
  y tras el código la persona elige en el paso 03. `cancel` y `reschedule` no cambian.
  Compatible: un cliente que siga enviando `purpose` obtiene lo mismo de antes.

### Agregado

- En la respuesta `201` de esa operación: `purpose` (el propósito con que quedó el reto)
  y `accessUrl` opcional, el enlace completo para pegarlo en el chat (solo si el
  despliegue define `APP_PUBLIC_WEB_BASE_URL`).
- `CustomerAccessPurpose` suma `manage`, también en la respuesta de
  `POST /public/barbershops/{slug}/customer-access/verify-ref`.

## 0.57.0 · 2026-11-17

### Agregado

- `POST /integrations/odin/barbershops/{slug}/customer-appointments/lookup` y
  `POST /integrations/odin/barbershops/{slug}/customer-access/challenge` (`HU-106`,
  `DEC-179`): Odin, desde WhatsApp, encuentra los turnos futuros confirmados de un
  teléfono y pide un código atado a UN turno y a UN propósito (`cancel` o
  `reschedule`). Protegidas con el nuevo esquema `OdinServiceToken` (`Authorization:
  Bearer`); sin `APP_ODIN_SERVICE_TOKEN` en el despliegue no existen.
- `POST /public/barbershops/{slug}/customer-access/verify-ref`: canjea el código de la
  referencia del enlace `/reservar/{slug}/mi-turno/{accessRef}` por el mismo acceso de
  60 minutos de `HU-105`, solo a ese turno, con el propósito para el que se pidió.
- Respuestas `409` `appointment-not-available` (uniforme: referencia ajena, vencida,
  teléfono distinto o turno ya no elegible) y `503` `service-unavailable` (sin envío por
  WhatsApp configurado).

## 0.56.0 · 2026-11-17

### Agregado

- `POST /public/barbershops/{slug}/customer-access/challenge` y
  `POST /public/barbershops/{slug}/customer-access/verify` (`HU-105`, `DEC-178`):
  acceso al turno con un código de 6 dígitos que llega por correo o WhatsApp, para
  quien no tiene el enlace de confirmación. La solicitud responde siempre `202` con
  el mismo cuerpo, exista o no el contacto; la verificación responde `401` uniforme
  ante cualquier fallo del código y, si es válido, entrega un `accessToken` de
  60 minutos por cada turno futuro confirmado, que se usa como el `token` de
  `/customer/appointments/{token}…`.
- Respuesta `429` (`RateLimitedProblem`, código `rate-limited`, con `Retry-After`)
  para la solicitud de código: 3 por contacto y 10 por IP cada 15 minutos.

## 0.55.0 · 2026-11-17

### Agregado

- `GET /customer/appointments/{token}/reschedule-slots` y
  `POST /customer/appointments/{token}/reschedule` (`HU-104`, `DEC-178`): el cliente
  cambia la fecha y la hora de su turno desde el enlace, con el mismo plazo que la
  cancelación y un máximo de 2 cambios propios. `CustomerAppointmentResponse` gana
  `rescheduleRemaining`.

## 0.54.0 · 2026-11-16

### Agregado

- `GET` y `PATCH /private/settings/reminders` (`DEC-174`): con cuántos minutos
  de anticipación sale el recordatorio al cliente (10, 20, 30, 40, 50 o 60; por
  defecto 30). Cambiarlo mueve los recordatorios pendientes de turnos futuros.
  Una cuenta de empleado recibe `403` (`DEC-173`).

## 0.53.0 · 2026-11-16

### Agregado

- Respuesta `403` (`ForbiddenProblem`, código `forbidden`, `DEC-173`) en las
  operaciones privadas que una cuenta de empleado no puede usar: escritura de
  datos básicos, marca y reglas de reserva de la barbería, código de acceso,
  alta de barberos, catálogo de servicios, moderación de reseñas, cambio del
  propio vínculo y todo lo de un barbero que no es el suyo.

### Cambiado

- `GET /private/barbers` y `GET /private/settings/booking-policy/barbers`
  devuelven a una cuenta de empleado solo su propio barbero. Un turno de otro
  barbero responde `404` en `/private/appointments/{appointmentId}…`.
  Compatible para las demás cuentas: nada cambia sin el rol `empleado` puro.

## 0.52.0 · 2026-11-15

### Agregado

- `GET /public/barbershops/{slug}` devuelve `brandAccent` (`DEC-171`): la
  clave del color de acento que la barbería eligió en Configuración, la misma
  enumeración cerrada `BrandAccent` de `/private/settings/brand`. La reserva
  pública de esa barbería pinta con ella sus acentos. Siempre presente.
  Compatible: un cliente que ignora el campo se comporta como antes.

## 0.51.0 · 2026-11-15

### Agregado

- `PATCH /private/settings/brand` (`updateBrand`) acepta `latitude` y
  `longitude` opcionales (`DEC-170`): el punto que el dueño ajustó a mano en el
  mapa. Se envían juntas y con una `address` no vacía; con ellas el servidor
  guarda ese punto sin geocodificar. Incompletas, fuera de rango o sin
  dirección: `422` sin escribir nada. Compatible: un cliente que no las envía
  se comporta como antes.

## 0.50.0 · 2026-11-15

### Agregado

- `GET /private/settings/booking-policy/barbers` (`listBarberBookingPolicies`,
  `DEC-169`): las ventanas de reserva públicas propias de los barberos de la
  barbería de la sesión (anticipación mínima, ventana máxima y rejilla). Un
  barbero ausente hereda la política de la barbería.
- `PUT /private/settings/booking-policy/barbers/{barberId}`
  (`putBarberBookingPolicy`): reemplazo completo e idempotente de la ventana
  propia, con los mismos rangos y la misma coherencia que la de la barbería
  (`DEC-083`, `DEC-133`), sin `If-Match`. Barbero inexistente, ajeno o mal
  formado: `404` uniforme.
- `DELETE /private/settings/booking-policy/barbers/{barberId}`
  (`deleteBarberBookingPolicy`): el barbero vuelve a heredar; `204` idempotente.
- Esquemas `BarberBookingPolicyResponse`, `BarberBookingPolicyListResponse` y
  `PutBarberBookingPolicyRequest`; respuestas `BarberBookingPolicyListSuccess`,
  `BarberBookingPolicySaved`, `BarberBookingPolicyDeleted` y
  `BarberBookingPolicyValidationProblem`.

### Cambiado

- La disponibilidad pública por barbero, la del agregado por servicio y la
  revalidación al confirmar usan la ventana **efectiva** de cada barbero (propia
  o heredada). En `GET .../services/{serviceId}/availability`,
  `slotGridMinutes` informa la rejilla más fina entre los barberos elegibles.

### Compatibilidad

- Compatible: solo agrega operaciones y esquemas. Sin ventanas propias, todas
  las respuestas existentes son idénticas a las de 0.49.0.

## 0.49.0 · 2026-11-06

### Agregado

- `GET /public/barbershops/{slug}/barbers` (`listPublicBarbersWithServices`,
  `DEC-162`): todos los barberos con al menos una asignación vigente a un servicio
  activo, cada uno con `id`, `fullName` y `serviceIds` (los servicios activos que
  hace). Reemplaza N llamadas a `GET .../services/{serviceId}/barbers` (una por
  servicio) para clientes de solo lectura. Esquemas `PublicBarberServicesResponse`
  y `PublicBarberServicesListResponse`; respuesta `PublicBarberServicesListSuccess`.
- `GET /public/barbershops/{slug}/services/{serviceId}/availability`
  (`listPublicServiceAvailability`, `DEC-162`): los inicios válidos del servicio para
  todos sus barberos elegibles en una respuesta (`slots: [{barberId, startsAt}]`
  ordenados por `startsAt` y `barberId`, más `durationMinutes`, `timezone` y
  `slotGridMinutes`). Reemplaza una llamada de disponibilidad por barbero. Mismo
  cálculo y misma ventana que la operación por barbero. Esquemas
  `BarberAvailabilitySlotResponse` y `ServiceAvailabilityResponse`; respuesta
  `ServiceAvailabilitySuccess`.
- Ambas son públicas (`security: []`), de solo lectura, con el mismo `404`
  uniforme de `HU-090` para `slug` inválido, desconocido o no publicable. Un
  `serviceId` ajeno, inactivo, inexistente o malformado responde `200` vacío, como
  en `HU-092` y `HU-094`.

### Compatibilidad

- Compatible: solo agrega dos operaciones y sus esquemas. Ninguna operación,
  esquema ni código existente cambia; `GET .../services/{serviceId}/barbers` y
  `GET .../barbers/{barberId}/availability` siguen vigentes y devuelven lo mismo.

## 0.48.0 · 2026-10-31

### Agregado

- `applyPriceToUpcoming` (booleano, por defecto `false`) en `UpdateServiceRequest`,
  `HU-029`/`DEC-004`: con `price`, copia el precio nuevo a los turnos `confirmed`
  futuros del servicio en la misma transacción y deja un evento
  `appointment_service_changed` por turno. Sin `price` responde `422`.
- `ServiceUpdateResponse` (el `ServiceResponse` más `upcomingAppointmentsUpdated`)
  como cuerpo del `200` de `PATCH /private/services/{serviceId}`.

### Compatibilidad

- Compatible: el campo nuevo de la solicitud es opcional y el de la respuesta se
  suma a la representación anterior; sin `applyPriceToUpcoming` el comportamiento
  no cambia.

## 0.47.5 · 2026-10-31

### Corregido

- `ConfirmPublicAppointmentRequest.customer.phone` documenta que con el prefijo
  `+57` el número nacional tiene exactamente 10 dígitos (`DEC-141`); antes se
  aceptaba cualquier E.164 de 8 a 15 dígitos, también `+57300555`.

### Compatibilidad

- Compatible: el patrón del esquema no cambia; el servidor rechaza con el mismo
  `422` de teléfono inválido el número colombiano mal formado.

## 0.47.4 · 2026-10-30

### Corregido

- Las rutas bajo `/api/v1/private` reemiten la cookie de sesión con el `Expires`
  renovado cuando la sesión es válida (`DEC-050`, renovación deslizante en cada
  uso); antes el vencimiento del navegador quedaba fijo en el del login. La
  descripción de `GET /private/auth/session` ya no dice que no emite `Set-Cookie`.

### Compatibilidad

- Compatible: no cambia esquemas ni códigos; el token y los atributos de la
  cookie son los del login.

## 0.47.3 · 2026-10-30

### Corregido

- `POST /private/services/{serviceId}/reactivate` responde `409`
  (`ServiceConflictProblem`, `RN-SER-01`) cuando otro servicio activo ya usa el
  nombre del servicio inactivo; antes respondía `500`. No escribe nada ni consume
  la clave de idempotencia. La descripción de la operación lo documenta.

### Compatibilidad

- Sin cambios de esquema: `409` ya era una respuesta declarada de la operación.

## 0.47.2 · 2026-10-30

### Corregido

- `GET /private/services/{serviceId}/deactivation-impact` y la respuesta de
  `POST .../deactivate` informan el recuento real de citas `confirmed` futuras
  del servicio (`RN-SER-03`, `CA-024-01`, `CA-024-04`); antes devolvían `0` fijo,
  valor honesto solo mientras `appointment` no existía (`DEC-069`, B1).

### Compatibilidad

- Sin cambios de esquema ni de códigos de estado; solo cambia el valor de
  `affectedAppointments`, que ya podía ser cualquier entero `>= 0`.

## 0.47.1 · 2026-10-30

### Corregido

- `POST /private/appointments` y `POST /private/appointments/{appointmentId}/reschedule`
  rechazan con `422` y sin escribir un intervalo que no cabe completo en la
  jornada efectiva del barbero (`CA-061-02`, `CA-065-04`); antes solo se
  comprobaban bloqueos y cruces. La descripción de ambas operaciones y de la
  respuesta `AppointmentValidationProblem` lo documenta.

### Compatibilidad

- Sin cambios de esquema ni de códigos de estado: `422` ya era una respuesta
  declarada de ambas operaciones. Compatible a nivel de contrato; endurece una
  validación que la norma ya exigía.

## 0.47.0 · 2026-10-30

### Agregado

- `GET`/`PATCH /private/settings/login-otp` (`getLoginOtpSettings`,
  `updateLoginOtpSettings`, `DEC-139`): el canal del código del reto adicional de
  acceso de la barbería de la sesión, `email`, `whatsapp` o `both`. El cuerpo es
  solo `channel`; un correo o teléfono de destino se rechaza como campo
  desconocido (`400`) y un canal fuera de la lista, con `422`. Esquemas nuevos
  `LoginOtpChannel`, `LoginOtpSettings` y `UpdateLoginOtpRequest`.

### Compatibilidad

- Compatible: solo agrega operaciones y esquemas; ninguna operación existente
  cambia. El reto público `POST /public/auth/challenge` mantiene su contrato y su
  respuesta uniforme `202`; cambia únicamente por dónde sale el código.

## 0.46.0 · 2026-10-30

### Cambiado

- Solo descripciones de `HomeServiceAddress` (`DEC-138`, reemplaza la parte de
  `DEC-131` que exigía una sugerencia del autocompletado): `address` puede ser la
  sugerencia elegida, una dirección aproximada del punto marcado en el mapa o
  «Ubicación marcada en el mapa». Ninguna forma, límite ni regla cambia.

### Compatibilidad

- Compatible: no cambia el esquema ni su validación.

## 0.45.0 · 2026-10-29

### Eliminado

- `googlePlaceId` sale de `BrandResponse` (`GET`/`PATCH /private/settings/brand`)
  y de `UpdateBrandRequest` (`DEC-137`, reemplaza lo que `DEC-129` pedía del
  panel). El identificador de la ficha de Google lo fija quien opera la base de
  datos; la reserva pública (`GET /public/barbershops/{slug}/reviews`) lo sigue
  leyendo de la base y no cambia.

### Compatibilidad

- Es un cambio incompatible para quien lea o envíe `googlePlaceId` en la marca:
  la respuesta ya no lo trae y la solicitud lo rechaza como cualquier campo
  desconocido (`400`). El único consumidor es el cliente tipado de `apps/web`,
  que cambia en el mismo PR.

## 0.44.0 · 2026-10-29

### Cambiado

- Cancelar un turno ya no revoca el enlace del cliente (`DEC-136`, reemplaza esa
  parte de `DEC-089`): `GET /customer/appointments/{token}` de un turno cancelado
  responde `200` con el estado cancelado y repetir `cancelCustomerAppointment` con
  la misma `Idempotency-Key` reproduce la respuesta original. Solo cambian
  descripciones; ninguna forma de solicitud o respuesta se modifica.

## 0.43.0 · 2026-11-03

### Añadido

- Cancelación pública (`HU-099`, `T5`). Nueva operación `cancelCustomerAppointment`
  (`POST /customer/appointments/{token}/cancel`, sin sesión, con
  `Idempotency-Key` e `If-Match`) y cuerpo opcional `CancelCustomerAppointmentRequest`
  (`reason`, de hasta 500 caracteres). Responde `200` con
  `CustomerAppointmentCancelled` (`status: cancelled_by_customer`). Los rechazos
  de política responden `422` con `code` distinguible: `cancellation-window-closed`
  (plazo vencido sin política tardía, o turno ya iniciado) y
  `cancellation-reason-required` (motivo obligatorio ausente o en blanco); versión
  obsoleta y estado no confirmado responden `409` (`version-conflict`,
  `invalid-state`); un enlace inexistente, vencido o ya revocado, el `404` uniforme.
  Cancelar revoca el enlace (`DEC-089`).
- `CustomerAppointmentResponse` suma `versionToken` (el `If-Match` de la cancelación),
  `barbershopContactEmail` y `barbershopContactPhone` (contacto público opcional,
  `null` sin configurar) para mostrar el contacto cuando la política rechaza.

### Compatibilidad

- La operación y los campos son aditivos; los tres campos nuevos de la respuesta
  de `GET` son obligatorios en la respuesta, no en ninguna solicitud, así que un
  cliente que ignora propiedades desconocidas no se rompe.

## 0.42.0 · 2026-11-02

### Añadido

- Reseñas y estrellas de Google (`DEC-129`, `HU-101`). Nueva operación pública
  `getPublicGoogleReviews` (`GET /public/barbershops/{slug}/reviews`, sin sesión):
  calificación, total, enlace a la ficha real y hasta 5 reseñas
  (`PublicGoogleReviews`, `PublicGoogleReview`). Sin ficha, sin credencial de
  Google o ante una consulta fallida responde `200` con la estructura vacía
  explícita (`rating: null`, `ratingCount: 0`, `mapsUrl: null`, `reviews: []`);
  un `slug` inválido o no publicable, el mismo `404` uniforme.
- `BrandResponse` suma `googlePlaceId` (obligatorio, `null` sin ficha) y
  `UpdateBrandRequest` lo acepta opcional: ausente conserva la ficha, `null` o
  vacío la quita y una forma imposible responde `422`.

### Compatibilidad

- El campo y la operación son aditivos; un cliente que ignora propiedades
  desconocidas no se rompe y `googlePlaceId` en la solicitud es opcional.

## 0.41.0 · 2026-11-01

### Añadido

- Servicio a domicilio (`DEC-131`, `HU-103`). `BrandResponse` suma
  `offersHomeService` (obligatorio) y `UpdateBrandRequest` lo acepta opcional:
  ausente conserva el interruptor y apagarlo no afecta turnos ya creados.
  `PublicBarbershopProfile` suma `offersHomeService` (obligatorio).
- `ConfirmPublicAppointmentRequest` acepta `homeService` (`HomeServiceAddress`:
  `address`, `latitude`, `longitude`), `null` o ausente para el local. Con
  domicilio, el servidor revalida el interruptor al confirmar: si la barbería no
  lo ofrece responde `422` sin crear el turno.
- `DailyAgendaEntry` y `AppointmentDetailResponse` suman `homeService` (obligatorio,
  `null` en el local) para que el panel de esa barbería sepa a dónde ir. La
  dirección es dato personal y nunca aparece en la reserva pública.

### Compatibilidad

- Los campos nuevos de respuesta son aditivos; un cliente que ignora
  propiedades desconocidas no se rompe. `homeService` en la solicitud es
  opcional, así que un cliente anterior sigue reservando en el local.

## 0.40.0 · 2026-10-31

### Añadido

- Reseñas internas por barbero (`DEC-128`, `HU-100`).
  `POST /customer/appointments/{token}/review` guarda la calificación (1–5) y el
  comentario opcional (≤500 caracteres) de un turno `completed` sin reseña:
  `404` uniforme para un enlace inválido, `409` uniforme para un turno que no
  admite reseña (no completado, cancelado o ya calificado) y `422` para una
  calificación ausente/fuera de rango o un comentario largo.
- `GET /public/barbershops/{slug}/barbers/{barberId}/reviews` devuelve el
  promedio, el total y hasta 20 reseñas visibles.
- `GET /private/barbers/{barberId}/reviews` y
  `PATCH /private/barbers/{barberId}/reviews/{reviewId}` (`hidden`) listan y
  moderan las reseñas; ocultar es reversible y no borra la fila.
- `BarberResponse` y `PublicBarberResponse` suman `rating` (promedio de 1 decimal
  o `null`) y `ratingCount`, ambos obligatorios, calculados sobre las reseñas no
  ocultas. `CustomerAppointmentResponse` suma `canReview` y `review`, también
  obligatorios.

### Compatibilidad

- Los campos nuevos de respuesta son aditivos; un cliente que ignora
  propiedades desconocidas no se rompe. Las cuatro operaciones son nuevas.

## 0.39.0 · 2026-10-30

### Añadido

- Ubicación física de la barbería (`DEC-130`, `HU-102`). `BrandResponse` suma
  `hasPhysicalLocation`, `address`, `latitude` y `longitude` (siempre presentes,
  con `null` explícito sin dirección) y `UpdateBrandRequest` suma
  `hasPhysicalLocation` y `address`, ambos opcionales: ausentes no tocan la
  ubicación. Una dirección nueva se geocodifica en el servidor y, si no se puede
  ubicar con precisión de calle, `PATCH /private/settings/brand` responde `422`
  sin escribir nada; apagar el interruptor conserva dirección y coordenadas.
  Las coordenadas son solo lectura.
- `PublicBarbershopProfile` suma la propiedad obligatoria `location`
  (`PublicLocation` o `null`): solo viaja con el interruptor activo y
  coordenadas guardadas.

### Compatibilidad

- Compatible para quien envía `PATCH` sin los campos nuevos. Un cliente que
  valida estrictamente la respuesta de `GET /private/settings/brand` o de
  `GET /public/barbershops/{slug}` debe conocer las propiedades nuevas.

## 0.38.0 · 2026-10-28

### Cambiado

- `PanelProfile` añade el valor `employee` (panel individual limitado del rol
  `empleado`) y `panelProfile` de `BrandResponse` deja de ser un dato de la
  barbería: se deriva de los roles del usuario que consulta (`DEC-134`).

- La descripción de `GET .../availability` documenta que las franjas caen en la
  rejilla fija del tramo laboral y no se reinician donde termina un turno
  (`DEC-135`, que sustituye `DEC-084`). Sin cambio de forma; cambia qué franjas
  se ofrecen cuando hay turnos ocupados.

### Eliminado

- `panelProfile` sale de `UpdateBrandRequest`: `PATCH /private/settings/brand`
  rechaza el campo como forma inválida. El panel lo deciden los roles en la base
  de datos, no un ajuste de Configuración.

### Compatibilidad

- **Incompatible** para un cliente que enviaba `panelProfile` en el `PATCH`
  (ahora responde `400`) o que no conoce el valor `employee` al leerlo. El único
  cliente conocido, la web de NAVA, se actualiza en la misma entrega.

## 0.37.0 · 2026-10-28

### Cambiado

- `slotGridMinutes` en `UpdateBookingPolicyRequest` y `BookingPolicyResponse`
  deja de ser el conjunto `{5, 10, 15, 20, 30, 60}` y pasa a ser un entero de 1 a
  60, `DEC-133` (sustituye el conjunto discreto de `DEC-083`). El valor por
  defecto sigue siendo 15. Un valor fuera de ese rango responde `422` como antes.

### Compatibilidad

Compatible para quien escribe: todo valor que se enviaba antes sigue siendo
válido. En la respuesta ahora pueden llegar enteros que antes no existían (por
ejemplo 25 o 45); un cliente que validara el campo contra el conjunto anterior
debe aceptar el rango 1..60.

## 0.36.0 · 2026-10-26

### Agregado

- `description` (cadena de hasta 280 caracteres o `null`) en `BarberResponse`
  (obligatorio, nullable) y, opcional y nullable, en `CreateBarberRequest` y
  `UpdateBarberRequest`, `DEC-127`: descripción corta del barbero que escribe el
  equipo en el panel. En el `PATCH`, ausente conserva la actual y `null` o vacía
  la quita.
- `description` y `photoUpdatedAt` (ambos obligatorios, nullable) en
  `PublicBarberResponse`, `DEC-127`: la reserva pública muestra la descripción y
  la fotografía del barbero.
- `GET /public/barbershops/{slug}/barbers/{barberId}/photo`
  (`getPublicBarberPhoto`), `DEC-127`: bytes de la fotografía de un barbero que
  la reserva pública ya muestra, sin sesión, con `ETag` y `304`. `404` uniforme
  para slug inválido, barbero ajeno, sin fotografía o sin asignación vigente.

### Compatibilidad

Cambio compatible para quien lee: campos nuevos en respuestas y una operación
nueva; los clientes que ignoran campos desconocidos no se rompen. El alta
idempotente ya persistida antes de este cambio (vigencia 24 h) se repite sin
`description`; el cliente lo trata como «sin descripción». Los campos de
solicitud son opcionales.

## 0.35.0 · 2026-10-10

### Agregado

- Etiqueta `Webhooks` y `GET`/`POST /public/webhooks/meta/whatsapp`
  (`verifyMetaWhatsAppWebhook`, `receiveMetaWhatsAppWebhook`), `DEC-126`, issue
  #355: verificación de la suscripción con un token propio y notificaciones de
  Meta (estados de entrega y mensajes entrantes) autenticadas con la firma
  `X-Hub-Signature-256`. Lo llama Meta, no el frontend. Cambio compatible:
  operaciones y esquema nuevos; la ruta solo existe si el despliegue define sus
  dos secretos.

## 0.34.0 · 2026-10-10

### Agregado

- `POST /private/integrations/google-calendar/sync` (`syncGoogleCalendarNow`,
  «Sincronizar ahora»), `DEC-101`, issue #324: hace vencer los cambios pendientes
  de la conexión y reintenta los fallidos; no llama a Google ni toca citas.
- `pendingSyncJobs` y `failedSyncJobs` en `GoogleCalendarConnectionResponse`
  (obligatorios en la respuesta): permiten mostrar «Sincronizando» y ofrecer el
  reintento. Cambio compatible: agrega propiedades a respuestas con
  `additionalProperties: false` que el cliente del repositorio actualiza en el
  mismo cambio.

## 0.33.0 · 2026-10-09

### Agregado

- Etiqueta `Integrations` y las operaciones de la conexión del barbero con su
  Google Calendar (`DEC-099`, `DEC-102`, issue #323): `GET`/`PATCH`/`DELETE
  /private/integrations/google-calendar` (`getGoogleCalendarConnection`,
  `updateGoogleCalendarReminder`, `disconnectGoogleCalendar`), `POST .../connect`
  (`startGoogleCalendarConnection`, devuelve la URL de consentimiento) y `POST
  .../callback` (`completeGoogleCalendarConnection`, la pantalla de retorno del
  frontend reenvía `state` y `code`; responde `connected`, `denied` o `failed`). Actúan
  sobre el barbero vinculado al usuario autenticado y nunca aceptan un
  identificador de barbero, usuario ni barbería; ninguna respuesta lleva tokens,
  secretos, el código OAuth ni el `state`. Cambio compatible: operaciones y
  esquemas nuevos.

## 0.32.0 · 2026-10-09

### Agregado

- `GET`, `PUT` y `DELETE /private/me/barber` (`getMyBarber`, `linkMyBarber`,
  `unlinkMyBarber`), `DEC-100`, issue #322: el usuario autenticado consulta,
  declara y quita cuál barbero es él. Actúa siempre sobre el principal de la
  sesión y el cuerpo (`LinkMyBarberRequest`) solo lleva `barberId`, nunca un
  identificador de usuario. `409` si el barbero ya pertenece a otro usuario.
  Cambio compatible: operaciones nuevas; `BarberResponse` no cambia y sigue sin
  exponer `staffUserId`.

## 0.31.0 · 2026-10-08

### Agregado

- Esquema `PublicVocabulary` (`businessTerm`, `businessTermGender`,
  `professionalTerm`, `professionalTermPlural`, `professionalTermGender`) y
  propiedad obligatoria `vocabulary` en las respuestas `PublicBarbershopProfile`
  (`GET /public/barbershops/{slug}`) y `CustomerAppointmentResponse`
  (`GET /customer/appointments/{token}`), `DEC-119`, issue #309. La reserva
  pública y el acceso al turno nombran al negocio y a su profesional con la
  palabra que la barbería configuró (`DEC-110`). Cambio compatible: solo agrega
  una propiedad a respuestas con `additionalProperties: false` que el cliente
  del repositorio actualiza en el mismo cambio; no expone el acento ni el
  perfil del panel.

## 0.30.1 · 2026-10-08

### Cambiado (comportamiento, no forma del contrato)

- El slug que se genera pasa de `<nombre>-<código de 6>` a
  `<nombre><código de 8>` sin guiones, p. ej. `mateobarberok7x2m9q4`
  (`DEC-118`, issue #306). Mismo patrón `barbershop_public_slug_ck`, así que el
  esquema `PublicLinkResponse` no cambia salvo su descripción y ejemplo. Los
  slugs ya generados se conservan y siguen resolviendo.

## 0.30.0 · 2026-10-08

### Agregado

- `GET /private/settings/public-link` (`operationId: getPublicLink`, tag
  `Settings`, `DEC-117`, issue #304): enlace público de reservas de la
  barbería de la sesión, `{ "slug": "corte-fino-k7x2m9" }`. Si la barbería aún
  no tiene enlace, la primera lectura lo genera y las siguientes devuelven el
  mismo. Respuesta con `Cache-Control: no-store`. Cambio compatible: es una
  operación nueva; no cambia ninguna otra.

### Cambiado (comportamiento, no forma del contrato)

- El slug que se genera al guardar `PUT /private/settings/barbershop` o al
  leer el enlace pasa de `<nombre>`, `<nombre>-2`, … a
  `<nombre>-<código aleatorio de 6>` (`DEC-117`, sustituye el sufijo numérico
  de `DEC-082`). Los slugs ya existentes no cambian y siguen resolviendo en
  `/public/barbershops/{slug}`.

## 0.29.0 · 2026-10-04

### Cambiado

- `DELETE /private/barbers/{barberId}/services/{serviceId}` deja de responder
  `409` cuando la asignación es la última de un servicio activo (`DEC-114`,
  que sustituye a `DEC-068`): se puede retirar a cualquier barbero y el
  servicio queda sin asignaciones, sin ofrecerse al público hasta que se
  asigne otro. Se elimina la response `LastActiveAssignmentConflictProblem`.
  Consumidor afectado: la pantalla «Servicios por barbero», que ya no trata
  ese `409`. El resto de respuestas (`204`, `401`, `404`, `500`) no cambia y
  repetir la operación sigue respondiendo `404`.

## 0.28.0 · 2026-10-04

### Agregado

- `panelProfile` (`shop` | `solo`, `DEC-115`, issue #294) en `BrandResponse`
  (siempre presente) y en `UpdateBrandRequest` (optativo): perfil del panel de
  la barbería. `solo` es el panel de un barbero individual, sin gestión de
  equipo ni selector de barbero; `shop`, el valor inicial, es el panel de
  siempre. Es presentación pura: no limita cuántos barberos existen. Cambio
  compatible: si `PATCH /private/settings/brand` omite el campo, el perfil
  guardado no cambia; un valor fuera de la lista responde `422` sin escribir.

## 0.27.0 · 2026-10-03

### Agregado

- `GET` y `PATCH /private/settings/brand` (`operationId: getBrand`,
  `updateBrand`, tag `Settings`, `DEC-110`, issue #292): marca y vocabulario
  de la barbería. Seis campos siempre presentes: `accent` (lista cerrada
  `brass`, `emerald`, `sapphire`, `ruby`, `amethyst`, `copper`, nunca un
  color libre), `businessTerm`, `professionalTerm` y `professionalTermPlural`
  (2 a 30 caracteres, solo letras, espacios, guion o apóstrofo; el servidor
  los recorta, colapsa y pasa a minúsculas) y los géneros gramaticales
  `businessTermGender` y `professionalTermGender` (`masculine` o
  `feminine`). Un valor inválido responde `422` sin escribir. Recurso propio:
  `BarbershopSettingsResponse` conserva sus cuatro campos (`CA-020-07`). Sin
  `If-Match`: la última escritura gana. Una barbería que nunca lo cambió lee
  los valores iniciales, idénticos a la interfaz anterior.

## 0.26.0 · 2026-10-02

- DEC-107 / #288: `GET /private/barbers` añade modo optativo `page`/`pageSize` y metadatos `page`, `pageSize`, `total`, `totalPages`; conserva el modo cursor existente. Mezclar modos o parámetros numerados inválidos produce 400.

## [0.25.0] - 2026-09-30

### Agregado

- `PUT`, `GET` y `DELETE /private/barbers/{barberId}/photo`
  (`operationId: putBarberPhoto`, `getBarberPhoto`, `deleteBarberPhoto`,
  tag `Staff`, `DEC-104`): fotografía opcional de cada barbero. El `PUT` recibe
  la imagen binaria (`image/jpeg` o `image/png`, máximo 512 KiB, entre 64 y
  1024 px por lado; el formato se decide por los bytes, no por la cabecera) y
  responde el barbero con su nuevo `photoUpdatedAt`; el `GET` sirve los bytes
  con `ETag` y responde `304` a `If-None-Match`; el `DELETE` elimina la imagen
  y es idempotente (`204` también sin fotografía). Sin `Idempotency-Key`: el
  `PUT` reemplaza y es idempotente por naturaleza. Primer contenido binario
  del contrato: caso aprobado por el propietario el 2026-09-30 (excepción
  documentada en `DEC-104` a "archivos o contenido binario solo cuando exista
  un caso aprobado", `nava-docs/agenda/06-api/estandar-openapi.md` §10).

### Modificado (compatible)

- `BarberResponse` gana `photoUpdatedAt` (`date-time` o `null`, obligatorio):
  `null` mientras el barbero no tiene fotografía, y su versión cuando existe.
  Lo devuelven `GET`/`POST`/`PATCH` de `/private/barbers` y el listado. Un
  cliente que lo ignora sigue funcionando: el resto de campos no cambia.

## [0.24.0] - 2026-09-28

### Modificado (incompatible)

- `GET /private/services` (`operationId: listServices`, `HU-022`,
  `CA-022-01`, `DEC-103`): pasa de paginación por cursor a paginación por
  número de página. Los parámetros `cursor`/`limit` se reemplazan por
  `page`/`pageSize`; se agrega `search` (filtro opcional por nombre,
  coincidencia parcial insensible a mayúsculas). La respuesta reemplaza
  `nextCursor` por `page`, `pageSize`, `total` y `totalPages`. Excepción
  explícita del propietario a `nava-docs/agenda/06-api/estandar-openapi.md` §6.10
  ("listas potencialmente crecientes usan paginación por cursor"), acotada
  a este único endpoint: el panel privado necesita un paginador numerado
  con total exacto para su tabla de servicios, algo que un cursor opaco no
  puede representar sin una consulta `COUNT` aparte de todos modos. Ningún
  otro endpoint de listado del contrato cambia (`BarberListResponse`,
  `AssignmentListResponse`, etc. conservan cursor sin cambios). Consumidor
  único: `apps/web` (módulo `catalog`), migrado en el mismo cambio.

## [0.23.0] - 2026-09-19

### Modificado (compatible)

- `POST /public/auth/recovery/request` (`operationId: requestRecovery`,
  `HU-008`, `CA-008-01`, `CA-008-11`): con el canal `email` se envía el código
  a toda cuenta activa con ese correo, aunque no tenga teléfono o su teléfono
  no esté verificado (`DEC-094`); con `whatsapp` se mantiene el número
  verificado con coincidencia única (`DEC-093`). No cambian el esquema, los
  códigos de estado ni la respuesta `202` idéntica de `DEC-065`: solo se
  amplía el conjunto de cuentas a las que llega el código por correo.

## [0.22.0] - 2026-09-19

### Modificado (incompatible)

- `POST /public/auth/recovery/request`, `/verify` y `/reset-password`
  (`operationId: requestRecovery`, `verifyRecovery`,
  `resetPasswordWithRecoveryToken`, `HU-008`, `CA-008-01`, `CA-008-09`,
  `CA-008-10`): el cuerpo pasa de `{email}` a `{channel, email | phone}`,
  cerrado por canal (`DEC-092`, `DEC-093`). `channel` es `email` o
  `whatsapp`; `email` es obligatorio con `email` y `phone` (E.164) con
  `whatsapp`, y el campo del otro canal no se admite. El código se entrega
  únicamente por el canal elegido, sin respaldo por el otro; los pasos 2 y 3
  reutilizan el mismo canal y valor. La respuesta `202` sigue siendo idéntica
  exista o no la cuenta y sea o no el número ambiguo entre barberías
  (`DEC-065`). Cambio incompatible interno: la pantalla `HU-011` y la API se
  entregan juntas, sin otros consumidores.

## [0.21.0] - 2026-09-15

### Agregado

- `POST /public/barbershops/{slug}/services/{serviceId}/barbers/{barberId}/appointments`
  (`operationId: confirmPublicAppointment`, `CA-097-01` a `CA-097-07`, tag
  `PublicBooking`): confirmación pública concurrente e idempotente (`HU-097`,
  T1 pública), protegida con `Idempotency-Key` (`RN-IDE-01`, `DEC-043`).
  Revalida barbería/servicio/asignación, jornada, bloqueos y política de
  reserva vigentes contra PostgreSQL real antes de persistir (`CA-097-02`);
  la restricción de exclusión de PostgreSQL (`RN-CON-03`) es la última
  defensa contra una carrera entre confirmaciones simultáneas por la misma
  franja (`RN-CON-01`, `RN-CON-02`). Reconcilia el cliente por teléfono y
  correo (`DEC-085`), emite el token de acceso al turno
  (`appointment_access_token`, 256 bits, hash SHA-256, vigencia 90 días,
  `DEC-089`) dentro de la misma transacción atómica, y envía un único
  correo de confirmación síncrono con el enlace de acceso (Resend,
  `DEC-091`). `201` (`ConfirmedPublicAppointmentResponse`, con
  `accessToken` en claro una única vez), `400`, `404` (mismo criterio
  uniforme que `CA-090-02`/`CA-092-03`), `409` (`slot-conflict` con hasta 3
  `alternatives` cronológicamente cercanas, `RN-CON-05`/`DEC-090`, o los
  conflictos de idempotencia ya conocidos), `422`, `500`.

## [0.20.0] - 2026-09-11

### Agregado

- `GET /public/barbershops/{slug}/services` (`operationId:
  listPublicServices`, `CA-091-01` a `CA-091-03`, tag `PublicBooking`):
  catálogo público de servicios (`HU-091`). Lista paginada por cursor de los
  servicios ACTIVOS con al menos una asignación vigente a un barbero de la
  barbería resuelta por el mismo `slug` de `GET /public/barbershops/{slug}`
  (misma resolución sin sesión, mismo `404` uniforme para forma inválida,
  desconocida o no publicable). Proyección mínima:
  `PublicServiceResponse` (`id`, `name`, `description`, `durationMinutes`,
  `price`, `currency`) — nunca estado de ciclo de vida, auditoría ni ningún
  identificador de tenant. Resuelve `DP-PUB-02` como `DEC-083`.

## [0.19.0] - 2026-09-11

### Agregado

- `GET /public/barbershops/{slug}` (`operationId: resolvePublicBarbershop`,
  `CA-090-01` a `CA-090-04`, tag `PublicBooking`): entrada pública de
  reservas (`HU-090`). Resuelve `slug` -el identificador del enlace
  público generado automáticamente desde el nombre de la barbería
  (`DEC-082`, resuelve `DP-PUB-01`)- a la barbería habilitada
  correspondiente, sin sesión y sin que el cliente pueda fijar
  `barbershopId` (`CA-090-03`), mediante la función `SECURITY DEFINER`
  `public_resolve_barbershop_by_slug`
  (`20260911045044_add_barbershop_public_slug.sql`). Un `slug` mal
  formado, desconocido o de una barbería no publicable produce
  EXACTAMENTE la misma respuesta `404` uniforme (`CA-090-02`, `RN-TEN-01`).
  `200`, `404`, `500`.

## [0.18.0] - 2026-09-10

### Agregado

- `POST /private/appointments/{appointmentId}/complete` (`operationId:
  completeAppointment`) y `POST /private/appointments/{appointmentId}/no-show`
  (`operationId: markAppointmentNoShow`) (`CA-067-01` a `CA-067-08`): `T4`
  manual y `T7` (`HU-067`), cierran una cita `confirmed` cuyo `starts_at` ya
  pasó según el reloj del servidor como `completed` o `no_show`
  respectivamente, insertando un único evento (`appointment_completed` o
  `appointment_no_show`) dentro de la misma transacción que la
  actualización de estado. Antes de `starts_at` responden `422` sin
  persistir nada, ni siquiera una reclamación de idempotencia
  (`CA-067-03`). Protegidas con `Idempotency-Key` (`RN-IDE-01`, `DEC-043`)
  y con la precondición `If-Match` (el `versionToken` de `HU-064`). Sin
  cuerpo de solicitud. Repetir el mismo resultado es un no-op exitoso sin
  duplicar el evento; el resultado contrario o cualquier otro estado
  terminal responde `409` orientando a la futura corrección `T8`
  (`CA-067-05`). `200`, `400`, `401`, `404`, `409`
  (versión/estado/idempotencia, códigos distinguibles), `422`, `500`.

## [0.17.0] - 2026-09-10

### Agregado

- `POST /private/appointments/{appointmentId}/cancel` (`operationId:
  cancelAppointmentByBarber`, `CA-066-01` a `CA-066-08`): T6 (`HU-066`),
  cancela una cita `confirmed` en cualquier momento (sin ventana temporal),
  cambiándola a `cancelled_by_barber` e insertando un único evento
  `appointment_cancelled_by_barber`, protegida con `Idempotency-Key`
  (`RN-IDE-01`, `DEC-043`) y con la precondición `If-Match` (el
  `versionToken` de `HU-064`). Sin cuerpo de solicitud. Repetir la
  cancelación sobre una cita ya `cancelled_by_barber` es un no-op exitoso
  sin duplicar el evento (`CA-066-04`); cualquier otro estado terminal
  responde `409`. `200`, `400`, `401`, `404`, `409`
  (versión/estado/idempotencia, códigos distinguibles), `500`.

## [0.16.0] - 2026-09-01

### Agregado

- `POST /private/appointments/{appointmentId}/reschedule` (`operationId:
  rescheduleAppointment`, `CA-065-01` a `CA-065-08`): T2 (`HU-065`), mueve
  el intervalo de una cita `confirmed` a un nuevo inicio futuro, protegida
  con `Idempotency-Key` (`RN-IDE-01`, `DEC-043`) y con la precondición
  `If-Match` (el `versionToken` de `HU-064`). Un bloqueo vigente en el
  nuevo intervalo rechaza con el mismo `409` que un cruce de citas
  (`DEC-076`); un intervalo idéntico es un no-op exitoso. `200`, `400`,
  `401`, `404`, `409` (agenda/versión/estado/idempotencia, códigos
  distinguibles), `422`, `500`.

## [0.15.0] - 2026-09-01

### Agregado

- `GET /private/appointments/{appointmentId}` (`operationId:
  getAppointmentDetail`, `CA-064-01` a `CA-064-04`): detalle completo de un
  turno (`HU-064`), incluidos contacto y nota (solo visibles aquí, nunca en
  la agenda diaria). Nunca incluye `customerId`, ningún identificador de
  actor, `barbershopId` ni `updatedAt` crudo; `versionToken` es el único
  dato de concurrencia expuesto, opaco. `200`, `401`, `404`, `500`.
- `GET /private/appointments/{appointmentId}/history` (`operationId:
  listAppointmentHistory`, `CA-064-05`): historial inmutable paginado por
  cursor (`HU-060`, `HU-064`), orden estable por instante y luego por
  identificador. Cada entrada trae `actorLabel`, un nombre visible seguro
  (nunca correo ni identificador de actor). `200`, `400`, `401`, `404`,
  `500`.

## [0.14.0] - 2026-08-29

### Agregado

- `GET /private/barbers/{barberId}/appointments/daily-agenda`
  (`operationId: listDailyAgenda`, `CA-062-01` a `CA-062-07`): agenda
  diaria de lectura de un único barbero (`HU-062`), calculada en la zona
  IANA de la barbería. La ruta exige `barberId` explícito, sin vista
  consolidada de varios barberos (`DEC-074`); un turno que cruza
  medianoche aparece en cada agenda diaria cuyo rango interseca su
  intervalo (`DEC-075`). Respuesta mínima sin teléfono, correo, nota ni
  `customerId` (`CA-062-05`). `200`, `400`, `401`, `404`, `500`.

## [0.13.0] - 2026-08-27

### Agregado

- `POST /private/appointments` (`operationId: createManualAppointment`,
  `CA-061-01` a `CA-061-08`): alta de un turno manual `confirmed` a
  partir de un turno recibido por teléfono, WhatsApp o en persona
  (`HU-061`), protegida con `Idempotency-Key` (`RN-IDE-01`, `DEC-043`).
  Sin anticipación mínima ni ventana máxima (`RN-DIS-04`, `DEC-005`,
  `DEC-018`); el servicio debe estar activo y asignado al barbero elegido
  (`DEC-072`); un cruce con otra cita (`RN-CON-01`) o con un bloqueo
  vigente (`DEC-073`) responde `409`. El cliente se reconcilia por
  teléfono o correo (`DEC-045`, `DEC-046`, `DEC-071`). `201`, `400`,
  `401`, `404`, `409` (idempotencia o conflicto), `422`, `500`.

## [0.12.0] - 2026-08-25

### Agregado

- `GET`/`PATCH /private/barbers/{barberId}/holiday-calendar`
  (`operationId: getHolidayCalendar`/`updateHolidayCalendar`,
  `CA-041-01`, `CA-041-02`): interruptor de calendario colombiano de
  festivos por barbero. `200`, `400`, `401`, `404`, `500`.
- `GET /private/barbers/{barberId}/schedule-exceptions`
  (`operationId: listScheduleExceptions`, `CA-041-04`, `CA-041-05`): lista
  paginada por cursor de excepciones de jornada, ordenada por fecha
  efectiva. `200`, `400`, `401`, `404`, `500`.
- `POST /private/barbers/{barberId}/schedule-exceptions`
  (`operationId: createScheduleException`, `CA-041-04`, `CA-041-05`): alta
  de una excepción (día cerrado o abierto con tramos), protegida con
  `Idempotency-Key` (`RN-IDE-01`, `DEC-043`). Una excepción ya existente
  para esa fecha, o tramos que se solapan entre sí, responden `409`
  (`code: conflict`). `201`, `400`, `401`, `404`, `409` (idempotencia o
  conflicto), `422`, `500`.
- `GET /private/barbers/{barberId}/schedule-exceptions/{exceptionId}`
  (`operationId: getScheduleException`, `CA-041-06`). `200`, `401`,
  `404`, `500`.
- `PATCH /private/barbers/{barberId}/schedule-exceptions/{exceptionId}`
  (`operationId: updateScheduleException`, `CA-041-04`, `CA-041-05`,
  `CA-041-06`): reemplaza la excepción completa. `200`, `400`, `401`,
  `404`, `409`, `422`, `500`.
- `DELETE /private/barbers/{barberId}/schedule-exceptions/{exceptionId}`
  (`operationId: deleteScheduleException`, `CA-041-06`): retiro físico;
  reintentar tras un `404` es seguro. `204`, `401`, `404`, `500`.
- `GET /private/schedule/colombian-holidays`
  (`operationId: listColombianHolidays`): festivos colombianos de un año
  calendario, calculados de forma determinista (Ley 51 de 1983, "Ley
  Emiliani"), sin tabla ni dependencia nueva. `200`, `400`, `401`, `500`.

No mezcla con horario semanal (`working-hours`, `HU-040`) ni con bloqueos
(`HU-042`). La precedencia de resolución (excepción manual >
festivo automático > horario semanal) vive en un puerto interno de Go, sin
endpoint propio: la disponibilidad (B4) lo consumirá cuando exista.

## [0.11.0] - 2026-08-25

### Agregado

- Tag `Schedule` (HU-040): horario laboral recurrente de cada barbero.
- `GET /private/barbers/{barberId}/working-hours`
  (`operationId: listWorkingHours`, `CA-040-01`): lista paginada por cursor
  de los tramos del barbero de la ruta, ordenada por día ISO y hora de
  inicio. `200` (`WorkingHourListResponse`), `400`, `401`, `404`, `500`.
- `POST /private/barbers/{barberId}/working-hours`
  (`operationId: createWorkingHour`, `CA-040-02`, `CA-040-03`,
  `CA-040-04`): alta de un tramo, protegida con `Idempotency-Key`
  (`RN-IDE-01`, `DEC-043`). Un tramo cuyo `startsTime` + `durationMinutes`
  cruza medianoche es válido (`DEC-020`). Un solape o una hora de inicio
  repetida con otro tramo del mismo barbero y día responde `409`
  (`code: conflict`). `201` (`WorkingHourResponse`), `400`, `401`, `404`,
  `409` (idempotencia o solape), `422`, `500`.
- `GET /private/barbers/{barberId}/working-hours/{workingHourId}`
  (`operationId: getWorkingHour`, `CA-040-05`): lectura individual; un
  tramo inexistente, de otro barbero o de otra barbería responde `404`.
  `200`, `401`, `404`, `500`.
- `PATCH /private/barbers/{barberId}/working-hours/{workingHourId}`
  (`operationId: updateWorkingHour`, `CA-040-04`, `CA-040-05`): reemplaza
  el intervalo completo del tramo (`isoWeekday`, `startsTime`,
  `durationMinutes` obligatorios). `200`, `400`, `401`, `404`, `409`,
  `422`, `500`.
- `DELETE /private/barbers/{barberId}/working-hours/{workingHourId}`
  (`operationId: deleteWorkingHour`, `CA-040-05`): retiro físico
  (`working_hour` no tiene eliminación lógica); reintentar tras un `404` es
  seguro. `204`, `401`, `404`, `500`.

No mezcla con excepciones por fecha/festivos (`HU-041`) ni con bloqueos
(`HU-042`): sus operaciones llegan con sus propias historias. `CT-008` se
resolvió como `DEC-070` antes de esta migración: las FK del modelo físico
de B2 usan `ON DELETE RESTRICT`, no `CASCADE`.

## [0.10.0] - 2026-08-25

### Agregado

- `GET /private/services/{serviceId}/deactivation-impact` (HU-024,
  `operationId: getServiceDeactivationImpact`, `CA-024-01`): previsualiza el
  impacto real de desactivar el servicio, calculado en el momento de la
  solicitud. Siempre `0` en B1 (`DEC-069`): `appointment` no existe todavía
  en la cadena migrada. `200` (`ServiceDeactivationImpactResponse`), `401`,
  `404`, `500`.
- `POST /private/services/{serviceId}/deactivate`
  (`operationId: deactivateService`, `CA-024-02`, `CA-024-03`, `CA-024-04`):
  transición activo → inactivo, protegida con `Idempotency-Key`
  (`RN-IDE-01`, `DEC-043`). Vuelve a consultar el impacto real dentro de la
  misma operación, sin bloqueo optimista (`DEC-069`). Un servicio ya
  inactivo con una clave nueva responde `409` (`code: conflict`,
  transición inválida). `200` (`ServiceDeactivationResponse`), `400`, `401`,
  `404`, `409` (idempotencia u transición inválida), `500`.
- `POST /private/services/{serviceId}/reactivate`
  (`operationId: reactivateService`, `CA-024-05`): transición inactivo →
  activo, misma protección de idempotencia; nunca crea otra fila ni altera
  duración, precio o asignaciones. Un servicio ya activo con una clave nueva
  responde `409`. `200` (`ServiceResponse`), `400`, `401`, `404`, `409`,
  `500`.
- `ServiceResponse` gana `isActive`/`deactivatedAt`, de solo lectura
  (`CA-024-02`, `CA-024-05`): ningún endpoint de HU-022 (`create`/`update`)
  los acepta como entrada; solo cambian mediante las dos operaciones
  anteriores.
- Esquemas `ServiceDeactivationImpactResponse`, `ServiceDeactivationResponse`.
- Responses `ServiceDeactivationImpact`, `ServiceDeactivated`,
  `ServiceReactivated`.
- Tag `Catalog` ampliado para cubrir también el ciclo de vida de servicios.

## [0.9.0] - 2026-08-24

### Agregado

- `GET /private/barbers/{barberId}/services` (HU-023,
  `operationId: listBarberServices`): lista paginada por cursor de los
  servicios asignados a un barbero de la barbería activa. Un `barberId`
  inexistente o de otra barbería responde `404` uniforme (`RN-TEN-01`).
  `200` (`AssignmentListResponse`), `400`, `401`, `404`, `500`.
- `PUT /private/barbers/{barberId}/services/{serviceId}`
  (`operationId: assignServiceToBarber`): asigna un servicio a un barbero.
  Semántica HTTP naturalmente repetible (sin `Idempotency-Key`): repetir la
  misma operación no crea una segunda fila (`CA-023-02`), responde `200` en
  vez de `201` conservando el `createdAt` original. Un mismo servicio puede
  asignarse a varios barberos (`CA-023-03`). Un `barberId`/`serviceId`
  ajeno o inexistente responde el mismo `404` uniforme (`CA-023-04`).
  `200`/`201` (`AssignmentResponse` + `Location`), `401`, `404`, `500`.
- `DELETE /private/barbers/{barberId}/services/{serviceId}`
  (`operationId: unassignServiceFromBarber`): retira la asignación.
  Retirar la última asignación ACTIVA de un servicio ACTIVO se rechaza con
  `409` (`DEC-068`, `code: conflict`); nunca borra al barbero, al servicio
  ni una cita. `204`, `401`, `404`, `409`, `500`.
- Esquemas `AssignmentResponse`, `AssignmentListResponse`: exactamente
  `barberId`, `serviceId`, `createdAt` (`CA-023-07`) — nunca nombre,
  duración, precio ni estado del barbero o del servicio.
- Responses `AssignmentListSuccess`, `AssignmentAssigned`,
  `AssignmentUnassigned`, `LastActiveAssignmentConflictProblem` (nuevo uso
  de `code: conflict` sobre esta relación, `DEC-068`).
- Tag `Catalog` ampliado para cubrir también la asignación de servicios a
  barberos.

## [0.8.0] - 2026-08-24

### Agregado

- `GET /private/services` (HU-022, `operationId: listServices`): lista
  paginada por cursor de los servicios del catálogo de la barbería activa.
  `200` (`ServiceListResponse`), `400` (cursor/limit inválido), `401`,
  `500`.
- `POST /private/services` (`operationId: createService`): alta de un
  servicio, protegida con `Idempotency-Key` (`RN-IDE-01`, `DEC-043`).
  `201` (`ServiceResponse` + `Location`), `400`, `401`, `409` (conflicto u
  operación en curso de idempotencia, `code: idempotency-conflict`/
  `idempotency-locked`; o nombre ya usado por otro servicio activo de la
  misma barbería, `code: conflict`, `DEC-067`), `422` (nombre/descripción/
  duración/precio inválidos), `500`.
- `GET /private/services/{serviceId}` (`operationId: getService`): lectura
  individual; un identificador inexistente o de otra barbería responde el
  mismo `404` (`CA-022-06`, `RN-TEN-01`).
- `PATCH /private/services/{serviceId}` (`operationId: updateService`):
  edición parcial de `name`/`description`/`durationMinutes`/`price`;
  rechaza objetos vacíos y campos desconocidos (nunca `isActive`,
  `currency`, asignaciones a barberos ni alcance de propagación hacia una
  cita, `RN-SER-04`). `200`, `400`, `401`, `404`, `409` (nombre duplicado),
  `422`, `500`.
- Esquemas `ServiceResponse`, `ServiceListResponse`, `CreateServiceRequest`,
  `UpdateServiceRequest`. `price` viaja como string decimal exacto;
  `currency` siempre `"COP"` (`DEC-067`), informativo, nunca aceptado como
  entrada.
- Responses `ServiceListSuccess`, `ServiceSuccess`, `ServiceCreated`,
  `ServiceUpdated`, `ServiceValidationProblem`, `ServiceConflictProblem`
  (nuevo problem type `conflict`, distinto de `idempotency-conflict`).
- Tag `Catalog`.

## [0.7.0] - 2026-08-23

### Agregado

- `GET /private/barbers` (HU-021, `operationId: listBarbers`): lista
  paginada por cursor de los barberos de la barbería activa. `200`
  (`BarberListResponse`), `400` (cursor/limit inválido), `401`, `500`.
- `POST /private/barbers` (`operationId: createBarber`): alta de un barbero,
  protegida con `Idempotency-Key` (`RN-IDE-01`, `DEC-043`). `201`
  (`BarberResponse` + `Location`), `400`, `401`, `409` (conflicto u
  operación en curso de idempotencia), `422` (nombre vacío/solo
  espacios/mayor de 120 caracteres), `500`. No impone unicidad de
  `fullName`.
- `GET /private/barbers/{barberId}` (`operationId: getBarber`): lectura
  individual; un identificador inexistente o de otra barbería responde el
  mismo `404` (`CA-021-05`, `RN-TEN-01`).
- `PATCH /private/barbers/{barberId}` (`operationId: renameBarber`):
  renombrado limitado a `fullName`; rechaza objetos vacíos y campos
  desconocidos (nunca `active`, `deletedAt`, `sortOrder`, `staffUserId`,
  servicios ni horarios, `DEC-047`). `200`, `400`, `401`, `404`, `422`,
  `500`.
- Esquemas `BarberResponse`, `BarberListResponse`, `CreateBarberRequest`,
  `UpdateBarberRequest`.
- Responses `BarberListSuccess`, `BarberSuccess`, `BarberCreated`,
  `BarberUpdated`, `BarberValidationProblem`.
- Header `Location` (componente compartido, primer uso de un `201` en este
  contrato).
- Tag `Staff`.

## [0.6.0] - 2026-08-23

### Agregado

- `GET /private/settings/barbershop` (HU-020, `operationId:
  getBarbershopSettings`): lectura autenticada de la configuración básica
  de la barbería activa (`name`, `timezone`, `contactEmail`,
  `contactPhone`). `200` (`BarbershopSettingsResponse`), `401`, `404`
  defensivo, `500`.
- `PATCH /private/settings/barbershop` (`operationId:
  updateBarbershopSettings`): actualiza los mismos cuatro campos.
  `barbershopId` nunca es un campo aceptado (`CA-020-05`). `200`
  (representación canónica guardada), `400` (JSON/campo desconocido),
  `401`, `404` defensivo, `422` (validación de campo, incluida zona IANA no
  reconocida, `CA-020-03`), `500`.
- Esquemas `BarbershopSettingsResponse`, `UpdateBarbershopSettingsRequest`.
- Responses `BarbershopSettingsSuccess`, `BarbershopSettingsUpdated`,
  `BarbershopSettingsValidationProblem`.
- Tag `Settings`.

## [0.5.0] - 2026-08-17

### Agregado

- `POST /public/auth/recovery/request` (`operationId: requestRecovery`,
  `DEC-064`/`DEC-065`/`DEC-066`): solicita el código de recuperación de
  acceso. Siempre `202` (`RecoveryRequestAcceptedResponse`), sin destino,
  exista o no la cuenta (no enumeración, `CA-008-01`).
- `POST /public/auth/recovery/verify` (`operationId: verifyRecovery`,
  `DEC-064`/`DEC-065`): verifica el código de 6 dígitos. `200` en éxito
  (`RecoveryVerifyResponse`: token de reinicio de un solo uso + destino
  enmascarado, `CA-008-06`); `401` uniforme para código incorrecto, vencido,
  agotado o cuenta inexistente.
- `POST /public/auth/recovery/reset-password`
  (`operationId: resetPasswordWithRecoveryToken`, `DEC-063`/`DEC-064`):
  establece la contraseña nueva con el token de reinicio. `204` en éxito
  (revoca todas las sesiones activas, `CA-008-05`); `401` uniforme para
  token inválido/vencido/reutilizado; `422` si la contraseña incumple la
  política de `DEC-063`.

## [0.4.0] - 2026-08-17

### Agregado

- `429` en `POST /public/auth/login` (HU-007, `DEC-061`/`DEC-062`): la sexta
  solicitud desde la misma IP dentro de la ventana de 15 minutos, y
  cualquier otra mientras el escalamiento siga vigente, responde
  `ChallengeRequiredProblem` (`code: challenge-required`, cabecera
  `Retry-After`) sin evaluar la contraseña.
- `POST /public/auth/challenge` (`operationId: requestPhoneChallenge`,
  `DEC-062`): solicita el código del reto telefónico. Siempre `202`
  (`ChallengeAcceptedResponse`), exista o no la cuenta (no enumeración).
- `POST /public/auth/challenge/verify` (`operationId: verifyPhoneChallenge`,
  `DEC-062`): verifica el código de 6 dígitos. `204` en éxito (limpia el
  escalamiento de la IP); `401` uniforme (`UnauthorizedProblem`) para código
  incorrecto, vencido, agotado o cuenta inexistente.
- Esquemas `ChallengeRequest`, `ChallengeVerifyRequest`,
  `ChallengeAcceptedResponse`. Responses `ChallengeAccepted`,
  `ChallengeVerifySuccess`, `ChallengeRequiredProblem`. Header `Retry-After`.

## [0.3.0] - 2026-08-17

### Agregado

- `GET /private/auth/session` (HU-012, `operationId: getSessionContext`,
  `DEC-060`): lectura no destructiva del contexto de sesión vigente, con
  seguridad `SessionCookie`. Respuesta `200` (`SessionContextResponse`):
  `barbershop.id`/`barbershop.name` y `expiresAt`, sin `Set-Cookie` (no
  emite ni modifica la cookie, a diferencia de login/logout). Errores `401`
  (sesión ausente/inválida/vencida/revocada, mismo `UnauthorizedProblem`
  uniforme que logout), `500`.
- Esquema `SessionContextResponse`.
- Response `SessionContextSuccess`.

### Nota

- Este registro no documenta la adición de `POST /private/auth/logout`
  (HU-006) como una versión propia: quedó dentro de la entrada `0.2.0` de
  abajo aunque `openapi.yaml` ya reflejaba `version: 0.2.0` desde antes de
  esa operación. Se detectó al preparar esta entrada; se deja constancia
  aquí en vez de reescribir el historial de una versión ya publicada.

## [0.2.0] - 2026-08-13

### Agregado

- `POST /public/auth/login` (HU-005, `operationId: loginWithPassword`):
  inicio de sesión con correo y contraseña, sin seguridad (`security: []`,
  `DEC-055`). Respuesta `200` sin secretos (`LoginResponse`, solo
  `expiresAt`); la sesión se fija en `Set-Cookie`, documentada sin su valor
  funcional. Errores `400` (JSON/campo desconocido), `401` (credenciales
  inválidas, unificado para correo inexistente/contraseña
  incorrecta/usuario inactivo), `422` (validación de campo), `500`.
- Esquemas `LoginRequest`, `LoginResponse`.
- Responses `LoginSuccess`, `UnauthorizedProblem`, `ValidationProblem`.
- Header `Set-Cookie` (`SetCookieSession.yaml`).
- Esquema de seguridad `SessionCookie` (`components/security-schemes/`), sin
  registrar todavía en `openapi.yaml` porque ninguna operación lo referencia
  aún (HU-006 lo activa junto con la primera operación privada real).
- Tag `Auth`.

## [0.1.0] - 2026-08-07

`openapi.yaml` existe como documento de entrada sin operaciones (HU-003).
