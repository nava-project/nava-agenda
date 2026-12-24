package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"nava-agenda/internal/modules/publicbooking"
	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/httpserver"
)

// NexosHomeAddressRequest es el cuerpo de POST
// /integrations/nexos/businesses/{slug}/home-address. La dirección viaja en el
// cuerpo, nunca en la URL (RN-DAT-02).
type NexosHomeAddressRequest struct {
	Address string `json:"address"`
}

// NexosHomeAddressResponse es lo encontrado. El punto va solo dentro del token.
type NexosHomeAddressResponse struct {
	FormattedAddress string    `json:"formattedAddress"`
	City             string    `json:"city"`
	AddressToken     string    `json:"addressToken"`
	ExpiresAt        time.Time `json:"expiresAt"`
	PlateDiffers     bool      `json:"plateDiffers"`
}

// NexosHomeAddressHandler busca una dirección a domicilio (#915). La firma y el
// vínculo del negocio ya se comprobaron en los middlewares de nexosaccess.
type NexosHomeAddressHandler struct {
	service *publicbooking.HomeAddressService
	logger  *slog.Logger
}

// NewNexosHomeAddressHandler construye el handler.
func NewNexosHomeAddressHandler(service *publicbooking.HomeAddressService, logger *slog.Logger) *NexosHomeAddressHandler {
	return &NexosHomeAddressHandler{service: service, logger: logger}
}

// ServeHTTP implementa http.Handler.
func (h *NexosHomeAddressHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	requestID := httpserver.RequestIDFromContext(r.Context())
	w.Header().Set("Cache-Control", "no-store")
	fail := func(err error) {
		var coded *publicbooking.CodedError
		if errors.As(err, &coded) {
			writeCodedProblem(w, requestID, coded)
			return
		}
		if appErr, ok := apperr.As(err); ok && appErr.Kind == apperr.KindRateLimited && appErr.RetryAfterSeconds > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(appErr.RetryAfterSeconds))
		}
		httpserver.WriteProblem(w, httpserver.Translate(err, requestID))
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		fail(apperr.Invalid("cuerpo de la solicitud ilegible"))
		return
	}
	var req NexosHomeAddressRequest
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || dec.More() {
		writeUnknownFieldOrInvalidJSONProblem(w, requestID)
		return
	}

	found, err := h.service.Lookup(r.Context(), httpserver.URLParam(r, slugParam), req.Address)
	if err != nil {
		fail(err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(NexosHomeAddressResponse{
		FormattedAddress: found.Formatted,
		City:             found.City,
		AddressToken:     found.Token,
		ExpiresAt:        found.ExpiresAt,
		PlateDiffers:     found.PlateDiffers,
	})
}

// writeCodedProblem escribe el Problem de un rechazo con código estable.
func writeCodedProblem(w http.ResponseWriter, requestID string, coded *publicbooking.CodedError) {
	problem := httpserver.Translate(coded.Cause, requestID)
	problem.Code = coded.Code
	if len(coded.Missing) == 0 {
		httpserver.WriteProblem(w, problem)
		return
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(problem.Status)
	_ = json.NewEncoder(w).Encode(struct {
		httpserver.Problem
		Missing []string `json:"missing"`
	}{problem, coded.Missing})
}
