package publicbooking

import (
	"context"
	"time"

	"nava-agenda/internal/platform/idempotency"
)

// Repository es el puerto de resolución pública del módulo. El núcleo no
// importa internal/platform/database ni pgx (CA-002-06): postgres/ traduce
// entre este contrato y database.DB, exactamente igual que shops.Repository.
type Repository interface {
	// ResolveBySlug resuelve slug (ya recortado, dentro de MaxSlugLength) a
	// el negocio público correspondiente. found=false cubre un slug con
	// forma inválida, inexistente o de un negocio no publicable
	// (public_slug NULL): las tres causas son indistinguibles a propósito
	// (CA-090-02, RN-TEN-01) y se resuelven en UNA sola llamada mediante
	// public_resolve_business_by_slug + la lectura tenant-aware
	// subsiguiente, sin que el llamador pueda fijar ni inferir
	// businessId.
	ResolveBySlug(ctx context.Context, slug string) (profile BusinessProfile, found bool, err error)

	// ListPublicServices resuelve slug (ya recortado, dentro de
	// MaxSlugLength) EXACTAMENTE como ResolveBySlug -mismo
	// public_resolve_business_by_slug, misma indistinción entre forma
	// inválida/desconocido/no publicable- y, si resuelve, lee una página de
	// los servicios ACTIVOS con al menos una asignación vigente (HU-091,
	// CA-091-01) de ese negocio, ordenada por (created_at, id). cursor es
	// nil para la primera página; limit ya llegó clamped al rango
	// [MinServiceListLimit, MaxServiceListLimit] por Service.
	// businessFound=false cubre exactamente el mismo universo de causas
	// que ResolveBySlug found=false; en ese caso ListResult queda vacío. No
	// expone businessId: cada llamada vuelve a resolver por slug, igual
	// que ResolveBySlug, así que el núcleo de publicbooking nunca retiene ni
	// recibe un identificador interno entre ambas operaciones.
	ListPublicServices(ctx context.Context, slug string, cursor *ServiceCursor, limit int) (result PublicServiceListResult, businessFound bool, err error)

	// ListPublicProfessionals resuelve slug EXACTAMENTE como ResolveBySlug/
	// ListPublicServices y, si resuelve, lee los profesionales con asignación
	// vigente a serviceID (HU-092, CA-092-02) ordenados por
	// (created_at de la asignación, professional.id). serviceID ya llegó validado
	// como forma de UUID por Service (LooksLikePublicServiceID); un
	// serviceID de otro negocio, inexistente, o de un servicio inactivo
	// produce una lista vacía -NUNCA un error distinto- porque el filtro
	// tenant-aware ya lo excluye igual que "sin profesionales asignados"
	// (CA-092-03: misma respuesta uniforme, sin distinguir la causa).
	// businessFound=false cubre exactamente el mismo universo de causas
	// que ResolveBySlug found=false.
	ListPublicProfessionals(ctx context.Context, slug string, serviceID string) (result PublicProfessionalListResult, businessFound bool, err error)

	// ListPublicProfessionalsWithServices resuelve slug EXACTAMENTE como
	// ListPublicProfessionals y, si resuelve, lee en UNA sola consulta todos los
	// profesionales con al menos una asignación vigente a un servicio ACTIVO,
	// cada uno con los identificadores de esos servicios (DEC-162). Ordena
	// por (created_at del profesional, id) y los serviceIds de cada profesional por
	// (created_at del servicio, id). businessFound=false cubre
	// exactamente el mismo universo de causas que ResolveBySlug
	// found=false; un negocio sin profesionales elegibles devuelve lista vacía.
	ListPublicProfessionalsWithServices(ctx context.Context, slug string) (result PublicProfessionalServicesListResult, businessFound bool, err error)

	// GetPublicProfessionalPhoto resuelve slug como ListPublicProfessionals y lee la
	// fotografía de professionalID (DEC-127). found=false cubre, sin distinguirlas,
	// un negocio no publicable, un profesional inexistente o de otro negocio,
	// uno sin fotografía y uno sin asignación vigente a un servicio activo:
	// solo se sirve la imagen de quien la reserva pública ya muestra.
	// professionalID ya llegó validado como forma de UUID por Service.
	GetPublicProfessionalPhoto(ctx context.Context, slug string, professionalID string) (photo PublicProfessionalPhoto, found bool, err error)

	// GetPublicBusinessLogo resuelve slug como ResolveBySlug y lee el logo del negocio
	// (DEC-195). found=false cubre slug desconocido y negocio sin logo.
	GetPublicBusinessLogo(ctx context.Context, slug string) (logo PublicBusinessLogo, found bool, err error)
}

// AvailabilityRepository es el puerto de persistencia adicional que
// AvailabilityService (HU-094) necesita, deliberadamente SEPARADO de
// Repository: ResolveBySlug/ListPublicServices/ListPublicProfessionals nunca
// retienen ni reciben un identificador interno entre operaciones (mismo
// slug se vuelve a resolver cada vez), pero HU-094 sí lo necesita para
// orquestar schedule/shops/catalog -que exigen businessID, no un slug- en
// una sola operación, algo que esas tres lecturas de una sola tabla nunca
// necesitaron. Mantener este puerto separado evita que las pruebas de
// Service/ResolveBySlug tengan que conocer un identificador que nunca usan.
// El identificador que ResolveBusinessID devuelve NUNCA sale de
// AvailabilityService hacia ningún DTO ni respuesta HTTP (RN-TEN-01,
// CA-090-04): existe solo para las llamadas server-side subsiguientes
// dentro de la misma solicitud.
type AvailabilityRepository interface {
	// ResolveBusinessID resuelve slug EXACTAMENTE como
	// Repository.ResolveBySlug (misma public_resolve_business_by_slug,
	// misma indistinción de causas) pero devuelve el identificador interno
	// del negocio en vez de su perfil público.
	ResolveBusinessID(ctx context.Context, slug string) (businessID string, found bool, err error)

	// ListServiceProfessionalIDs lee, dentro de businessID, los identificadores
	// de los profesionales con asignación a serviceID cuando el servicio está
	// ACTIVO (DEC-162): los candidatos del agregado de disponibilidad por
	// servicio. serviceID ya llegó validado como forma de UUID. Un servicio
	// ajeno, inexistente o inactivo produce lista vacía, nunca un error
	// distinto. El orden no es contrato: AvailabilityService ordena el
	// resultado final por (startsAt, professionalId).
	ListServiceProfessionalIDs(ctx context.Context, businessID, serviceID string) ([]string, error)

	// ListOccupiedIntervals lee, dentro de businessID y professionalID, los
	// intervalos [starts_at, ends_at) de las citas que ocupan agenda
	// (columna generada `occupies_schedule`, RN-CON-01/RN-CAN-04: mismo
	// criterio que la restricción de exclusión de la base de datos, para
	// que el cálculo de disponibilidad nunca pueda divergir de ella) cuyo
	// intervalo interseca [from, to). starts/ends son pares paralelos
	// ordenados por starts_at.
	ListOccupiedIntervals(ctx context.Context, businessID, professionalID string, from, to time.Time) (starts []time.Time, ends []time.Time, err error)
}

// CustomerRepository es el puerto de identidad pública (HU-096) que
// ReconcilePublicCustomer necesita: buscar, dentro de businessID, si
// phone y/o email ya pertenecen a un customer existente (DEC-085, resuelve
// DP-PUB-04). Deliberadamente separado de Repository/AvailabilityRepository
// -ninguna de esas operaciones toca la tabla customer- y sin método de
// escritura: HU-096 solo define la política; HU-097 persiste dentro de su
// propia transacción atómica.
type CustomerRepository interface {
	// FindCustomerMatches busca, dentro de businessID, un customer no
	// anonimizado cuyo phone coincida (phoneMatchID) y, por separado, uno
	// cuyo email coincida (emailMatchID) -EXACTAMENTE la forma ya
	// normalizada que el cliente dio. Cualquiera de los dos puede volver
	// nil si no hay coincidencia; pueden apuntar al mismo id o a ids
	// distintos (RN-TEN-01: la búsqueda nunca cruza businessID).
	FindCustomerMatches(ctx context.Context, businessID, phone, email string) (phoneMatchID, emailMatchID *string, err error)
}

// EffectiveDaySegmentsLimit acota cuántos tramos por día puede devolver
// EffectiveDayPort antes de que Service los descarte como una respuesta
// inesperada: ninguna jornada real declara tantos tramos (HU-040/HU-041
// nunca lo permitieron), así que un valor mayor solo puede ser un adaptador
// roto, nunca un caso de negocio legítimo.
const EffectiveDaySegmentsLimit = 64

// EffectiveDayPort resuelve, para una fecha civil ("AAAA-MM-DD") dentro de
// businessID, si professionalID trabaja y sus tramos como pares paralelos de
// hora civil de inicio ("HH:MM") y duración en minutos (RN-DIS-02,
// CA-041-07). El adaptador real vive en el paquete schedule
// (schedule.NewAvailabilityLookup), que reutiliza Service.ResolveEffectiveDay
// sin duplicar la precedencia excepción manual > festivo automático >
// horario semanal (B2): publicbooking nunca importa schedule. Firma con
// tipos universales únicamente, mismo criterio que booking.ProfessionalServicePort.
type EffectiveDayPort interface {
	ResolveEffectiveDay(ctx context.Context, businessID, professionalID, dateCivil string) (
		isWorking bool, segmentStarts []string, segmentDurations []int, err error,
	)
}

// BusyBlocksPort resuelve, para professionalID dentro de businessID y el rango
// de fechas civiles [fromDate, toDate], los instantes absolutos ocupados
// por bloqueos vigentes (puntuales y de serie ya expandidos), como pares
// paralelos de inicio/fin (RN-BLQ-01 a RN-BLQ-04). timezone es la zona IANA
// ya resuelta del negocio (RN-DIS-07), necesaria para convertir las
// ocurrencias de serie -civiles- a instantes absolutos. El adaptador real
// vive en el paquete schedule (schedule.NewAvailabilityLookup), que
// reutiliza Service.EffectiveBlocks (HU-042) sin duplicar su proyección
// (B2/B3): publicbooking nunca importa schedule.
type BusyBlocksPort interface {
	BusyIntervals(ctx context.Context, businessID, professionalID, fromDate, toDate, timezone string) (
		starts []time.Time, ends []time.Time, err error,
	)
}

// BookingPolicyPort resuelve la anticipación mínima (minutos), la ventana
// máxima (días) y el paso de rejilla (minutos) EFECTIVOS de professionalID dentro
// de businessID (HU-093, RN-DIS-04, RN-DIS-06, DEC-169): la configuración
// propia del profesional si existe; si no, la del negocio. El adaptador real
// vive en el paquete shops (shops.NewAvailabilityBookingPolicy), que
// reutiliza sus servicios sin duplicar rangos/defaults (DEC-083):
// publicbooking nunca importa shops.
type BookingPolicyPort interface {
	BookingPolicy(ctx context.Context, businessID, professionalID string) (minAdvanceMinutes, maxAdvanceDays, slotGridMinutes int, err error)
}

// ServiceAssignmentPort resuelve, para (professionalID, serviceID) dentro de
// businessID, si el servicio está activo Y asignado a ese profesional,
// devolviendo su duración planificada (DEC-002). found=false cubre
// servicio/profesional inexistente, ajeno, inactivo o no asignado, sin
// distinguir la causa (RN-TEN-01, CA-092-03: mismo criterio que HU-092).
// Firma idéntica a booking.ProfessionalServicePort a propósito: el mismo
// adaptador ya construido para HU-061 (catalog.NewManualBookingCatalog) la
// satisface de forma puramente estructural, sin código nuevo en catalog.
type ServiceAssignmentPort interface {
	ActiveAssignedService(ctx context.Context, businessID, professionalID, serviceID string) (
		name string, durationMinutes int, priceAmountCents int64, currency string, found bool, err error,
	)
}

// PublicAppointmentPort ejecuta T1 pública (HU-097) dentro de UNA sola
// transacción atómica protegida por el protocolo de idempotencia
// reutilizable de HU-004 (RN-IDE-01, DEC-043): reconcilia el cliente según
// la decisión ya tomada por ConfirmationService (DEC-085), inserta la cita
// `confirmed` de origen `public` con sus snapshots, el evento
// appointment_created y el token de acceso (DEC-089), todo o nada. Firma
// con tipos universales únicamente (mismo criterio que ProfessionalServicePort/
// ServiceAssignmentPort): el adaptador real vive en el paquete booking
// (booking.NewPublicAppointmentAdapter), que reutiliza su propia primitiva
// transaccional (booking.Repository.CreatePublic) sin duplicar SQL;
// publicbooking nunca importa booking (CA-002-06).
//
// homeAddress/homeLatitude/homeLongitude son nil los tres cuando el turno es
// en el local, o los tres con valor cuando es a domicilio (DEC-131); la base
// lo exige con appointment_home_service_ck.
//
// customerExistingID no nil reutiliza ese cliente sin modificar su contacto
// (DEC-205); nil crea un cliente nuevo con
// customerFullName/customerPhone/customerEmail/customerNote.
// tokenPlain/tokenHash/tokenIssuedAt/tokenExpiresAt ya llegan calculados
// por Service (crypto/rand + SHA-256, DEC-089): este puerto persiste solo
// el hash, pero necesita tokenPlain para incluirlo, una única vez, en la
// respuesta almacenada de idempotencia. Un error cuyo apperr.As expone
// Kind == apperr.KindScheduleConflict señala que la restricción de
// exclusión de PostgreSQL (RN-CON-03) rechazó la franja (RN-CON-05):
// ConfirmationService lo reconoce por ese Kind (apperr es un paquete de
// plataforma, no un módulo hermano), sin que este paquete importe booking.
type PublicAppointmentPort interface {
	CreatePublicAppointment(
		ctx context.Context,
		businessID, businessName, timezone string,
		professionalID, serviceID string,
		startsAt, endsAt time.Time,
		attendeeName string,
		serviceName string,
		durationMinutes int,
		priceAmountCents int64,
		currency string,
		customerNote *string,
		homeAddress *string, homeLatitude, homeLongitude *float64,
		customerExistingID *string,
		customerFullName, customerPhone, customerEmail string,
		tokenPlain, tokenHash string,
		tokenIssuedAt, tokenExpiresAt time.Time,
		key idempotency.Key,
		fingerprint idempotency.Fingerprint,
	) (decision idempotency.Decision, stored idempotency.StoredResponse, err error)

	// ReplayPublicAppointment consulta, sin efectos, si key ya completó esta
	// reserva (RN-IDE-01, CA-097-04). ConfirmationService la usa antes de
	// responder un conflicto de franja: tras un éxito cuya respuesta se perdió
	// la franja ya es del propio cliente y corresponde reproducir el 201.
	ReplayPublicAppointment(
		ctx context.Context,
		businessID string,
		key idempotency.Key,
		fingerprint idempotency.Fingerprint,
	) (decision idempotency.Decision, stored idempotency.StoredResponse, err error)
}

// NexosAppointmentPort es PublicAppointmentPort para las citas que crea Nava Nexos:
// la misma transacción, pero con origen `nexos`, su propia operación de idempotencia
// (la clave se recuerda 24 h) y la respuesta almacenada con la referencia de la cita.
// professionalName solo se guarda en esa respuesta. phoneVerified decide qué contacto
// entra en una ficha nueva: ninguno, o solo ese teléfono (DEC-206); el contacto escrito
// queda siempre en la cita. El enlace de gestión NO se persiste:
// lleva el token en claro, y de la tabla de acceso solo se conserva su hash.
type NexosAppointmentPort interface {
	CreateNexosAppointment(
		ctx context.Context,
		businessID, businessName, timezone string,
		professionalID, serviceID string,
		startsAt, endsAt time.Time,
		attendeeName string,
		serviceName string,
		durationMinutes int,
		priceAmountCents int64,
		currency string,
		customerNote *string,
		homeAddress *string, homeLatitude, homeLongitude *float64,
		customerExistingID *string,
		customerFullName, customerPhone, customerEmail string,
		phoneVerified bool,
		tokenPlain, tokenHash string,
		tokenIssuedAt, tokenExpiresAt time.Time,
		professionalName string,
		key idempotency.Key,
		fingerprint idempotency.Fingerprint,
	) (decision idempotency.Decision, stored idempotency.StoredResponse, err error)

	ReplayNexosAppointment(
		ctx context.Context,
		businessID string,
		key idempotency.Key,
		fingerprint idempotency.Fingerprint,
	) (decision idempotency.Decision, stored idempotency.StoredResponse, err error)
}

// ConfirmationEmailPort entrega el correo de confirmación de HU-097
// (F-PUB-07, DEC-091): envío síncrono simple, un único intento, sin cola ni
// reintentos, reutilizando el proveedor de correo ya integrado y verificado
// en producción (Resend). El adaptador real vive en el paquete notification
// (notification.NewResendConfirmationEmailSender), que satisface esta
// interfaz de forma puramente estructural (mismo criterio que
// notification.DualChannelRecoverySender frente al puerto de auth):
// publicbooking nunca importa notification. Un error de entrega NUNCA
// revierte la transacción ya comprometida (DEC-091, "dentro o
// inmediatamente después de" la transacción): ConfirmAppointment ya
// devolvió éxito al cliente cuando este puerto se invoca; el llamador HTTP
// solo registra el fallo en el log (mismo criterio que
// auth.RecoveryService.Request frente a RecoveryCodeSender).
//
// startsAt llega en la zona del negocio: el adaptador redacta la fecha y la hora
// para el cliente (#755). professionalName, address o durationMinutes vacíos o
// en cero omiten su fila; atHome dice si address es la del domicilio del cliente
// o la del local.
type ConfirmationEmailPort interface {
	SendConfirmation(
		ctx context.Context,
		email, businessName, brandAccent, logoPath, serviceName, professionalName, attendeeName string,
		startsAt time.Time, durationMinutes int,
		address string, atHome bool,
		accessLink string,
	) error
}

// AvailabilityTimezonePort resuelve la zona IANA vigente de businessID
// (RN-DIS-07). Firma idéntica a booking.TimezonePort a propósito: el mismo
// adaptador ya construido para HU-061/HU-062/HU-065 (shops.NewTimezoneLookup)
// la satisface de forma puramente estructural, sin código nuevo en shops.
type AvailabilityTimezonePort interface {
	Timezone(ctx context.Context, businessID string) (string, error)
}
