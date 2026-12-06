// Package apperr define los tipos de error de aplicación que el dominio y
// los servicios usan para señalar un resultado no exitoso sin conocer HTTP,
// Chi ni el formato de respuesta. Solo la capa httpserver sabe traducir un
// *Error a application/problem+json, según nava-docs/agenda/04-arquitectura/backend-go.md
// sección 5 ("los errores de dominio se traducen a HTTP en un punto común").
package apperr

import (
	"errors"
	"fmt"
)

// Kind agrupa los errores de aplicación en el pequeño catálogo estable que
// HU-003 necesita. Un recurso inexistente y un recurso de otro negocio usan
// deliberadamente el mismo Kind: no existe una forma de invocar este paquete
// que distinga ambos casos, así que la traducción HTTP no puede filtrar esa
// diferencia por accidente (CA-003-03, RN-TEN-01).
type Kind string

const (
	// KindNotFound cubre tanto un recurso inexistente como uno que
	// pertenece a otro negocio.
	KindNotFound Kind = "not_found"
	// KindInternal cubre cualquier fallo inesperado. Message se ignora
	// deliberadamente en la traducción HTTP: solo Err viaja para
	// diagnóstico interno (logs), nunca al cliente.
	KindInternal Kind = "internal"
	// KindInvalid cubre una entrada de cliente malformada (JSON, parámetro
	// o cabecera con sintaxis o formato inválido) detectada antes de
	// ejecutar cualquier efecto. Genérico y reutilizable: no es específico
	// de idempotencia (nava-docs/agenda/06-api/estandar-openapi.md sección 11, fila 400).
	KindInvalid Kind = "invalid"
	// KindIdempotencyConflict cubre una clave de idempotencia ya usada con
	// contenido u operación distintos (RN-IDE-01). No se reutiliza para
	// otro tipo de conflicto (por ejemplo, de agenda): un conflicto futuro
	// no relacionado con idempotencia necesitará su propio Kind, porque el
	// código de proyecto que Translate expone al cliente debe distinguirlos.
	KindIdempotencyConflict Kind = "idempotency_conflict"
	// KindIdempotencyLocked cubre una segunda llamada concurrente con la
	// misma clave de idempotencia mientras la primera sigue en curso
	// (DEC-043: pg_try_advisory_xact_lock sin espera acotada). El cliente
	// puede reintentar más tarde; no es un error permanente.
	KindIdempotencyLocked Kind = "idempotency_locked"
	// KindValidation cubre un cuerpo bien formado (JSON válido, campos
	// conocidos) que incumple una validación de campo o de negocio
	// procesable, distinto de KindInvalid (nava-docs/agenda/06-api/estandar-openapi.md
	// sección 11, filas 400 y 422).
	KindValidation Kind = "validation"
	// KindUnauthorized cubre una credencial ausente, inválida o expirada
	// (HU-005/HU-006). Un correo inexistente y una contraseña incorrecta
	// para un correo existente comparten deliberadamente este mismo Kind y
	// el mismo Message: no existe una forma de invocar este paquete que
	// distinga los dos casos, igual que KindNotFound para tenant cruzado
	// (CA-005-02).
	KindUnauthorized Kind = "unauthorized"
	// KindForbidden cubre una identidad conocida (sesión válida) sin permiso
	// para la operación (DEC-173: el empleado fuera de lo de su profesional).
	// nava-docs/agenda/06-api/estandar-openapi.md: 403 solo cuando no revela un recurso
	// sensible; un recurso de otro negocio sigue siendo KindNotFound.
	KindForbidden Kind = "forbidden"
	// KindChallengeRequired cubre una IP que superó el umbral de intentos
	// de acceso y debe completar el reto telefónico antes de que la
	// contraseña se evalúe (HU-007, DEC-061/DEC-062). No se reutiliza
	// KindUnauthorized: el cliente necesita distinguir "credenciales
	// incorrectas" de "falta completar el reto" para mostrar la
	// experiencia correcta, y ambos ya tienen semántica HTTP distinta
	// (401 frente a 429).
	KindChallengeRequired Kind = "challenge_required"
	// KindConflict cubre un conflicto de estado de negocio ajeno a
	// idempotencia: otra fila ya persistida vuelve inválida la operación
	// solicitada (por ejemplo, HU-022 CA-022-04: un nombre de servicio ya
	// usado por otro servicio activo del mismo negocio). No se
	// reutiliza KindIdempotencyConflict, reservado a RN-IDE-01, porque este
	// conflicto no depende de ninguna cabecera Idempotency-Key ni de un
	// reintento: existiría igual en la primera y única solicitud.
	KindConflict Kind = "conflict"
	// KindVersionConflict cubre una precondición de concurrencia optimista
	// incumplida (HU-065, CA-065-*): el token opaco de versión que el
	// cliente envió ya no coincide con la representación vigente porque
	// otra escritura tocó el recurso primero. Distinto de KindConflict
	// (agenda/negocio) para que el cliente decida por `code` si debe
	// reintentar con datos nuevos (recargar) en vez de elegir otro destino.
	KindVersionConflict Kind = "version_conflict"
	// KindInvalidState cubre una operación que exige un estado previo
	// concreto (HU-065: solo una cita `confirmed` admite T2) y el recurso
	// ya no está en ese estado cuando la operación se ejecuta. Distinto de
	// KindVersionConflict: aquí la representación pudo no haber cambiado de
	// versión todavía visible para el cliente, pero el estado de negocio ya
	// no admite la transición pedida.
	KindInvalidState Kind = "invalid_state"
	// KindScheduleConflict cubre HU-097 (RN-CON-05, DEC-090): la restricción
	// de exclusión de PostgreSQL (RN-CON-03) rechazó la franja pública
	// porque otra confirmación la ganó primero. Distinto de KindConflict
	// (por ejemplo, unicidad de `customer`) para que el llamador pueda
	// reconocer, por Kind y no por Message, quién debe calcular alternativas
	// cronológicamente cercanas (DEC-090) — el código de proyecto
	// correspondiente es "slot-conflict" (nava-docs/agenda/06-api/estandar-openapi.md
	// sección 5, ejemplo normativo).
	KindScheduleConflict Kind = "schedule_conflict"
	// KindCancellationWindowClosed cubre HU-099 (RN-CAN-01, RN-CAN-02): el
	// reloj del servidor ya pasó el plazo de cancelación propia del cliente y
	// la política del negocio no permite cancelar fuera de plazo (o el
	// turno ya empezó). Distinto de KindInvalidState: el turno sigue
	// confirmado, es la política la que rechaza, y la interfaz debe indicar
	// al cliente que contacte al negocio. Código: "cancellation-window-closed".
	KindCancellationWindowClosed Kind = "cancellation_window_closed"
	// KindCancellationReasonRequired cubre HU-099 (RN-CAN-02, CA-099-03): la
	// cancelación es válida pero la política exige un motivo y no llegó o
	// llegó en blanco. Código: "cancellation-reason-required".
	KindCancellationReasonRequired Kind = "cancellation_reason_required"
	// KindRescheduleWindowClosed cubre HU-104 (DEC-178): el cliente quiere
	// reprogramar su turno después del plazo (el mismo de la cancelación,
	// RN-CAN-01). A diferencia de la cancelación, no existe una
	// reprogramación tardía: la interfaz remite al negocio. Código:
	// "reschedule-window-closed".
	KindRescheduleWindowClosed Kind = "reschedule_window_closed"
	// KindRescheduleLimitReached cubre HU-104 (DEC-178): el cliente ya usó
	// las reprogramaciones propias que admite un turno. Código:
	// "reschedule-limit-reached".
	KindRescheduleLimitReached Kind = "reschedule_limit_reached"

	// KindRateLimited cubre HU-105 (DEC-178): demasiadas solicitudes de código
	// desde el mismo contacto o la misma IP. Lleva RetryAfterSeconds y, a
	// diferencia de KindChallengeRequired (HU-007), no habla de ningún reto
	// telefónico: el cliente solo debe esperar.
	KindRateLimited Kind = "rate_limited"

	// KindAppointmentNotAvailable cubre HU-106 (DEC-179): el turno que Odin
	// quiere abrir no existe para ese teléfono, venció la referencia o ya no es
	// elegible para ese propósito. Una sola respuesta para las tres causas, para
	// que no sirva de oráculo. Código: "appointment-not-available".
	KindAppointmentNotAvailable Kind = "appointment_not_available"

	// KindGone cubre un enlace de un solo uso que ya no sirve (410): inexistente,
	// usado o vencido, sin distinguir cuál para que no sirva de oráculo (DEC-199).
	KindGone Kind = "gone"

	// KindUnavailable cubre una capacidad temporalmente no disponible (503): hoy,
	// el envío por WhatsApp que Odin necesita sin configurar (HU-106).
	KindUnavailable Kind = "unavailable"

	// KindCodeWrong, KindCodeExpired y KindCodeLocked cubren el código de verificación del
	// registro por invitación (DEC-201, 422): el código no coincide, no hay uno vigente o se
	// agotaron los intentos. Tres códigos de proyecto distintos para que la pantalla sepa si
	// puede volver a escribirlo (`code-wrong`) o debe pedir otro (`code-expired`, `code-locked`).
	KindCodeWrong   Kind = "code_wrong"
	KindCodeExpired Kind = "code_expired"
	KindCodeLocked  Kind = "code_locked"
)

// Error es el error de aplicación que domain/servicios devuelven.
type Error struct {
	Kind Kind
	// Message es texto seguro para el cliente: nunca SQL, rutas de
	// archivo, nombres de proveedor ni versiones de dependencias
	// (CA-003-02). Se ignora para KindInternal.
	Message string
	// Err es la causa interna, útil para logs; la capa HTTP nunca la
	// vuelca en la respuesta.
	Err error
	// RetryAfterSeconds acompaña KindChallengeRequired (HU-007) y KindRateLimited
	// (HU-105) con los segundos hasta que el límite deja de aplicar. Cero para
	// cualquier otro Kind: la capa HTTP solo añade la cabecera Retry-After
	// cuando este campo es positivo.
	RetryAfterSeconds int
}

func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("apperr[%s]: %s: %v", e.Kind, e.Message, e.Err)
	}
	return fmt.Sprintf("apperr[%s]: %s", e.Kind, e.Message)
}

func (e *Error) Unwrap() error { return e.Err }

// NotFound construye un error de recurso ausente o de otro negocio. message
// es el detalle seguro que puede llegar al cliente.
func NotFound(message string) *Error {
	return &Error{Kind: KindNotFound, Message: message}
}

// Internal construye un error inesperado a partir de una causa interna. La
// causa nunca se expone al cliente; solo sirve para diagnóstico en logs.
func Internal(cause error) *Error {
	return &Error{Kind: KindInternal, Err: cause}
}

// Invalid construye un error de entrada de cliente malformada. message es el
// detalle seguro que puede llegar al cliente (nunca el valor crudo enviado,
// si ese valor pudiera ser sensible).
func Invalid(message string) *Error {
	return &Error{Kind: KindInvalid, Message: message}
}

// IdempotencyConflict construye el error de una clave de idempotencia
// reutilizada con contenido u operación distintos (RN-IDE-01). message es el
// detalle seguro que puede llegar al cliente.
func IdempotencyConflict(message string) *Error {
	return &Error{Kind: KindIdempotencyConflict, Message: message}
}

// IdempotencyLocked construye el error de una clave de idempotencia cuya
// ejecución sigue en curso en otra transacción concurrente (DEC-043).
// message es el detalle seguro que puede llegar al cliente.
func IdempotencyLocked(message string) *Error {
	return &Error{Kind: KindIdempotencyLocked, Message: message}
}

// Validation construye un error de cuerpo bien formado que incumple una
// validación de campo. message es el detalle seguro que puede llegar al
// cliente.
func Validation(message string) *Error {
	return &Error{Kind: KindValidation, Message: message}
}

// Unauthorized construye el error uniforme de credencial ausente, inválida o
// expirada. message es el detalle seguro que puede llegar al cliente: nunca
// distingue correo inexistente de contraseña incorrecta, ni token
// desconocido de vencido, revocado o de usuario inactivo (CA-005-02,
// CA-005-07).
func Unauthorized(message string) *Error {
	return &Error{Kind: KindUnauthorized, Message: message}
}

// Forbidden construye el error de una sesión válida sin permiso para la
// operación (DEC-173).
func Forbidden(message string) *Error {
	return &Error{Kind: KindForbidden, Message: message}
}

// ChallengeRequired construye el error de escalamiento de HU-007: la
// contraseña no se evaluó porque la IP superó el umbral de intentos.
// retryAfterSeconds debe ser positivo (segundos hasta que el escalamiento
// deje de estar vigente); la capa HTTP lo traduce en la cabecera
// Retry-After.
func ChallengeRequired(message string, retryAfterSeconds int) *Error {
	return &Error{Kind: KindChallengeRequired, Message: message, RetryAfterSeconds: retryAfterSeconds}
}

// Conflict construye el error de un conflicto de negocio ajeno a
// idempotencia (KindConflict): otra fila ya persistida vuelve inválida la
// operación. message es el detalle seguro que puede llegar al cliente.
func Conflict(message string) *Error {
	return &Error{Kind: KindConflict, Message: message}
}

// VersionConflict construye el error de una precondición de versión
// incumplida (HU-065): el token opaco que el cliente envió ya no coincide
// con la representación vigente. message es el detalle seguro que puede
// llegar al cliente.
func VersionConflict(message string) *Error {
	return &Error{Kind: KindVersionConflict, Message: message}
}

// InvalidState construye el error de una operación que exige un estado
// previo concreto (HU-065: T2 exige `confirmed`) y el recurso ya no está en
// ese estado. message es el detalle seguro que puede llegar al cliente.
func InvalidState(message string) *Error {
	return &Error{Kind: KindInvalidState, Message: message}
}

// ScheduleConflict construye el error de una franja pública que otra
// confirmación ya ganó (HU-097, RN-CON-05). message es el detalle seguro
// que puede llegar al cliente.
func ScheduleConflict(message string) *Error {
	return &Error{Kind: KindScheduleConflict, Message: message}
}

// CancellationWindowClosed construye el rechazo de política de HU-099.
func CancellationWindowClosed(message string) *Error {
	return &Error{Kind: KindCancellationWindowClosed, Message: message}
}

// CancellationReasonRequired construye el rechazo por motivo faltante de HU-099.
func CancellationReasonRequired(message string) *Error {
	return &Error{Kind: KindCancellationReasonRequired, Message: message}
}

// RescheduleWindowClosed construye el rechazo por plazo vencido de HU-104.
func RescheduleWindowClosed(message string) *Error {
	return &Error{Kind: KindRescheduleWindowClosed, Message: message}
}

// RateLimited construye el rechazo por exceso de solicitudes de HU-105.
// retryAfterSeconds debe ser positivo: la capa HTTP lo traduce en Retry-After.
func RateLimited(message string, retryAfterSeconds int) *Error {
	return &Error{Kind: KindRateLimited, Message: message, RetryAfterSeconds: retryAfterSeconds}
}

// AppointmentNotAvailable construye el rechazo uniforme de HU-106.
func AppointmentNotAvailable(message string) *Error {
	return &Error{Kind: KindAppointmentNotAvailable, Message: message}
}

// Gone construye el rechazo 410 de un enlace de un solo uso que ya no sirve.
func Gone(message string) *Error {
	return &Error{Kind: KindGone, Message: message}
}

// Unavailable construye el rechazo 503 por una capacidad sin configurar.
func Unavailable(message string) *Error {
	return &Error{Kind: KindUnavailable, Message: message}
}

// RescheduleLimitReached construye el rechazo por límite alcanzado de HU-104.
func RescheduleLimitReached(message string) *Error {
	return &Error{Kind: KindRescheduleLimitReached, Message: message}
}

// As extrae un *Error de la cadena de err, igual que errors.As.
func As(err error) (*Error, bool) {
	var appErr *Error
	ok := errors.As(err, &appErr)
	return appErr, ok
}

// CodeWrong construye el error de un código de verificación que no coincide (DEC-201).
func CodeWrong(message string) *Error { return &Error{Kind: KindCodeWrong, Message: message} }

// CodeExpired construye el error de un código vencido, ya usado o nunca pedido (DEC-201).
func CodeExpired(message string) *Error { return &Error{Kind: KindCodeExpired, Message: message} }

// CodeLocked construye el error de un código con los intentos agotados (DEC-201).
func CodeLocked(message string) *Error { return &Error{Kind: KindCodeLocked, Message: message} }
