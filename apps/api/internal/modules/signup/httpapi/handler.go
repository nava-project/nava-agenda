// Package httpapi expone el registro por invitación (issue #889, DEC-199). Sin sesión: el
// enlace es la credencial. Solo decodifica, llama al servicio y traduce errores.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"math"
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

	// Ubicación del independiente (DEC-202); la cuenta de empresa no las envía.
	HasPhysicalLocation *bool    `json:"hasPhysicalLocation"`
	Address             string   `json:"address"`
	Latitude            *float64 `json:"latitude"`
	Longitude           *float64 `json:"longitude"`
	OffersHomeService   bool     `json:"offersHomeService"`
}

// SendCodeResponse dice cuánto vale el código y cuándo se puede pedir otro. Con una dirección
// ubicada trae también su punto para que el cliente lo reenvíe al verificar (DEC-202).
type SendCodeResponse struct {
	ExpiresInSeconds int      `json:"expiresInSeconds"`
	ResendInSeconds  int      `json:"resendInSeconds"`
	Latitude         *float64 `json:"latitude,omitempty"`
	Longitude        *float64 `json:"longitude,omitempty"`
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
		HasPhysicalLocation:  body.HasPhysicalLocation,
		Address:              body.Address,
		Latitude:             body.Latitude,
		Longitude:            body.Longitude,
		OffersHomeService:    body.OffersHomeService,
	})
	if err != nil {
		writeError(w, err, requestID)
		return
	}
	resp := SendCodeResponse{ExpiresInSeconds: sent.ExpiresInSeconds, ResendInSeconds: sent.ResendInSeconds}
	if sent.Point != nil {
		resp.Latitude, resp.Longitude = &sent.Point.Latitude, &sent.Point.Longitude
	}
	writeJSON(w, http.StatusOK, resp)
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
		Address:              r.FormValue("address"),
	}
	// Ubicación del independiente (DEC-202): campos opcionales; uno mal formado es 400.
	var formErr error
	if req.HasPhysicalLocation, formErr = formBool(r, "hasPhysicalLocation"); formErr != nil {
		httpserver.WriteProblem(w, httpserver.Translate(apperr.Invalid("hasPhysicalLocation debe ser true o false"), requestID))
		return
	}
	offers, formErr := formBool(r, "offersHomeService")
	if formErr != nil {
		httpserver.WriteProblem(w, httpserver.Translate(apperr.Invalid("offersHomeService debe ser true o false"), requestID))
		return
	}
	req.OffersHomeService = offers != nil && *offers
	if req.Latitude, formErr = formFloat(r, "latitude"); formErr != nil {
		httpserver.WriteProblem(w, httpserver.Translate(apperr.Invalid("latitude debe ser un número"), requestID))
		return
	}
	if req.Longitude, formErr = formFloat(r, "longitude"); formErr != nil {
		httpserver.WriteProblem(w, httpserver.Translate(apperr.Invalid("longitude debe ser un número"), requestID))
		return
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

// formBool lee un campo multipart booleano opcional: nil si no vino o vino vacío.
func formBool(r *http.Request, name string) (*bool, error) {
	raw := r.FormValue(name)
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil || (raw != "true" && raw != "false") {
		return nil, errors.New("booleano inválido")
	}
	return &v, nil
}

// formFloat lee un campo multipart numérico opcional: nil si no vino o vino vacío.
func formFloat(r *http.Request, name string) (*float64, error) {
	raw := r.FormValue(name)
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, errors.New("número inválido")
	}
	return &v, nil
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
