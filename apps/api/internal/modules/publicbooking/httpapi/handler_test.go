package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"nava-agenda/internal/platform/businesshours"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nava-agenda/internal/modules/publicbooking"
	"nava-agenda/internal/modules/publicbooking/httpapi"
	"nava-agenda/internal/platform/httpserver"
)

// fakeRepository es un doble en memoria de publicbooking.Repository: estas
// pruebas verifican el adaptador HTTP en aislamiento (extracción del
// parámetro de ruta, traducción de errores, forma de la respuesta), no
// PostgreSQL real (esa cobertura vive en
// internal/modules/publicbooking/postgres/repository_test.go).
type fakeRepository struct {
	profile publicbooking.BusinessProfile
	found   bool
	err     error
	calls   []string

	listResult publicbooking.PublicServiceListResult
	listFound  bool
	listErr    error

	professionalsResult publicbooking.PublicProfessionalListResult
	professionalsFound  bool
	professionalsErr    error

	photoResult publicbooking.PublicProfessionalPhoto
	photoFound  bool
	photoErr    error
	logoResult  publicbooking.PublicBusinessLogo
	logoFound   bool

	withServicesResult publicbooking.PublicProfessionalServicesListResult
	withServicesFound  bool
	withServicesErr    error
}

func (f *fakeRepository) ResolveBySlug(_ context.Context, slug string) (publicbooking.BusinessProfile, bool, error) {
	f.calls = append(f.calls, slug)
	return f.profile, f.found, f.err
}

func (f *fakeRepository) ListPublicServices(_ context.Context, slug string, _ *publicbooking.ServiceCursor, _ int) (publicbooking.PublicServiceListResult, bool, error) {
	f.calls = append(f.calls, slug)
	return f.listResult, f.listFound, f.listErr
}

func (f *fakeRepository) ListPublicProfessionals(_ context.Context, slug string, _ string) (publicbooking.PublicProfessionalListResult, bool, error) {
	f.calls = append(f.calls, slug)
	return f.professionalsResult, f.professionalsFound, f.professionalsErr
}

func (f *fakeRepository) GetPublicProfessionalPhoto(_ context.Context, slug string, _ string) (publicbooking.PublicProfessionalPhoto, bool, error) {
	f.calls = append(f.calls, slug)
	return f.photoResult, f.photoFound, f.photoErr
}

func (f *fakeRepository) GetPublicBusinessLogo(_ context.Context, slug string) (publicbooking.PublicBusinessLogo, bool, error) {
	f.calls = append(f.calls, slug)
	return f.logoResult, f.logoFound, nil
}

func (f *fakeRepository) ListPublicProfessionalsWithServices(_ context.Context, slug string) (publicbooking.PublicProfessionalServicesListResult, bool, error) {
	f.calls = append(f.calls, slug)
	return f.withServicesResult, f.withServicesFound, f.withServicesErr
}

var _ publicbooking.Repository = (*fakeRepository)(nil)

const validServiceID = "11111111-1111-1111-1111-111111111111"

func requestWithSlug(slug string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/public/businesses/"+slug, nil)
	return httpserver.RequestWithURLParam(req, "slug", slug)
}

func TestResolveBusinessHandler_Success_ReturnsPublicProfile(t *testing.T) {
	email := "contacto@ejemplo.test"
	phone := "+573001234567"
	repo := &fakeRepository{
		found: true,
		profile: publicbooking.BusinessProfile{
			Name: "Barbería Ejemplo", Timezone: "America/Bogota",
			ContactEmail: &email, ContactPhone: &phone,
			Vocabulary: publicbooking.Vocabulary{
				BusinessTerm: "estudio de uñas", BusinessTermGender: "masculine",
				ProfessionalTerm: "manicurista", ProfessionalTermPlural: "manicuristas",
				ProfessionalTermGender: "feminine",
			},
			BrandAccent: "emerald",
		},
	}
	h := httpapi.NewResolveBusinessHandler(publicbooking.NewService(repo))

	req := requestWithSlug("barberia-ejemplo")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var body httpapi.PublicBusinessProfileResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response body: %v", err)
	}
	if body.Name != "Barbería Ejemplo" || body.Timezone != "America/Bogota" {
		t.Fatalf("unexpected response: %+v", body)
	}
	// DEC-119: el vocabulario del negocio viaja tal como el negocio lo configuró.
	wantVocabulary := httpapi.PublicVocabularyResponse{
		BusinessTerm: "estudio de uñas", BusinessTermGender: "masculine",
		ProfessionalTerm: "manicurista", ProfessionalTermPlural: "manicuristas",
		ProfessionalTermGender: "feminine",
	}
	if body.Vocabulary != wantVocabulary {
		t.Fatalf("vocabulary = %+v, want %+v", body.Vocabulary, wantVocabulary)
	}
	if body.ContactEmail == nil || *body.ContactEmail != email {
		t.Fatalf("expected contactEmail=%q, got %v", email, body.ContactEmail)
	}
	// DEC-171: el color de marca viaja para que la reserva pinte con él.
	if body.BrandAccent != "emerald" {
		t.Fatalf("brandAccent = %q, want emerald", body.BrandAccent)
	}
	if len(repo.calls) != 1 || repo.calls[0] != "barberia-ejemplo" {
		t.Fatalf("expected exactly one ResolveBySlug call with the path slug, got %v", repo.calls)
	}

	// CA-090-04: el cuerpo nunca menciona un identificador interno ni el
	// slug mismo.
	raw := strings.ToLower(rec.Body.String())
	for _, forbidden := range []string{"businessid", "\"id\"", "slug"} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("CA-090-04: response body must never mention %q: %s", forbidden, raw)
		}
	}
}

func TestResolveBusinessHandler_NoContact_ReturnsNullNotOmitted(t *testing.T) {
	repo := &fakeRepository{
		found:   true,
		profile: publicbooking.BusinessProfile{Name: "Barbería Ejemplo", Timezone: "America/Bogota"},
	}
	h := httpapi.NewResolveBusinessHandler(publicbooking.NewService(repo))

	req := requestWithSlug("barberia-ejemplo")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var raw map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&raw); err != nil {
		t.Fatalf("decode response body: %v", err)
	}
	for _, field := range []string{"contactEmail", "contactPhone"} {
		v, present := raw[field]
		if !present {
			t.Fatalf("expected %q to be present (as null), it was omitted", field)
		}
		if v != nil {
			t.Fatalf("expected %q=null, got %v", field, v)
		}
	}
}

func TestResolveBusinessHandler_Location_NullWhenHiddenAndObjectWhenShown(t *testing.T) {
	hidden := &fakeRepository{found: true, profile: publicbooking.BusinessProfile{Name: "A", Timezone: "America/Bogota"}}
	rec := httptest.NewRecorder()
	httpapi.NewResolveBusinessHandler(publicbooking.NewService(hidden)).ServeHTTP(rec, requestWithSlug("a"))
	var raw map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if v, present := raw["location"]; !present || v != nil {
		t.Fatalf("sin ubicación visible, location debe viajar como null explícito, fue present=%v v=%v", present, v)
	}

	shown := &fakeRepository{found: true, profile: publicbooking.BusinessProfile{
		Name: "A", Timezone: "America/Bogota",
		Location: &publicbooking.Location{Address: "Calle 10 # 5-20, Bogotá", Latitude: 4.598056, Longitude: -74.076111},
	}}
	rec = httptest.NewRecorder()
	httpapi.NewResolveBusinessHandler(publicbooking.NewService(shown)).ServeHTTP(rec, requestWithSlug("a"))
	var body httpapi.PublicBusinessProfileResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Location == nil || body.Location.Address != "Calle 10 # 5-20, Bogotá" ||
		body.Location.Latitude != 4.598056 || body.Location.Longitude != -74.076111 {
		t.Fatalf("location = %+v", body.Location)
	}
}

func TestResolveBusinessHandler_NotFound_ReturnsUniform404(t *testing.T) {
	repo := &fakeRepository{found: false}
	h := httpapi.NewResolveBusinessHandler(publicbooking.NewService(repo))

	req := requestWithSlug("no-existe")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("expected Content-Type application/problem+json, got %q", ct)
	}
}

// TestResolveBusinessHandler_MalformedSlug_ReturnsSameUniform404AsUnknown
// cubre CA-090-02: la respuesta HTTP para un slug con forma imposible es
// indistinguible de la de un slug desconocido.
func TestResolveBusinessHandler_MalformedSlug_ReturnsSameUniform404AsUnknown(t *testing.T) {
	repo := &fakeRepository{found: false}
	h := httpapi.NewResolveBusinessHandler(publicbooking.NewService(repo))

	req := requestWithSlug("Bad%20Slug!")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestResolveBusinessHandler_RepositoryError_ReturnsSafe500(t *testing.T) {
	repo := &fakeRepository{err: errors.New("boom")}
	h := httpapi.NewResolveBusinessHandler(publicbooking.NewService(repo))

	req := requestWithSlug("barberia-ejemplo")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "boom") {
		t.Fatalf("CA-003-02: the internal cause must never reach the response body: %s", rec.Body.String())
	}
}

func requestWithSlugAndQuery(slug, rawQuery string) *http.Request {
	target := "/api/v1/public/businesses/" + slug + "/services"
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	req := httptest.NewRequest(http.MethodGet, target, nil)
	return httpserver.RequestWithURLParam(req, "slug", slug)
}

func TestListPublicServicesHandler_Success_ReturnsItems(t *testing.T) {
	desc := "Con lavado incluido"
	repo := &fakeRepository{
		listFound: true,
		listResult: publicbooking.PublicServiceListResult{
			Items: []publicbooking.PublicService{
				{ID: "8f3ac2b1-e4d5-46f6-a7c8-d9e0f1a2b3c4", Name: "Corte clásico", Description: &desc, DurationMinutes: 30, PriceCents: 4500000, Currency: "COP"},
			},
		},
	}
	h := httpapi.NewListPublicServicesHandler(publicbooking.NewService(repo))

	req := requestWithSlugAndQuery("barberia-ejemplo", "")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var body httpapi.PublicServiceListResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response body: %v", err)
	}
	if len(body.Items) != 1 {
		t.Fatalf("expected 1 item, got %+v", body.Items)
	}
	item := body.Items[0]
	if item.Name != "Corte clásico" || item.DurationMinutes != 30 || item.Price != "45000.00" || item.Currency != "COP" {
		t.Fatalf("unexpected item: %+v", item)
	}
	if item.Description == nil || *item.Description != desc {
		t.Fatalf("expected description=%q, got %v", desc, item.Description)
	}
	if body.NextCursor != nil {
		t.Fatalf("expected nextCursor=null for a single-item page, got %v", *body.NextCursor)
	}
}

func TestListPublicServicesHandler_Empty_ReturnsEmptyArrayNotNull(t *testing.T) {
	repo := &fakeRepository{listFound: true}
	h := httpapi.NewListPublicServicesHandler(publicbooking.NewService(repo))

	req := requestWithSlugAndQuery("barberia-ejemplo", "")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var raw map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&raw); err != nil {
		t.Fatalf("decode response body: %v", err)
	}
	items, ok := raw["items"].([]any)
	if !ok {
		t.Fatalf("expected items to be a JSON array, got %T: %v", raw["items"], raw["items"])
	}
	if len(items) != 0 {
		t.Fatalf("expected an empty array, got %v", items)
	}
}

func TestListPublicServicesHandler_NotFound_ReturnsUniform404(t *testing.T) {
	repo := &fakeRepository{listFound: false}
	h := httpapi.NewListPublicServicesHandler(publicbooking.NewService(repo))

	req := requestWithSlugAndQuery("no-existe", "")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestListPublicServicesHandler_InvalidLimit_Returns400(t *testing.T) {
	repo := &fakeRepository{listFound: true}
	h := httpapi.NewListPublicServicesHandler(publicbooking.NewService(repo))

	req := requestWithSlugAndQuery("barberia-ejemplo", "limit=-1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestListPublicServicesHandler_InvalidCursor_Returns400(t *testing.T) {
	repo := &fakeRepository{listFound: true}
	h := httpapi.NewListPublicServicesHandler(publicbooking.NewService(repo))

	req := requestWithSlugAndQuery("barberia-ejemplo", "cursor=no-es-un-cursor-valido")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestListPublicServicesHandler_RepositoryError_ReturnsSafe500(t *testing.T) {
	repo := &fakeRepository{listErr: errors.New("boom")}
	h := httpapi.NewListPublicServicesHandler(publicbooking.NewService(repo))

	req := requestWithSlugAndQuery("barberia-ejemplo", "")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "boom") {
		t.Fatalf("CA-003-02: the internal cause must never reach the response body: %s", rec.Body.String())
	}
}

func requestWithSlugAndServiceID(slug, serviceID string) *http.Request {
	target := "/api/v1/public/businesses/" + slug + "/services/" + serviceID + "/professionals"
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req = httpserver.RequestWithURLParam(req, "slug", slug)
	return httpserver.RequestWithURLParam(req, "serviceId", serviceID)
}

func TestListPublicProfessionalsHandler_OneProfessional_ReturnsSingleItem(t *testing.T) {
	repo := &fakeRepository{
		professionalsFound: true,
		professionalsResult: publicbooking.PublicProfessionalListResult{
			Items: []publicbooking.PublicProfessional{{ID: "8f3ac2b1-e4d5-46f6-a7c8-d9e0f1a2b3c4", FullName: "Juan Pérez"}},
		},
	}
	h := httpapi.NewListPublicProfessionalsHandler(publicbooking.NewService(repo))

	req := requestWithSlugAndServiceID("barberia-ejemplo", validServiceID)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var body httpapi.PublicProfessionalListResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response body: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].FullName != "Juan Pérez" {
		t.Fatalf("unexpected items: %+v", body.Items)
	}
}

func TestListPublicProfessionalsHandler_ZeroProfessionals_ReturnsEmptyArrayNotNull(t *testing.T) {
	repo := &fakeRepository{professionalsFound: true}
	h := httpapi.NewListPublicProfessionalsHandler(publicbooking.NewService(repo))

	req := requestWithSlugAndServiceID("barberia-ejemplo", validServiceID)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var raw map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&raw); err != nil {
		t.Fatalf("decode response body: %v", err)
	}
	items, ok := raw["items"].([]any)
	if !ok {
		t.Fatalf("expected items to be a JSON array, got %T: %v", raw["items"], raw["items"])
	}
	if len(items) != 0 {
		t.Fatalf("expected an empty array, got %v", items)
	}
}

func TestListPublicProfessionalsHandler_ManyProfessionals_ReturnsAllItemsInOrder(t *testing.T) {
	repo := &fakeRepository{
		professionalsFound: true,
		professionalsResult: publicbooking.PublicProfessionalListResult{
			Items: []publicbooking.PublicProfessional{
				{ID: "8f3ac2b1-e4d5-46f6-a7c8-d9e0f1a2b3c4", FullName: "Ana Gómez"},
				{ID: "1c9a7f2d-3b4e-4a5f-9c6d-7e8f9a0b1c2d", FullName: "Luis Rojas"},
			},
		},
	}
	h := httpapi.NewListPublicProfessionalsHandler(publicbooking.NewService(repo))

	req := requestWithSlugAndServiceID("barberia-ejemplo", validServiceID)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var body httpapi.PublicProfessionalListResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response body: %v", err)
	}
	if len(body.Items) != 2 || body.Items[0].FullName != "Ana Gómez" || body.Items[1].FullName != "Luis Rojas" {
		t.Fatalf("unexpected items: %+v", body.Items)
	}
}

func TestListPublicProfessionalsHandler_BusinessNotFound_ReturnsUniform404(t *testing.T) {
	repo := &fakeRepository{professionalsFound: false}
	h := httpapi.NewListPublicProfessionalsHandler(publicbooking.NewService(repo))

	req := requestWithSlugAndServiceID("no-existe", validServiceID)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestListPublicProfessionalsHandler_ForeignOrMalformedServiceID_ReturnsSameSuccessAsZeroProfessionals
// cubre CA-092-03: un serviceID ajeno, inexistente o malformado nunca
// produce un error distinto de "cero profesionales elegibles" -misma respuesta
// 200 con items=[], sin importar la causa concreta.
func TestListPublicProfessionalsHandler_ForeignOrMalformedServiceID_ReturnsSameSuccessAsZeroProfessionals(t *testing.T) {
	for _, serviceID := range []string{validServiceID, "no-es-un-uuid", "00000000-0000-0000-0000-000000000000"} {
		t.Run(serviceID, func(t *testing.T) {
			repo := &fakeRepository{professionalsFound: true}
			h := httpapi.NewListPublicProfessionalsHandler(publicbooking.NewService(repo))

			req := requestWithSlugAndServiceID("barberia-ejemplo", serviceID)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestListPublicProfessionalsHandler_RepositoryError_ReturnsSafe500(t *testing.T) {
	repo := &fakeRepository{professionalsErr: errors.New("boom")}
	h := httpapi.NewListPublicProfessionalsHandler(publicbooking.NewService(repo))

	req := requestWithSlugAndServiceID("barberia-ejemplo", validServiceID)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "boom") {
		t.Fatalf("CA-003-02: the internal cause must never reach the response body: %s", rec.Body.String())
	}
}

// --- DEC-127: descripción y fotografía en la lista y fotografía pública ----

func TestListPublicProfessionalsHandler_DescriptionAndPhotoVersion_AreExposed(t *testing.T) {
	description := "Fade, barba y navaja."
	version := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	repo := &fakeRepository{
		professionalsFound: true,
		professionalsResult: publicbooking.PublicProfessionalListResult{Items: []publicbooking.PublicProfessional{
			{ID: "8f3ac2b1-e4d5-46f6-a7c8-d9e0f1a2b3c4", FullName: "Juan Pérez", Description: &description, PhotoUpdatedAt: &version},
			{ID: "1c9a7f2d-3b4e-4a5f-9c6d-7e8f9a0b1c2d", FullName: "Luis Rojas"},
		}},
	}
	h := httpapi.NewListPublicProfessionalsHandler(publicbooking.NewService(repo))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, requestWithSlugAndServiceID("barberia-ejemplo", validServiceID))

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var raw struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&raw); err != nil {
		t.Fatalf("decode response body: %v", err)
	}
	if len(raw.Items) != 2 {
		t.Fatalf("expected 2 items, got %+v", raw.Items)
	}
	if raw.Items[0]["description"] != description || raw.Items[0]["photoUpdatedAt"] != "2026-09-30T12:00:00Z" {
		t.Fatalf("expected description and photo version on the first professional, got %+v", raw.Items[0])
	}
	// Sin descripción ni fotografía los campos viajan presentes con null
	// explícito (el contrato los declara obligatorios y nullable).
	for _, key := range []string{"description", "photoUpdatedAt"} {
		value, present := raw.Items[1][key]
		if !present || value != nil {
			t.Fatalf("expected %q present with null, got present=%v value=%v", key, present, value)
		}
	}
}

func requestWithSlugAndProfessionalID(slug, professionalID string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/public/businesses/"+slug+"/professionals/"+professionalID+"/photo", nil)
	req = httpserver.RequestWithURLParam(req, "slug", slug)
	return httpserver.RequestWithURLParam(req, "professionalId", professionalID)
}

func TestGetPublicProfessionalPhotoHandler_Success_ServesBytesWithETag(t *testing.T) {
	updated := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	repo := &fakeRepository{
		photoFound:  true,
		photoResult: publicbooking.PublicProfessionalPhoto{ContentType: "image/png", Data: []byte{0x89, 'P', 'N', 'G'}, UpdatedAt: updated},
	}
	h := httpapi.NewGetPublicProfessionalPhotoHandler(publicbooking.NewService(repo))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, requestWithSlugAndProfessionalID("barberia-ejemplo", validServiceID))

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("expected image/png, got %q", got)
	}
	if got := rec.Header().Get("ETag"); got == "" {
		t.Fatal("expected an ETag header")
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, max-age=3600" {
		t.Fatalf("expected a private cache policy for a person's portrait, got %q", got)
	}
	if rec.Body.Len() != 4 {
		t.Fatalf("expected the 4 image bytes, got %d", rec.Body.Len())
	}
}

func TestGetPublicProfessionalPhotoHandler_IfNoneMatch_Returns304WithoutBody(t *testing.T) {
	repo := &fakeRepository{
		photoFound:  true,
		photoResult: publicbooking.PublicProfessionalPhoto{ContentType: "image/png", Data: []byte{1}, UpdatedAt: time.Unix(1790769600, 0).UTC()},
	}
	h := httpapi.NewGetPublicProfessionalPhotoHandler(publicbooking.NewService(repo))

	first := httptest.NewRecorder()
	h.ServeHTTP(first, requestWithSlugAndProfessionalID("barberia-ejemplo", validServiceID))
	etag := first.Header().Get("ETag")

	req := requestWithSlugAndProfessionalID("barberia-ejemplo", validServiceID)
	req.Header.Set("If-None-Match", etag)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotModified {
		t.Fatalf("expected 304, got %d", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("expected an empty 304 body, got %d bytes", rec.Body.Len())
	}
}

func TestGetPublicProfessionalPhotoHandler_NotFound_ReturnsUniform404(t *testing.T) {
	h := httpapi.NewGetPublicProfessionalPhotoHandler(publicbooking.NewService(&fakeRepository{photoFound: false}))

	for _, professionalID := range []string{validServiceID, "no-es-un-uuid"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, requestWithSlugAndProfessionalID("barberia-ejemplo", professionalID))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("professionalId %q: expected 404, got %d", professionalID, rec.Code)
		}
	}
}

type fakeReviewsProvider struct {
	reviews publicbooking.GoogleReviews
	err     error
	calls   int
}

func (f *fakeReviewsProvider) Fetch(context.Context, string) (publicbooking.GoogleReviews, error) {
	f.calls++
	return f.reviews, f.err
}

func serveGoogleReviews(t *testing.T, repo *fakeRepository, provider publicbooking.GoogleReviewsProvider) *httptest.ResponseRecorder {
	t.Helper()
	service := publicbooking.NewService(repo)
	h := httpapi.NewGetPublicGoogleReviewsHandler(publicbooking.NewGoogleReviewsService(service, provider, nil))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, requestWithSlug("barberia-ejemplo"))
	return rec
}

func TestGetPublicGoogleReviewsHandler_Success_ReturnsRatingAndAttributedReviews(t *testing.T) {
	rating := 4.7
	text, url := "Excelente atención.", "https://www.google.com/maps/contrib/1"
	maps := "https://maps.google.com/?cid=1"
	provider := &fakeReviewsProvider{reviews: publicbooking.GoogleReviews{
		Rating: &rating, RatingCount: 128, MapsURL: &maps,
		Reviews: []publicbooking.GoogleReview{{AuthorName: "Camila R.", AuthorURL: &url, Rating: 5, Text: &text}},
	}}
	place := "ChIJabc"
	repo := &fakeRepository{found: true, profile: publicbooking.BusinessProfile{GooglePlaceID: &place}}

	rec := serveGoogleReviews(t, repo, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["rating"] != 4.7 || body["ratingCount"] != float64(128) || body["mapsUrl"] != maps {
		t.Fatalf("resumen mal serializado: %v", body)
	}
	reviews, _ := body["reviews"].([]any)
	if len(reviews) != 1 {
		t.Fatalf("expected 1 review, got %v", body["reviews"])
	}
	first := reviews[0].(map[string]any)
	// Forma exacta del contrato: las cinco claves siempre presentes (null explícito).
	for _, k := range []string{"authorName", "authorUrl", "rating", "text", "relativeTime"} {
		if _, ok := first[k]; !ok {
			t.Fatalf("la reseña debe traer %q siempre: %v", k, first)
		}
	}
	if first["authorName"] != "Camila R." || first["relativeTime"] != nil {
		t.Fatalf("reseña mal serializada: %v", first)
	}
}

func TestGetPublicGoogleReviewsHandler_NothingToShow_IsTheExplicitEmptyStructure(t *testing.T) {
	place := "ChIJabc"
	cases := map[string]struct {
		profile  publicbooking.BusinessProfile
		provider publicbooking.GoogleReviewsProvider
	}{
		"sin ficha":        {profile: publicbooking.BusinessProfile{}, provider: &fakeReviewsProvider{}},
		"sin credencial":   {profile: publicbooking.BusinessProfile{GooglePlaceID: &place}, provider: nil},
		"consulta fallida": {profile: publicbooking.BusinessProfile{GooglePlaceID: &place}, provider: &fakeReviewsProvider{err: publicbooking.ErrGoogleReviewsUnavailable}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rec := serveGoogleReviews(t, &fakeRepository{found: true, profile: tc.profile}, tc.provider)

			if rec.Code != http.StatusOK {
				t.Fatalf("CA-101-03: nunca un error visible, got %d: %s", rec.Code, rec.Body.String())
			}
			want := `{"rating":null,"ratingCount":0,"mapsUrl":null,"reviews":[]}`
			if got := strings.TrimSpace(rec.Body.String()); got != want {
				t.Fatalf("expected %s, got %s", want, got)
			}
		})
	}
}

func TestGetPublicGoogleReviewsHandler_UnknownSlug_Is404AndNeverCallsGoogle(t *testing.T) {
	provider := &fakeReviewsProvider{}
	rec := serveGoogleReviews(t, &fakeRepository{found: false}, provider)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
	if provider.calls != 0 {
		t.Fatal("sin negocio no se consulta a Google")
	}
}

func TestGetPublicGoogleReviewsHandler_NeverExposesThePlaceIDOrAnyKey(t *testing.T) {
	place := "ChIJsecretoDeLaFicha"
	rating := 4.0
	provider := &fakeReviewsProvider{reviews: publicbooking.GoogleReviews{Rating: &rating, Reviews: []publicbooking.GoogleReview{}}}
	rec := serveGoogleReviews(t, &fakeRepository{found: true, profile: publicbooking.BusinessProfile{GooglePlaceID: &place}}, provider)

	if strings.Contains(rec.Body.String(), place) || strings.Contains(strings.ToLower(rec.Body.String()), "key") {
		t.Fatalf("la respuesta no debe contener el Place ID ni claves: %s", rec.Body.String())
	}
}

// CA-107-04: sin horario, openingHours viaja como lista vacía y today como null
// explícito; con horario, los tramos salen en `HH:MM` (24:00 incluido) y today
// trae la fecha civil del local.
func TestResolveBusinessHandler_OpeningHours_EmptyListAndNullTodayOrTheWeek(t *testing.T) {
	none := &fakeRepository{found: true, profile: publicbooking.BusinessProfile{Name: "A", Timezone: "America/Bogota"}}
	rec := httptest.NewRecorder()
	httpapi.NewResolveBusinessHandler(publicbooking.NewService(none)).ServeHTTP(rec, requestWithSlug("a"))
	var raw map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if hours, ok := raw["openingHours"].([]any); !ok || len(hours) != 0 {
		t.Fatalf("sin horario, openingHours debe ser [] (no null): %v", raw["openingHours"])
	}
	if v, present := raw["today"]; !present || v != nil {
		t.Fatalf("sin horario, today debe viajar como null explícito: present=%v v=%v", present, v)
	}

	shop := &fakeRepository{found: true, profile: publicbooking.BusinessProfile{
		Name: "A", Timezone: "America/Bogota", ClosedOnHolidays: true,
		OpeningHours: []publicbooking.OpeningSegment{
			{Weekday: 2, Opens: 9*60 + 30, Closes: 19 * 60},
			{Weekday: 5, Opens: 20 * 60, Closes: 24 * 60},
		},
		// DEC-196: «hoy» sale de las jornadas; aquí una persona con esos mismos tramos. La forma
		// de la respuesta debe seguir siendo la de siempre (prueba de contrato del #880).
		Professionals: []businesshours.Professional{{
			Week: businesshours.Expand([]businesshours.Shift{
				{Weekday: 2, StartMinute: 9*60 + 30, DurationMinutes: 9*60 + 30},
				{Weekday: 5, StartMinute: 20 * 60, DurationMinutes: 4 * 60},
			}),
			ClosesOnHolidays: true,
		}},
	}}
	tuesday := func() time.Time { return time.Date(2026, 11, 17, 15, 0, 0, 0, time.UTC) }
	rec = httptest.NewRecorder()
	httpapi.NewResolveBusinessHandler(publicbooking.NewService(shop).WithOpeningCalendar(tuesday, nil)).
		ServeHTTP(rec, requestWithSlug("a"))
	var body httpapi.PublicBusinessProfileResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	want := []httpapi.PublicOpeningSegmentResponse{
		{DayOfWeek: "TUESDAY", Opens: "09:30", Closes: "19:00"},
		{DayOfWeek: "FRIDAY", Opens: "20:00", Closes: "24:00"},
	}
	if len(body.OpeningHours) != 2 || body.OpeningHours[0] != want[0] || body.OpeningHours[1] != want[1] || !body.ClosedOnHolidays {
		t.Fatalf("openingHours = %+v closedOnHolidays=%v", body.OpeningHours, body.ClosedOnHolidays)
	}
	if body.Today == nil || body.Today.Date != "2026-11-17" || body.Today.DayOfWeek != "TUESDAY" ||
		body.Today.Holiday != nil || len(body.Today.Hours) != 1 || body.Today.Hours[0].Opens != "09:30" {
		t.Fatalf("today = %+v", body.Today)
	}
}

func TestGetPublicBusinessLogoHandler_ServesBytesWithETagAndPublicCache(t *testing.T) {
	updated := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	repo := &fakeRepository{logoFound: true, logoResult: publicbooking.PublicBusinessLogo{
		ContentType: "image/png", Data: []byte{0x89, 'P', 'N', 'G'}, UpdatedAt: updated}}
	h := httpapi.NewGetPublicBusinessLogoHandler(publicbooking.NewService(repo))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, requestWithSlug("barberia-ejemplo"))

	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("expected 200 image/png, got %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	// El logo es la marca pública del negocio: sí se cachea, y nunca se adivina el tipo.
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=3600" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("falta X-Content-Type-Options: nosniff")
	}

	etag := rec.Header().Get("ETag")
	req := requestWithSlug("barberia-ejemplo")
	req.Header.Set("If-None-Match", etag)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("expected an empty 304, got %d (%d bytes)", rec.Code, rec.Body.Len())
	}
}

func TestGetPublicBusinessLogoHandler_NoLogoOrUnknownSlug_Returns404(t *testing.T) {
	h := httpapi.NewGetPublicBusinessLogoHandler(publicbooking.NewService(&fakeRepository{logoFound: false}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, requestWithSlug("sin-logo"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}
