package httpserver

import (
	"errors"
	"net/http"

	"nava-agenda/internal/platform/apperr"
)

// problemSpec fija, para un apperr.Kind, la representación de red estable:
// URI de tipo, título, código de proyecto y estado HTTP. type es una ruta
// relativa bajo /api/v1 (nava-docs/agenda/06-api/estandar-openapi.md): el proyecto
// todavía no tiene un dominio público donde publicar documentación de
// errores, así que el identificador se ata a una ruta que el propio API
// puede servir el día que exista ese contenido, en vez de a un dominio
// externo que no existe hoy.
type problemSpec struct {
	typeURI string
	title   string
	code    string
	status  int
}

// Los valores de code siguen nava-docs/agenda/06-api/estandar-openapi.md sección 5:
// minúscula con guiones, como el ejemplo normativo "slot-conflict".
var notFoundProblem = problemSpec{
	typeURI: "/api/v1/problems/not-found",
	title:   "Recurso no encontrado",
	code:    "not-found",
	status:  http.StatusNotFound,
}

// forbiddenProblem cubre una sesión válida sin permiso para la operación
// (DEC-173): el empleado que intenta tocar algo fuera de su propio profesional o
// la configuración del negocio.
var forbiddenProblem = problemSpec{
	typeURI: "/api/v1/problems/forbidden",
	title:   "Sin permiso",
	code:    "forbidden",
	status:  http.StatusForbidden,
}

var internalProblem = problemSpec{
	typeURI: "/api/v1/problems/internal-error",
	title:   "Error interno",
	code:    "internal-error",
	status:  http.StatusInternalServerError,
}

var bodyTooLargeProblem = problemSpec{
	typeURI: "/api/v1/problems/payload-too-large",
	title:   "Cuerpo de la solicitud demasiado grande",
	code:    "payload-too-large",
	status:  http.StatusBadRequest,
}

var invalidRequestProblem = problemSpec{
	typeURI: "/api/v1/problems/invalid-request",
	title:   "Solicitud inválida",
	code:    "invalid-request",
	status:  http.StatusBadRequest,
}

// validationProblem cubre un cuerpo bien formado que incumple una
// validación de campo (nava-docs/agenda/06-api/estandar-openapi.md sección 11, fila
// 422): distinto de invalidRequestProblem, que cubre JSON o sintaxis
// inválida detectada antes de poder evaluar los campos.
var validationProblem = problemSpec{
	typeURI: "/api/v1/problems/validation-error",
	title:   "Error de validación",
	code:    "validation-error",
	status:  http.StatusUnprocessableEntity,
}

// unauthorizedProblem cubre HU-005 (CA-005-02, CA-005-04, CA-005-07):
// credencial ausente, inválida o expirada. detail es siempre el mismo
// mensaje genérico para correo inexistente, contraseña incorrecta, usuario
// inactivo, token desconocido, vencido o revocado — apperr.KindUnauthorized
// garantiza que ninguna rama de código pueda distinguirlos en la respuesta.
var unauthorizedProblem = problemSpec{
	typeURI: "/api/v1/problems/unauthorized",
	title:   "No autorizado",
	code:    "unauthorized",
	status:  http.StatusUnauthorized,
}

// idempotencyConflictProblem cubre RN-IDE-01: una clave de idempotencia ya
// usada con contenido u operación distintos. detail distingue el caso
// concreto; type, title y code se mantienen fijos, igual que notFoundProblem.
var idempotencyConflictProblem = problemSpec{
	typeURI: "/api/v1/problems/idempotency-conflict",
	title:   "Conflicto de idempotencia",
	code:    "idempotency-conflict",
	status:  http.StatusConflict,
}

// idempotencyLockedProblem cubre DEC-043: otra llamada concurrente con la
// misma clave sigue en curso. 409 sin espera acotada; el cliente puede
// reintentar más tarde.
var idempotencyLockedProblem = problemSpec{
	typeURI: "/api/v1/problems/idempotency-locked",
	title:   "Operación en curso",
	code:    "idempotency-locked",
	status:  http.StatusConflict,
}

// challengeRequiredProblem cubre HU-007 (DEC-061/DEC-062): la IP superó el
// umbral de intentos y debe completar el reto telefónico antes de que la
// contraseña se evalúe. detail es siempre el mismo mensaje genérico.
var challengeRequiredProblem = problemSpec{
	typeURI: "/api/v1/problems/challenge-required",
	title:   "Verificación telefónica requerida",
	code:    "challenge-required",
	status:  http.StatusTooManyRequests,
}

// conflictProblem cubre apperr.KindConflict: un conflicto de negocio ajeno a
// idempotencia (HU-022, CA-022-04: nombre de servicio ya usado por otro
// servicio activo del mismo negocio). type, title y code fijos; detail
// distingue el caso concreto, igual que notFoundProblem.
var conflictProblem = problemSpec{
	typeURI: "/api/v1/problems/conflict",
	title:   "Conflicto",
	code:    "conflict",
	status:  http.StatusConflict,
}

// versionConflictProblem cubre apperr.KindVersionConflict (HU-065): el
// token opaco de versión que el cliente envió ya no coincide con la
// representación vigente. Código distinto de "conflict" a propósito: el
// cliente debe recargar la representación, no elegir otro destino.
var versionConflictProblem = problemSpec{
	typeURI: "/api/v1/problems/version-conflict",
	title:   "Conflicto de versión",
	code:    "version-conflict",
	status:  http.StatusConflict,
}

// invalidStateProblem cubre apperr.KindInvalidState (HU-065): la operación
// exige un estado previo concreto y el recurso ya no está en ese estado.
var invalidStateProblem = problemSpec{
	typeURI: "/api/v1/problems/invalid-state",
	title:   "Estado inválido",
	code:    "invalid-state",
	status:  http.StatusConflict,
}

// scheduleConflictProblem cubre apperr.KindScheduleConflict (HU-097,
// RN-CON-05): la franja pública elegida ya no está disponible porque otra
// confirmación la ganó primero. Código distinto de "conflict" a propósito
// (nava-docs/agenda/06-api/estandar-openapi.md sección 5, ejemplo normativo
// "slot-conflict"): el cliente debe ofrecer alternativas, no reintentar el
// mismo intervalo. publicbookinghttpapi extiende este Problem con
// `alternatives` (RFC 9457, extensión abierta) al escribir la respuesta;
// Translate solo calcula la parte segura y común.
var scheduleConflictProblem = problemSpec{
	typeURI: "/api/v1/problems/slot-conflict",
	title:   "Franja no disponible",
	code:    "slot-conflict",
	status:  http.StatusConflict,
}

// cancellationWindowClosedProblem cubre apperr.KindCancellationWindowClosed
// (HU-099, RN-CAN-01/RN-CAN-02): la política vigente no permite al cliente
// cancelar a esta hora. 422 y no 409: el estado del turno es válido, es la
// regla de negocio la que lo rechaza. El cliente debe mostrar el contacto de
// el negocio, no ofrecer reintentar.
var cancellationWindowClosedProblem = problemSpec{
	typeURI: "/api/v1/problems/cancellation-window-closed",
	title:   "Plazo de cancelación vencido",
	code:    "cancellation-window-closed",
	status:  http.StatusUnprocessableEntity,
}

// cancellationReasonRequiredProblem cubre apperr.KindCancellationReasonRequired
// (HU-099, RN-CAN-02, CA-099-03): la cancelación fuera de plazo exige motivo.
var cancellationReasonRequiredProblem = problemSpec{
	typeURI: "/api/v1/problems/cancellation-reason-required",
	title:   "Motivo de cancelación obligatorio",
	code:    "cancellation-reason-required",
	status:  http.StatusUnprocessableEntity,
}

// rescheduleWindowClosedProblem cubre apperr.KindRescheduleWindowClosed
// (HU-104, DEC-178): el cliente ya no puede mover su turno por su cuenta.
// Mismo criterio que la cancelación: 422, y la interfaz remite al negocio.
var rescheduleWindowClosedProblem = problemSpec{
	typeURI: "/api/v1/problems/reschedule-window-closed",
	title:   "Plazo de reprogramación vencido",
	code:    "reschedule-window-closed",
	status:  http.StatusUnprocessableEntity,
}

// rescheduleLimitReachedProblem cubre apperr.KindRescheduleLimitReached
// (HU-104, DEC-178): el turno ya tiene las reprogramaciones propias que admite.
var rescheduleLimitReachedProblem = problemSpec{
	typeURI: "/api/v1/problems/reschedule-limit-reached",
	title:   "Límite de reprogramaciones alcanzado",
	code:    "reschedule-limit-reached",
	status:  http.StatusUnprocessableEntity,
}

// rateLimitedProblem cubre apperr.KindRateLimited (HU-105, DEC-178): se pidieron
// demasiados códigos desde el mismo contacto o la misma IP. El detail es siempre
// el mismo texto: no dice cuál de los dos límites se superó.
var rateLimitedProblem = problemSpec{
	typeURI: "/api/v1/problems/rate-limited",
	title:   "Demasiadas solicitudes",
	code:    "rate-limited",
	status:  http.StatusTooManyRequests,
}

// appointmentNotAvailableProblem cubre apperr.KindAppointmentNotAvailable (HU-106,
// DEC-179): referencia ajena, vencida o turno ya no elegible. Un 409 con un código
// propio, para que Odin decida por el código y no por el texto.
var appointmentNotAvailableProblem = problemSpec{
	typeURI: "/api/v1/problems/appointment-not-available",
	title:   "Turno no disponible",
	code:    "appointment-not-available",
	status:  http.StatusConflict,
}

// goneProblem cubre apperr.KindGone (DEC-199): el enlace de registro no existe, ya se usó o
// venció. Un solo código para las tres causas.
var goneProblem = problemSpec{
	typeURI: "/api/v1/problems/link-gone",
	title:   "Enlace no disponible",
	code:    "link-gone",
	status:  http.StatusGone,
}

// codeWrongProblem, codeExpiredProblem y codeLockedProblem cubren los tres resultados del código de
// verificación del registro (DEC-201): 422 con un código de proyecto cada uno.
var (
	codeWrongProblem = problemSpec{
		typeURI: "/api/v1/problems/code-wrong",
		title:   "Código incorrecto",
		code:    "code-wrong",
		status:  http.StatusUnprocessableEntity,
	}
	codeExpiredProblem = problemSpec{
		typeURI: "/api/v1/problems/code-expired",
		title:   "Código vencido",
		code:    "code-expired",
		status:  http.StatusUnprocessableEntity,
	}
	codeLockedProblem = problemSpec{
		typeURI: "/api/v1/problems/code-locked",
		title:   "Código bloqueado",
		code:    "code-locked",
		status:  http.StatusUnprocessableEntity,
	}
)

// unavailableProblem cubre apperr.KindUnavailable: una capacidad sin configurar
// (hoy, el envío por WhatsApp de HU-106).
var unavailableProblem = problemSpec{
	typeURI: "/api/v1/problems/service-unavailable",
	title:   "Servicio no disponible",
	code:    "service-unavailable",
	status:  http.StatusServiceUnavailable,
}

// Translate convierte cualquier error en un Problem seguro para el cliente.
// Es el único punto central de traducción que exige
// nava-docs/agenda/04-arquitectura/backend-go.md sección 5 ("los errores de dominio se
// traducen a HTTP en un punto común"):
//
//   - *apperr.Error con Kind distinto de KindInternal expone su Message,
//     que el llamador ya garantizó seguro.
//   - Cualquier otro error —incluido apperr.KindInternal, un *http.MaxBytesError
//     o un error ajeno no reconocido— colapsa a un problema genérico sin
//     reenviar jamás err.Error() al cliente (CA-003-02): un mensaje de
//     driver, una ruta de archivo o una traza no tienen forma de llegar al
//     cuerpo de la respuesta desde aquí.
//   - Un recurso inexistente y uno de otro negocio usan el mismo
//     apperr.KindNotFound, así que ambos producen exactamente el mismo
//     Problem (CA-003-03, RN-TEN-01): no hay una rama de código que pueda
//     distinguirlos.
func Translate(err error, requestID string) Problem {
	if appErr, ok := apperr.As(err); ok {
		switch appErr.Kind {
		case apperr.KindNotFound:
			return newProblem(notFoundProblem, appErr.Message, requestID)
		case apperr.KindInvalid:
			return newProblem(invalidRequestProblem, appErr.Message, requestID)
		case apperr.KindIdempotencyConflict:
			return newProblem(idempotencyConflictProblem, appErr.Message, requestID)
		case apperr.KindIdempotencyLocked:
			return newProblem(idempotencyLockedProblem, appErr.Message, requestID)
		case apperr.KindValidation:
			return newProblem(validationProblem, appErr.Message, requestID)
		case apperr.KindUnauthorized:
			return newProblem(unauthorizedProblem, appErr.Message, requestID)
		case apperr.KindForbidden:
			return newProblem(forbiddenProblem, appErr.Message, requestID)
		case apperr.KindChallengeRequired:
			return newProblem(challengeRequiredProblem, appErr.Message, requestID)
		case apperr.KindConflict:
			return newProblem(conflictProblem, appErr.Message, requestID)
		case apperr.KindVersionConflict:
			return newProblem(versionConflictProblem, appErr.Message, requestID)
		case apperr.KindInvalidState:
			return newProblem(invalidStateProblem, appErr.Message, requestID)
		case apperr.KindScheduleConflict:
			return newProblem(scheduleConflictProblem, appErr.Message, requestID)
		case apperr.KindCancellationWindowClosed:
			return newProblem(cancellationWindowClosedProblem, appErr.Message, requestID)
		case apperr.KindCancellationReasonRequired:
			return newProblem(cancellationReasonRequiredProblem, appErr.Message, requestID)
		case apperr.KindRescheduleWindowClosed:
			return newProblem(rescheduleWindowClosedProblem, appErr.Message, requestID)
		case apperr.KindRescheduleLimitReached:
			return newProblem(rescheduleLimitReachedProblem, appErr.Message, requestID)
		case apperr.KindRateLimited:
			return newProblem(rateLimitedProblem, appErr.Message, requestID)
		case apperr.KindAppointmentNotAvailable:
			return newProblem(appointmentNotAvailableProblem, appErr.Message, requestID)
		case apperr.KindGone:
			return newProblem(goneProblem, appErr.Message, requestID)
		case apperr.KindUnavailable:
			return newProblem(unavailableProblem, appErr.Message, requestID)
		case apperr.KindCodeWrong:
			return newProblem(codeWrongProblem, appErr.Message, requestID)
		case apperr.KindCodeExpired:
			return newProblem(codeExpiredProblem, appErr.Message, requestID)
		case apperr.KindCodeLocked:
			return newProblem(codeLockedProblem, appErr.Message, requestID)
		}
	}

	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		return newProblem(bodyTooLargeProblem, "", requestID)
	}

	return newProblem(internalProblem, "", requestID)
}

func newProblem(spec problemSpec, detail, requestID string) Problem {
	return Problem{
		Type:      spec.typeURI,
		Title:     spec.title,
		Status:    spec.status,
		Detail:    detail,
		Instance:  requestID,
		Code:      spec.code,
		RequestID: requestID,
	}
}
