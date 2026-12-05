package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"nava-agenda/internal/modules/access"
	"nava-agenda/internal/modules/shops"
	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/httpserver"
	"nava-agenda/internal/platform/noticetext"
)

// ProfessionalNoticeResponse son los avisos de un profesional (DEC-198, DEC-200).
type ProfessionalNoticeResponse struct {
	ProfessionalID    string  `json:"professionalId"`
	ProfessionalName  string  `json:"professionalName"`
	NoticeEmail       *string `json:"noticeEmail"`
	NoticePhone       *string `json:"noticePhone"`
	Channel           string  `json:"channel"`
	NotifyNew         bool    `json:"notifyNew"`
	NotifyCancelled   bool    `json:"notifyCancelled"`
	NotifyRescheduled bool    `json:"notifyRescheduled"`
	DigestEnabled     bool    `json:"digestEnabled"`
	DigestTime        string  `json:"digestTime"`
	LeadEnabled       bool    `json:"leadEnabled"`
	LeadMinutes       int     `json:"leadMinutes"`
}

// ProfessionalNoticeListResponse es la lista de GET /private/settings/professional-notices.
type ProfessionalNoticeListResponse struct {
	Items       []ProfessionalNoticeResponse `json:"items"`
	LeadOptions []int                        `json:"leadOptions"`
	// WhatsAppAvailable dice si el despliegue puede avisar por WhatsApp (bandera encendida).
	WhatsAppAvailable bool `json:"whatsappAvailable"`
}

// PutProfessionalNoticeRequest es el cuerpo de PUT .../professional-notices/{professionalId}.
// Cerrado: un campo desconocido se rechaza.
type PutProfessionalNoticeRequest struct {
	NoticeEmail *string `json:"noticeEmail"`
	// NoticePhone y Channel solo se aceptan con WhatsApp disponible; ausente rige como
	// «sin teléfono» y «correo».
	NoticePhone       *string `json:"noticePhone"`
	Channel           *string `json:"channel"`
	NotifyNew         bool    `json:"notifyNew"`
	NotifyCancelled   bool    `json:"notifyCancelled"`
	NotifyRescheduled bool    `json:"notifyRescheduled"`
	DigestEnabled     bool    `json:"digestEnabled"`
	DigestTime        string  `json:"digestTime"`
	LeadEnabled       bool    `json:"leadEnabled"`
	LeadMinutes       int     `json:"leadMinutes"`
}

// ProfessionalNoticeTemplateResponse es el texto vigente de un aviso.
type ProfessionalNoticeTemplateResponse struct {
	Kind           string   `json:"kind"`
	Subject        string   `json:"subject"`
	Body           string   `json:"body"`
	Custom         bool     `json:"custom"`
	DefaultSubject string   `json:"defaultSubject"`
	DefaultBody    string   `json:"defaultBody"`
	Placeholders   []string `json:"placeholders"`
}

// ProfessionalNoticeTemplateListResponse es la lista de GET .../professional-notice-templates.
type ProfessionalNoticeTemplateListResponse struct {
	Items []ProfessionalNoticeTemplateResponse `json:"items"`
}

// PutProfessionalNoticeTemplateRequest es el cuerpo de PUT .../professional-notice-templates/{kind}.
type PutProfessionalNoticeTemplateRequest struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

const noticeKindURLParam = "kind"

// ProfessionalNoticeHandler expone los avisos por correo al profesional (DEC-198):
//   - GET    /private/settings/professional-notices
//   - PUT    /private/settings/professional-notices/{professionalId}
//   - GET    /private/settings/professional-notice-templates
//   - PUT    /private/settings/professional-notice-templates/{kind}
//   - DELETE /private/settings/professional-notice-templates/{kind}
type ProfessionalNoticeHandler struct {
	service *shops.ProfessionalNoticeService
}

// NewProfessionalNoticeHandler construye el handler.
func NewProfessionalNoticeHandler(service *shops.ProfessionalNoticeService) *ProfessionalNoticeHandler {
	return &ProfessionalNoticeHandler{service: service}
}

func decodeClosedBody(w http.ResponseWriter, r *http.Request, requestID string, into any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			httpserver.WriteProblem(w, httpserver.Translate(err, requestID))
			return false
		}
		httpserver.WriteProblem(w, httpserver.Translate(
			apperr.Invalid("cuerpo JSON inválido o con un campo desconocido"), requestID))
		return false
	}
	if dec.More() {
		httpserver.WriteProblem(w, httpserver.Translate(
			apperr.Invalid("cuerpo JSON inválido o con un campo desconocido"), requestID))
		return false
	}
	return true
}

func writeNoticeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(v)
}

func newProfessionalNoticeResponse(s shops.ProfessionalNoticeSetting) ProfessionalNoticeResponse {
	resp := ProfessionalNoticeResponse{
		ProfessionalID: s.ProfessionalID, ProfessionalName: s.ProfessionalName,
		NotifyNew: s.NotifyNew, NotifyCancelled: s.NotifyCancelled, NotifyRescheduled: s.NotifyRescheduled,
		DigestEnabled: s.DigestEnabled, DigestTime: s.DigestTime, LeadEnabled: s.LeadEnabled, LeadMinutes: s.LeadMinutes,
		Channel: s.Channel,
	}
	if s.NoticeEmail != "" {
		email := s.NoticeEmail
		resp.NoticeEmail = &email
	}
	if s.NoticePhone != "" {
		phone := s.NoticePhone
		resp.NoticePhone = &phone
	}
	return resp
}

// List atiende GET /private/settings/professional-notices.
func (h *ProfessionalNoticeHandler) List(w http.ResponseWriter, r *http.Request) {
	requestID := httpserver.RequestIDFromContext(r.Context())
	businessID, ok := principalBusinessID(w, r, requestID)
	if !ok {
		return
	}
	items, err := h.service.List(r.Context(), businessID)
	if err != nil {
		httpserver.WriteProblem(w, httpserver.Translate(err, requestID))
		return
	}
	// DEC-173: una cuenta de empleado solo ve los avisos de su propio profesional.
	scope := access.ScopeFromContext(r.Context())
	resp := ProfessionalNoticeListResponse{
		Items:       make([]ProfessionalNoticeResponse, 0, len(items)),
		LeadOptions: shops.ProfessionalNoticeLeadOptions, WhatsAppAvailable: h.service.WhatsAppAvailable(),
	}
	for _, it := range items {
		if scope.Owns(it.ProfessionalID) {
			resp.Items = append(resp.Items, newProfessionalNoticeResponse(it))
		}
	}
	writeNoticeJSON(w, resp)
}

// Put atiende PUT /private/settings/professional-notices/{professionalId}.
func (h *ProfessionalNoticeHandler) Put(w http.ResponseWriter, r *http.Request) {
	requestID := httpserver.RequestIDFromContext(r.Context())
	businessID, ok := principalBusinessID(w, r, requestID)
	if !ok {
		return
	}
	var req PutProfessionalNoticeRequest
	if !decodeClosedBody(w, r, requestID, &req) {
		return
	}
	in := shops.ProfessionalNoticeInput{
		NotifyNew: req.NotifyNew, NotifyCancelled: req.NotifyCancelled, NotifyRescheduled: req.NotifyRescheduled,
		DigestEnabled: req.DigestEnabled, DigestTime: req.DigestTime,
		LeadEnabled: req.LeadEnabled, LeadMinutes: req.LeadMinutes,
	}
	if req.NoticeEmail != nil {
		in.NoticeEmail = *req.NoticeEmail
	}
	if req.NoticePhone != nil {
		in.NoticePhone = *req.NoticePhone
	}
	if req.Channel != nil {
		in.Channel = *req.Channel
	}
	saved, err := h.service.Put(r.Context(), businessID, httpserver.URLParam(r, professionalIDURLParam), in)
	if err != nil {
		httpserver.WriteProblem(w, httpserver.Translate(err, requestID))
		return
	}
	writeNoticeJSON(w, newProfessionalNoticeResponse(saved))
}

func newTemplateResponse(t shops.ProfessionalNoticeTemplate) ProfessionalNoticeTemplateResponse {
	return ProfessionalNoticeTemplateResponse{
		Kind: string(t.Kind), Subject: t.Subject, Body: t.Body, Custom: t.Custom,
		DefaultSubject: t.DefaultSubject, DefaultBody: t.DefaultBody, Placeholders: t.Placeholders,
	}
}

// ListTemplates atiende GET /private/settings/professional-notice-templates.
func (h *ProfessionalNoticeHandler) ListTemplates(w http.ResponseWriter, r *http.Request) {
	requestID := httpserver.RequestIDFromContext(r.Context())
	businessID, ok := principalBusinessID(w, r, requestID)
	if !ok {
		return
	}
	templates, err := h.service.Templates(r.Context(), businessID)
	if err != nil {
		httpserver.WriteProblem(w, httpserver.Translate(err, requestID))
		return
	}
	resp := ProfessionalNoticeTemplateListResponse{Items: make([]ProfessionalNoticeTemplateResponse, 0, len(templates))}
	for _, t := range templates {
		resp.Items = append(resp.Items, newTemplateResponse(t))
	}
	writeNoticeJSON(w, resp)
}

// PutTemplate atiende PUT /private/settings/professional-notice-templates/{kind}.
func (h *ProfessionalNoticeHandler) PutTemplate(w http.ResponseWriter, r *http.Request) {
	requestID := httpserver.RequestIDFromContext(r.Context())
	businessID, ok := principalBusinessID(w, r, requestID)
	if !ok {
		return
	}
	var req PutProfessionalNoticeTemplateRequest
	if !decodeClosedBody(w, r, requestID, &req) {
		return
	}
	saved, err := h.service.PutTemplate(r.Context(), businessID,
		noticetext.Kind(httpserver.URLParam(r, noticeKindURLParam)),
		noticetext.Template{Subject: req.Subject, Body: req.Body})
	if err != nil {
		httpserver.WriteProblem(w, httpserver.Translate(err, requestID))
		return
	}
	writeNoticeJSON(w, newTemplateResponse(saved))
}

// ResetTemplate atiende DELETE /private/settings/professional-notice-templates/{kind}.
func (h *ProfessionalNoticeHandler) ResetTemplate(w http.ResponseWriter, r *http.Request) {
	requestID := httpserver.RequestIDFromContext(r.Context())
	businessID, ok := principalBusinessID(w, r, requestID)
	if !ok {
		return
	}
	restored, err := h.service.ResetTemplate(r.Context(), businessID,
		noticetext.Kind(httpserver.URLParam(r, noticeKindURLParam)))
	if err != nil {
		httpserver.WriteProblem(w, httpserver.Translate(err, requestID))
		return
	}
	writeNoticeJSON(w, newTemplateResponse(restored))
}
