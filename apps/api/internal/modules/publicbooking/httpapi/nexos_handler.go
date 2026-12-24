package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"nava-agenda/internal/modules/publicbooking"
	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/httpserver"
	"nava-agenda/internal/platform/idempotency"
)

// Estados de aviso que Nexos recibe en `notified`.
const (
	NotifiedSent     = "sent"
	NotifiedSkipped  = "skipped"
	NotifiedFailed   = "failed"
	NotifiedDisabled = "disabled"
	// NotifiedUnknown es lo que se informa al repetir una clave: el correo sale
	// después de confirmar y no queda guardado con la respuesta, así que en una
	// repetición no se sabe si llegó. Nunca se vuelve a enviar.
	NotifiedUnknown = "unknown"
)

// NexosCustomerRequest es el cliente de una cita de Nexos: nombre y al menos uno de
// teléfono (E.164) o correo. PhoneVerified es true solo si el canal comprobó que el
// teléfono es de quien escribe (WhatsApp).
type NexosCustomerRequest struct {
	Name          string `json:"name"`
	Phone         string `json:"phone"`
	Email         string `json:"email"`
	PhoneVerified bool   `json:"phoneVerified"`
}

// NexosNotifyRequest dice por qué canales avisar. WhatsApp está apagado hasta que
// Meta apruebe la plantilla: se acepta, pero responde `disabled`.
type NexosNotifyRequest struct {
	Email    bool `json:"email"`
	WhatsApp bool `json:"whatsapp"`
}

// NexosSharedLocationRequest es la ubicación que el cliente compartió por WhatsApp.
type NexosSharedLocationRequest struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

// NexosHomeServiceRequest es el domicilio de la cita (#915): la dirección que
// escribió el cliente y la prueba del punto, `addressToken` o `sharedLocation`.
type NexosHomeServiceRequest struct {
	Address        string                      `json:"address"`
	AddressToken   string                      `json:"addressToken"`
	SharedLocation *NexosSharedLocationRequest `json:"sharedLocation"`
}

// CreateNexosAppointmentRequest es el cuerpo de POST
// /integrations/nexos/businesses/{slug}/appointments.
type CreateNexosAppointmentRequest struct {
	ServiceID      string               `json:"serviceId"`
	ProfessionalID string               `json:"professionalId"`
	StartsAt       string               `json:"startsAt"`
	Customer       NexosCustomerRequest `json:"customer"`
	Notify         NexosNotifyRequest   `json:"notify"`
	// HomeService ausente o null: el turno es en el local.
	HomeService *NexosHomeServiceRequest `json:"homeService"`
}

// NexosNotifiedResponse es el desenlace de cada aviso.
type NexosNotifiedResponse struct {
	Email    string `json:"email"`
	WhatsApp string `json:"whatsapp"`
}

// CreatedNexosAppointmentResponse es el 201: lo que Nexos necesita para confirmarle
// la cita al cliente. Sin datos del cliente.
type CreatedNexosAppointmentResponse struct {
	AppointmentRef   string                `json:"appointmentRef"`
	StartsAt         string                `json:"startsAt"`
	ServiceName      string                `json:"serviceName"`
	ProfessionalName string                `json:"professionalName"`
	ManageURL        string                `json:"manageUrl,omitempty"`
	Notified         NexosNotifiedResponse `json:"notified"`
}

// NexosAlternativeResponse es una franja alternativa del mismo profesional.
type NexosAlternativeResponse struct {
	StartsAt         time.Time `json:"startsAt"`
	ProfessionalID   string    `json:"professionalId"`
	ProfessionalName string    `json:"professionalName"`
}

// NexosScheduleConflictProblem extiende el 409 con las alternativas.
type NexosScheduleConflictProblem struct {
	httpserver.Problem
	Alternatives []NexosAlternativeResponse `json:"alternatives"`
}

// CreateNexosAppointmentHandler expone POST /integrations/nexos/businesses/{slug}/
// appointments. La firma y el vínculo del negocio ya se comprobaron en los
// middlewares de nexosaccess; aquí solo se decodifica, se llama al mismo caso de uso
// de la reserva pública y se arma la respuesta.
type CreateNexosAppointmentHandler struct {
	service *publicbooking.ConfirmationService
	logger  *slog.Logger
}

// NewCreateNexosAppointmentHandler construye el handler.
func NewCreateNexosAppointmentHandler(service *publicbooking.ConfirmationService, logger *slog.Logger) *CreateNexosAppointmentHandler {
	return &CreateNexosAppointmentHandler{service: service, logger: logger}
}

// ServeHTTP implementa http.Handler.
func (h *CreateNexosAppointmentHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	requestID := httpserver.RequestIDFromContext(r.Context())
	w.Header().Set("Cache-Control", "no-store")
	fail := func(err error) { httpserver.WriteProblem(w, httpserver.Translate(err, requestID)) }

	key, err := httpserver.IdempotencyKeyFromRequest(r)
	if err != nil {
		fail(err)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		fail(apperr.Invalid("cuerpo de la solicitud ilegible"))
		return
	}
	var req CreateNexosAppointmentRequest
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || dec.More() {
		writeUnknownFieldOrInvalidJSONProblem(w, requestID)
		return
	}

	slug := httpserver.URLParam(r, slugParam)
	input := publicbooking.ConfirmPublicAppointmentInput{
		Slug:           slug,
		ServiceID:      req.ServiceID,
		ProfessionalID: req.ProfessionalID,
		StartsAtRaw:    req.StartsAt,
		Identity: publicbooking.CustomerIdentityInput{
			FullName: req.Customer.Name,
			Phone:    req.Customer.Phone,
			Email:    req.Customer.Email,
		},
		Nexos: &publicbooking.NexosRequest{NotifyEmail: req.Notify.Email, PhoneVerified: req.Customer.PhoneVerified},
	}
	if home := req.HomeService; home != nil {
		input.Nexos.Home = &publicbooking.NexosHomeRequest{Address: home.Address, Token: home.AddressToken}
		if shared := home.SharedLocation; shared != nil {
			if shared.Latitude == nil || shared.Longitude == nil {
				fail(apperr.Validation("sharedLocation lleva latitude y longitude"))
				return
			}
			input.Nexos.Home.Shared = &publicbooking.AddressPoint{Latitude: *shared.Latitude, Longitude: *shared.Longitude}
		}
	}
	fingerprint := httpserver.IdempotencyFingerprint(r, body)

	// Un reintento de Nexos (por timeout) puede llegar mientras la primera llamada con la
	// misma clave sigue en curso. En vez de devolverle `idempotency-locked` y obligarlo a
	// volver, se espera unos instantes: al terminar la primera, esta recibe la misma cita.
	var (
		result   publicbooking.ConfirmResult
		emailErr error
	)
	deadline := time.Now().Add(lockedRetryWindow)
	for {
		result, emailErr, err = h.service.ConfirmAppointment(r.Context(), input, key, fingerprint)
		if !isInFlight(result, err) || time.Now().After(deadline) {
			break
		}
		select {
		case <-r.Context().Done():
			fail(apperr.Internal(r.Context().Err()))
			return
		case <-time.After(lockedRetryEvery):
		}
	}
	if err != nil {
		var conflict *publicbooking.ScheduleConflictError
		var window *publicbooking.BookingWindowError
		var coded *publicbooking.CodedError
		switch {
		case errors.As(err, &coded):
			writeCodedProblem(w, requestID, coded)
		case errors.As(err, &conflict):
			h.writeConflict(w, r, requestID, slug, req, conflict)
		case errors.As(err, &window):
			problem := httpserver.Translate(window, requestID)
			problem.Code = window.Code
			httpserver.WriteProblem(w, problem)
		default:
			fail(err)
		}
		return
	}

	switch result.Decision.Outcome {
	case idempotency.OutcomeProceed, idempotency.OutcomeReplay:
	default:
		fail(result.Decision.AsError())
		return
	}

	var created CreatedNexosAppointmentResponse
	if err := json.Unmarshal([]byte(result.Response.Body), &created); err != nil {
		h.logger.ErrorContext(r.Context(), "nexos: respuesta almacenada ilegible", "requestId", requestID)
		fail(apperr.Internal(err))
		return
	}
	created.ManageURL = result.ManageURL
	created.Notified = NexosNotifiedResponse{
		Email:    emailStatus(result.Decision.Outcome, req.Notify.Email, emailErr),
		WhatsApp: NotifiedDisabled,
	}
	if emailErr != nil {
		// El turno ya quedó confirmado: solo se registra, sin destinatario ni enlace.
		h.logger.WarnContext(r.Context(), "nexos: fallo al enviar el correo de confirmación", "requestId", requestID)
	}

	w.Header().Set("Content-Type", "application/json")
	if result.Decision.Outcome == idempotency.OutcomeReplay {
		w.Header().Set("Idempotent-Replay", "true")
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(created)
}

const (
	// lockedRetryWindow es cuánto espera este handler a que termine otra llamada con la
	// misma clave antes de devolver `idempotency-locked`; menor que el timeout de Nexos.
	lockedRetryWindow = 5 * time.Second
	lockedRetryEvery  = 100 * time.Millisecond
)

// isInFlight dice si la clave está tomada por otra llamada todavía en curso.
func isInFlight(result publicbooking.ConfirmResult, err error) bool {
	if err != nil {
		appErr, ok := apperr.As(err)
		return ok && appErr.Kind == apperr.KindIdempotencyLocked
	}
	return result.Decision.Outcome == idempotency.OutcomeLocked
}

// emailStatus traduce el desenlace del correo. `skipped` solo si no se pidió correo.
func emailStatus(outcome idempotency.Outcome, requested bool, sendErr error) string {
	switch {
	case !requested:
		return NotifiedSkipped
	case outcome == idempotency.OutcomeReplay:
		return NotifiedUnknown
	case sendErr != nil:
		return NotifiedFailed
	default:
		return NotifiedSent
	}
}

func (h *CreateNexosAppointmentHandler) writeConflict(
	w http.ResponseWriter, r *http.Request, requestID, slug string,
	req CreateNexosAppointmentRequest, conflict *publicbooking.ScheduleConflictError,
) {
	name := h.service.ProfessionalDisplayName(r.Context(), slug, req.ServiceID, req.ProfessionalID)
	alternatives := make([]NexosAlternativeResponse, 0, len(conflict.Alternatives))
	for _, alt := range conflict.Alternatives {
		alternatives = append(alternatives, NexosAlternativeResponse{
			StartsAt: alt.StartsAt, ProfessionalID: req.ProfessionalID, ProfessionalName: name,
		})
	}
	problem := httpserver.Translate(conflict, requestID)
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(problem.Status)
	_ = json.NewEncoder(w).Encode(NexosScheduleConflictProblem{Problem: problem, Alternatives: alternatives})
}
