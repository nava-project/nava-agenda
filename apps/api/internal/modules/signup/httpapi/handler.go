// Package httpapi expone el registro por invitación (issue #889, DEC-199). Sin sesión: el
// enlace es la credencial. Solo decodifica, llama al servicio y traduce errores.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"nava-agenda/internal/modules/signup"
	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/clientip"
	"nava-agenda/internal/platform/httpserver"
)

// maxLogoPart acota la lectura del logo: el límite de verdad (512 KiB) lo aplica ValidateLogo,
// esto solo evita leer más de lo necesario.
const maxLogoPart = 600 << 10

// Handler agrupa los dos endpoints públicos.
type Handler struct {
	service        *signup.Service
	trustedProxies clientip.TrustedProxies
}

// NewHandler construye el handler.
func NewHandler(service *signup.Service, trustedProxies clientip.TrustedProxies) *Handler {
	return &Handler{service: service, trustedProxies: trustedProxies}
}

// Status responde 204 si el enlace sigue vigente y 410 si no.
func (h *Handler) Status(w http.ResponseWriter, r *http.Request) {
	requestID := httpserver.RequestIDFromContext(r.Context())
	if err := h.service.Status(r.Context(), httpserver.URLParam(r, "token")); err != nil {
		writeError(w, err, requestID)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Register recibe el formulario (multipart: campos de texto y un logo opcional) y responde 201.
func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	requestID := httpserver.RequestIDFromContext(r.Context())
	rawIP, err := clientip.Resolve(r, h.trustedProxies)
	if err != nil {
		httpserver.WriteProblem(w, httpserver.Translate(apperr.Internal(err), requestID))
		return
	}

	if err := r.ParseMultipartForm(httpserver.MaxRequestBodyBytes); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			httpserver.WriteProblem(w, httpserver.Translate(err, requestID))
			return
		}
		httpserver.WriteProblem(w, httpserver.Translate(apperr.Invalid("el cuerpo debe ser multipart/form-data"), requestID))
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()

	req := signup.Request{
		Token:        httpserver.URLParam(r, "token"),
		Email:        r.FormValue("email"),
		Phone:        r.FormValue("phone"),
		FullName:     r.FormValue("fullName"),
		Password:     r.FormValue("password"),
		BusinessName: r.FormValue("businessName"),
		CompanyName:  r.FormValue("companyName"),
		BrandAccent:  r.FormValue("brandAccent"),
	}
	if file, header, err := r.FormFile("logo"); err == nil {
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, maxLogoPart+1))
		if err != nil {
			httpserver.WriteProblem(w, httpserver.Translate(apperr.Invalid("no se pudo leer el logo"), requestID))
			return
		}
		req.Logo, req.LogoType = data, header.Header.Get("Content-Type")
	}

	if err := h.service.Register(r.Context(), rawIP, req); err != nil {
		writeError(w, err, requestID)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "created"})
}

func writeError(w http.ResponseWriter, err error, requestID string) {
	if appErr, ok := apperr.As(err); ok && appErr.Kind == apperr.KindRateLimited && appErr.RetryAfterSeconds > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(appErr.RetryAfterSeconds))
	}
	httpserver.WriteProblem(w, httpserver.Translate(err, requestID))
}
