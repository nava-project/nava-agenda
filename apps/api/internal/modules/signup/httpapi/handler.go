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

// Handler agrupa los tres endpoints públicos.
type Handler struct {
	service        *signup.Service
	trustedProxies clientip.TrustedProxies
}

// NewHandler construye el handler.
func NewHandler(service *signup.Service, trustedProxies clientip.TrustedProxies) *Handler {
	return &Handler{service: service, trustedProxies: trustedProxies}
}

// StatusResponse es lo que la pantalla necesita saber de una invitación vigente.
type StatusResponse struct {
	AccountType string   `json:"accountType"`
	Channels    []string `json:"channels"`
}

// Status responde 200 con el tipo de cuenta y los canales del código si el enlace sigue vigente, y
// 410 si no.
func (h *Handler) Status(w http.ResponseWriter, r *http.Request) {
	requestID := httpserver.RequestIDFromContext(r.Context())
	info, err := h.service.Status(r.Context(), httpserver.URLParam(r, "token"))
	if err != nil {
		writeError(w, err, requestID)
		return
	}
	writeJSON(w, http.StatusOK, StatusResponse{AccountType: info.AccountType, Channels: info.Channels})
}

// SendCodeRequest es el formulario sin el logo ni el código: lo que se valida antes de enviar el código.
type SendCodeRequest struct {
	Email                string `json:"email"`
	Phone                string `json:"phone"`
	FullName             string `json:"fullName"`
	Password             string `json:"password"`
	PasswordConfirmation string `json:"passwordConfirmation"`
	BusinessName         string `json:"businessName"`
	BrandAccent          string `json:"brandAccent"`
	Channel              string `json:"channel"`
}

// SendCodeResponse dice cuánto vale el código y cuándo se puede pedir otro.
type SendCodeResponse struct {
	ExpiresInSeconds int `json:"expiresInSeconds"`
	ResendInSeconds  int `json:"resendInSeconds"`
}

// SendCode valida el formulario y envía el código de verificación; responde 200. No crea la cuenta.
func (h *Handler) SendCode(w http.ResponseWriter, r *http.Request) {
	requestID := httpserver.RequestIDFromContext(r.Context())
	rawIP, err := clientip.Resolve(r, h.trustedProxies)
	if err != nil {
		httpserver.WriteProblem(w, httpserver.Translate(apperr.Internal(err), requestID))
		return
	}
	var body SendCodeRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || dec.More() {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			httpserver.WriteProblem(w, httpserver.Translate(err, requestID))
			return
		}
		httpserver.WriteProblem(w, httpserver.Translate(apperr.Invalid("el cuerpo debe ser JSON con los campos del formulario"), requestID))
		return
	}
	sent, err := h.service.SendCode(r.Context(), rawIP, signup.Request{
		Token:                httpserver.URLParam(r, "token"),
		Email:                body.Email,
		Phone:                body.Phone,
		FullName:             body.FullName,
		Password:             body.Password,
		PasswordConfirmation: body.PasswordConfirmation,
		BusinessName:         body.BusinessName,
		BrandAccent:          body.BrandAccent,
		Channel:              body.Channel,
	})
	if err != nil {
		writeError(w, err, requestID)
		return
	}
	writeJSON(w, http.StatusOK, SendCodeResponse{ExpiresInSeconds: sent.ExpiresInSeconds, ResendInSeconds: sent.ResendInSeconds})
}

// Register recibe el formulario con el código (multipart: campos de texto y un logo opcional) y
// responde 201.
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
		BrandAccent:  r.FormValue("brandAccent"),
		Channel:      r.FormValue("channel"),
		Code:         r.FormValue("code"),

		PasswordConfirmation: r.FormValue("passwordConfirmation"),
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
	writeJSON(w, http.StatusCreated, map[string]string{"status": "created"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, err error, requestID string) {
	if appErr, ok := apperr.As(err); ok && appErr.Kind == apperr.KindRateLimited && appErr.RetryAfterSeconds > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(appErr.RetryAfterSeconds))
	}
	httpserver.WriteProblem(w, httpserver.Translate(err, requestID))
}
