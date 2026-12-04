package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	"nava-agenda/internal/modules/auth"
	"nava-agenda/internal/modules/shops"
	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/httpserver"
)

// LogoHandler expone el logo del negocio en /private/settings/brand/logo (DEC-195):
// PUT con el cuerpo binario, GET con ETag y DELETE idempotente. PUT es idempotente por
// naturaleza, así que no lleva Idempotency-Key.
type LogoHandler struct {
	service *shops.LogoService
}

// NewLogoHandler construye el handler del logo.
func NewLogoHandler(service *shops.LogoService) *LogoHandler { return &LogoHandler{service: service} }

// LogoResponse es la respuesta de PUT: la versión nueva del logo.
type LogoResponse struct {
	LogoUpdatedAt time.Time `json:"logoUpdatedAt"`
}

func principalOrProblem(w http.ResponseWriter, r *http.Request, requestID string) (auth.Principal, bool) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		httpserver.WriteProblem(w, httpserver.Translate(
			apperr.Internal(errors.New("shops: falta el principal de sesión en el contexto")), requestID))
	}
	return principal, ok
}

// Put reemplaza el logo. La cabecera solo declara la intención: el servicio decide el
// formato por los bytes y exige que coincidan.
func (h *LogoHandler) Put(w http.ResponseWriter, r *http.Request) {
	requestID := httpserver.RequestIDFromContext(r.Context())
	principal, ok := principalOrProblem(w, r, requestID)
	if !ok {
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || (mediaType != shops.LogoContentTypeJPEG && mediaType != shops.LogoContentTypePNG) {
		httpserver.WriteProblem(w, httpserver.Translate(
			apperr.Validation("el logo debe enviarse como image/jpeg o image/png"), requestID))
		return
	}
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			httpserver.WriteProblem(w, httpserver.Translate(err, requestID))
			return
		}
		httpserver.WriteProblem(w, httpserver.Translate(apperr.Invalid("cuerpo de la solicitud ilegible"), requestID))
		return
	}
	updatedAt, err := h.service.Set(r.Context(), principal.BusinessID, mediaType, data)
	if err != nil {
		httpserver.WriteProblem(w, httpserver.Translate(err, requestID))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(LogoResponse{LogoUpdatedAt: updatedAt})
}

// Get sirve los bytes con ETag; el cliente versiona la URL con `logoUpdatedAt`.
func (h *LogoHandler) Get(w http.ResponseWriter, r *http.Request) {
	requestID := httpserver.RequestIDFromContext(r.Context())
	principal, ok := principalOrProblem(w, r, requestID)
	if !ok {
		return
	}
	logo, err := h.service.Get(r.Context(), principal.BusinessID)
	if err != nil {
		httpserver.WriteProblem(w, httpserver.Translate(err, requestID))
		return
	}
	WriteLogo(w, r, logo, "private, max-age=3600")
}

// Delete quita el logo; idempotente.
func (h *LogoHandler) Delete(w http.ResponseWriter, r *http.Request) {
	requestID := httpserver.RequestIDFromContext(r.Context())
	principal, ok := principalOrProblem(w, r, requestID)
	if !ok {
		return
	}
	if err := h.service.Remove(r.Context(), principal.BusinessID); err != nil {
		httpserver.WriteProblem(w, httpserver.Translate(err, requestID))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// WriteLogo escribe un logo con su validador ETag y responde 304 si el cliente ya lo tiene.
// Lo comparten el endpoint privado y el público.
func WriteLogo(w http.ResponseWriter, r *http.Request, logo shops.StoredLogo, cacheControl string) {
	etag := `"` + strconv.FormatInt(logo.UpdatedAt.UnixMicro(), 10) + `"`
	header := w.Header()
	header.Set("ETag", etag)
	header.Set("Cache-Control", cacheControl)
	// nosniff: la imagen se sirve con su tipo y nada más.
	header.Set("X-Content-Type-Options", "nosniff")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	header.Set("Content-Type", logo.ContentType)
	header.Set("Content-Length", strconv.Itoa(len(logo.Data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(logo.Data)
}
