// Pruebas de contrato de HU-090: comparan el handler real contra el
// OpenAPI fuente (api/openapi/paths/public-booking.yaml y sus schemas), sin
// depender de Node/Redocly (mismo criterio que
// internal/modules/shops/httpapi/contract_test.go): se lee el YAML fuente
// directamente, no el bundle de dist/.
package httpapi_test

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

type schemaDoc struct {
	Properties map[string]any `yaml:"properties"`
	Required   []string       `yaml:"required"`
}

type parameter struct {
	Name     string `yaml:"name"`
	In       string `yaml:"in"`
	Required bool   `yaml:"required"`
}

type operation struct {
	OperationID string         `yaml:"operationId"`
	Security    []any          `yaml:"security"`
	Parameters  []parameter    `yaml:"parameters"`
	Responses   map[string]any `yaml:"responses"`
}

type publicBusinessPathFile struct {
	BusinessBySlug struct {
		Get operation `yaml:"get"`
	} `yaml:"/public/businesses/{slug}"`
}

func findRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("no se pudo obtener el directorio de trabajo: %v", err)
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "redocly.yaml")); statErr == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no se encontró redocly.yaml subiendo desde el directorio de la prueba")
		}
		dir = parent
	}
}

func loadYAML[T any](t *testing.T, relPath string) T {
	t.Helper()
	full := filepath.Join(findRepoRoot(t), filepath.FromSlash(relPath))
	raw, err := os.ReadFile(full)
	if err != nil {
		t.Fatalf("no se pudo leer %s: %v", full, err)
	}
	var v T
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatalf("no se pudo interpretar %s: %v", full, err)
	}
	return v
}

// TestContract_PublicBusinessProfileSchema_MatchesDTOFields verifica que
// httpapi.PublicBusinessProfileResponse (name, timezone, contactEmail,
// contactPhone, vocabulary, location, offersHomeService, brandAccent,
// openingHours, closedOnHolidays, today) coincide exactamente con las propiedades y los required de
// PublicBusinessProfile.yaml (CA-090-04: nunca un identificador interno
// ni el slug mismo).
func TestContract_PublicBusinessProfileSchema_MatchesDTOFields(t *testing.T) {
	schema := loadYAML[schemaDoc](t, "api/openapi/components/schemas/PublicBusinessProfile.yaml")
	want := []string{"name", "timezone", "contactEmail", "contactPhone", "vocabulary", "location", "offersHomeService", "brandAccent",
		"logoUpdatedAt", "openingHours", "closedOnHolidays", "today"}

	if len(schema.Properties) != len(want) {
		t.Fatalf("expected %d properties, schema has %d: %v", len(want), len(schema.Properties), schema.Properties)
	}
	for _, prop := range want {
		if _, ok := schema.Properties[prop]; !ok {
			t.Errorf("schema no declara la propiedad %q", prop)
		}
	}
	for _, forbidden := range []string{"id", "businessId", "slug"} {
		if _, ok := schema.Properties[forbidden]; ok {
			t.Fatalf("CA-090-04: el contrato público nunca debe declarar %q", forbidden)
		}
	}
	for _, wantReq := range want {
		found := false
		for _, r := range schema.Required {
			if r == wantReq {
				found = true
			}
		}
		if !found {
			t.Errorf("schema no marca %q como required", wantReq)
		}
	}
}

// TestContract_PublicLocationSchema_MatchesDTOFields verifica que
// httpapi.PublicLocationResponse (address, latitude, longitude) coincide con
// PublicLocation.yaml (DEC-130): nada más que lo necesario para dibujar el mapa.
func TestContract_PublicLocationSchema_MatchesDTOFields(t *testing.T) {
	schema := loadYAML[schemaDoc](t, "api/openapi/components/schemas/PublicLocation.yaml")
	want := []string{"address", "latitude", "longitude"}

	if len(schema.Properties) != len(want) {
		t.Fatalf("expected %d properties, schema has %d: %v", len(want), len(schema.Properties), schema.Properties)
	}
	for _, prop := range want {
		if _, ok := schema.Properties[prop]; !ok {
			t.Errorf("schema no declara la propiedad %q", prop)
		}
	}
	if len(schema.Required) != len(want) {
		t.Errorf("las tres propiedades son obligatorias, required = %v", schema.Required)
	}
}

// TestContract_ResolvePublicBusinessOperation_MethodPathSecurityAndResponses
// verifica que el path fuente declara exactamente la operación pública sin
// sesión (security: []), el parámetro slug obligatorio en la ruta y los
// códigos que el handler realmente produce (200, 404 uniforme, 500), sin
// inventar códigos no ejercitados (en particular, SIN 401: esta operación
// nunca exige sesión).
func TestContract_ResolvePublicBusinessOperation_MethodPathSecurityAndResponses(t *testing.T) {
	doc := loadYAML[publicBusinessPathFile](t, "api/openapi/paths/public-booking.yaml")
	op := doc.BusinessBySlug.Get

	if op.OperationID != "resolvePublicBusiness" {
		t.Fatalf("expected operationId resolvePublicBusiness, got %q", op.OperationID)
	}
	if len(op.Security) != 0 {
		t.Fatalf("CA-090-01: esta operación nunca exige sesión, security debe ser [], got %v", op.Security)
	}

	if len(op.Parameters) != 1 || op.Parameters[0].Name != "slug" || op.Parameters[0].In != "path" || !op.Parameters[0].Required {
		t.Fatalf("expected exactly one required path parameter named slug, got %+v", op.Parameters)
	}

	wantStatuses := []string{"200", "404", "500"}
	for _, s := range wantStatuses {
		if _, ok := op.Responses[s]; !ok {
			t.Errorf("el contrato no documenta la respuesta %s, pero el handler la produce", s)
		}
	}
	if len(op.Responses) != len(wantStatuses) {
		t.Errorf("el contrato documenta %d respuestas, se esperaban exactamente %d (%v); revisa que no sobre ni falte una",
			len(op.Responses), len(wantStatuses), wantStatuses)
	}
}

// TestContract_OpenAPIYAML_RegistersPublicBusinessPath confirma que
// openapi.yaml registra el path bajo el mismo documento raíz que las demás
// operaciones públicas, con la misma técnica de referencia JSON pointer.
func TestContract_OpenAPIYAML_RegistersPublicBusinessPath(t *testing.T) {
	type pathsDoc struct {
		Paths map[string]any `yaml:"paths"`
	}
	doc := loadYAML[pathsDoc](t, "api/openapi/openapi.yaml")

	if _, ok := doc.Paths["/public/businesses/{slug}"]; !ok {
		t.Fatal("openapi.yaml no registra paths./public/businesses/{slug}")
	}
}

// TestContract_PublicProfessionalResponseSchema_MatchesDTOFields verifica que
// httpapi.PublicProfessionalResponse (id, fullName, description, photoUpdatedAt y,
// por DEC-128, rating/ratingCount) coincide exactamente con
// PublicProfessionalResponse.yaml y que todos son obligatorios (nullable, pero
// siempre presentes).
func TestContract_PublicProfessionalResponseSchema_MatchesDTOFields(t *testing.T) {
	schema := loadYAML[schemaDoc](t, "api/openapi/components/schemas/PublicProfessionalResponse.yaml")
	want := []string{"id", "fullName", "description", "photoUpdatedAt", "rating", "ratingCount"}
	if len(schema.Properties) != len(want) {
		t.Fatalf("expected %d properties, schema has %d: %v", len(want), len(schema.Properties), schema.Properties)
	}
	for _, name := range want {
		if _, ok := schema.Properties[name]; !ok {
			t.Errorf("PublicProfessionalResponse.yaml no declara %q", name)
		}
		required := false
		for _, r := range schema.Required {
			required = required || r == name
		}
		if !required {
			t.Errorf("PublicProfessionalResponse.yaml debe exigir %q (nullable, pero siempre presente)", name)
		}
	}
}

// TestContract_GetPublicProfessionalPhotoOperation_MethodPathSecurityAndResponses
// verifica que la foto pública es una operación sin sesión (security: []) con
// slug y professionalId en la ruta y exactamente los códigos que el handler produce
// (200, 304, 404 uniforme, 500; sin 401: nunca exige sesión).
func TestContract_GetPublicProfessionalPhotoOperation_MethodPathSecurityAndResponses(t *testing.T) {
	type photoPathFile struct {
		Photo struct {
			Get operation `yaml:"get"`
		} `yaml:"/public/businesses/{slug}/professionals/{professionalId}/photo"`
	}
	doc := loadYAML[photoPathFile](t, "api/openapi/paths/public-booking.yaml")
	op := doc.Photo.Get

	if op.OperationID != "getPublicProfessionalPhoto" {
		t.Fatalf("expected operationId getPublicProfessionalPhoto, got %q", op.OperationID)
	}
	if len(op.Security) != 0 {
		t.Fatalf("DEC-127: la foto pública nunca exige sesión, security debe ser [], got %v", op.Security)
	}

	paths := map[string]bool{}
	for _, p := range op.Parameters {
		if p.In == "path" && p.Required {
			paths[p.Name] = true
		}
	}
	if !paths["slug"] || !paths["professionalId"] {
		t.Fatalf("expected required path parameters slug and professionalId, got %+v", op.Parameters)
	}

	wantStatuses := []string{"200", "304", "404", "500"}
	for _, s := range wantStatuses {
		if _, ok := op.Responses[s]; !ok {
			t.Errorf("el contrato no documenta la respuesta %s, pero el handler la produce", s)
		}
	}
	if len(op.Responses) != len(wantStatuses) {
		t.Errorf("el contrato documenta %d respuestas, se esperaban exactamente %d (%v)",
			len(op.Responses), len(wantStatuses), wantStatuses)
	}
}

// TestContract_PublicGoogleReviewsSchemas_MatchDTOFields verifica que los DTO
// PublicGoogleReviewsResponse y PublicGoogleReviewResponse (HU-101, DEC-129)
// coinciden exactamente con PublicGoogleReviews.yaml y PublicGoogleReview.yaml, y
// que nunca declaran el Place ID (el navegador no necesita la ficha, solo lo que
// Google devolvió ya recortado).
func TestContract_PublicGoogleReviewsSchemas_MatchDTOFields(t *testing.T) {
	cases := map[string][]string{
		"api/openapi/components/schemas/PublicGoogleReviews.yaml": {"rating", "ratingCount", "mapsUrl", "reviews"},
		"api/openapi/components/schemas/PublicGoogleReview.yaml":  {"authorName", "authorUrl", "rating", "text", "relativeTime"},
	}
	for path, want := range cases {
		schema := loadYAML[schemaDoc](t, path)
		if len(schema.Properties) != len(want) {
			t.Fatalf("%s: expected %d properties, schema has %d: %v", path, len(want), len(schema.Properties), schema.Properties)
		}
		for _, name := range want {
			if _, ok := schema.Properties[name]; !ok {
				t.Errorf("%s no declara %q", path, name)
			}
			required := false
			for _, r := range schema.Required {
				required = required || r == name
			}
			if !required {
				t.Errorf("%s debe exigir %q (nullable, pero siempre presente)", path, name)
			}
		}
		for _, forbidden := range []string{"placeId", "googlePlaceId", "apiKey", "key"} {
			if _, ok := schema.Properties[forbidden]; ok {
				t.Fatalf("CA-101-04: %s nunca debe declarar %q", path, forbidden)
			}
		}
	}
}

// TestContract_GetPublicGoogleReviewsOperation_MethodPathSecurityAndResponses
// verifica que las reseñas de Google son una operación sin sesión (security: [])
// con slug en la ruta y exactamente los códigos que el handler produce (200 con
// la estructura vacía incluida, 404 uniforme, 500; sin 401 ni 422).
func TestContract_GetPublicGoogleReviewsOperation_MethodPathSecurityAndResponses(t *testing.T) {
	type reviewsPathFile struct {
		Reviews struct {
			Get operation `yaml:"get"`
		} `yaml:"/public/businesses/{slug}/reviews"`
	}
	doc := loadYAML[reviewsPathFile](t, "api/openapi/paths/public-booking.yaml")
	op := doc.Reviews.Get

	if op.OperationID != "getPublicGoogleReviews" {
		t.Fatalf("expected operationId getPublicGoogleReviews, got %q", op.OperationID)
	}
	if len(op.Security) != 0 {
		t.Fatalf("HU-101: la operación nunca exige sesión, security debe ser [], got %v", op.Security)
	}
	if len(op.Parameters) != 1 || op.Parameters[0].Name != "slug" || op.Parameters[0].In != "path" || !op.Parameters[0].Required {
		t.Fatalf("expected exactly one required path parameter named slug, got %+v", op.Parameters)
	}
	wantStatuses := []string{"200", "404", "500"}
	for _, s := range wantStatuses {
		if _, ok := op.Responses[s]; !ok {
			t.Errorf("el contrato no documenta la respuesta %s, pero el handler la produce", s)
		}
	}
	if len(op.Responses) != len(wantStatuses) {
		t.Errorf("el contrato documenta %d respuestas, se esperaban exactamente %d (%v)", len(op.Responses), len(wantStatuses), wantStatuses)
	}
}

// TestContract_PublicOpeningSchemas_MatchDTOFields verifica las tres formas del
// horario del local en el perfil público (DEC-182) contra sus DTO.
func TestContract_PublicOpeningSchemas_MatchDTOFields(t *testing.T) {
	cases := map[string][]string{
		"OpeningHoursSegment.yaml":   {"dayOfWeek", "opens", "closes"},
		"PublicOpeningToday.yaml":    {"date", "dayOfWeek", "holiday", "hours"},
		"PublicOpeningInterval.yaml": {"opens", "closes"},
	}
	for file, want := range cases {
		schema := loadYAML[schemaDoc](t, "api/openapi/components/schemas/"+file)
		if len(schema.Properties) != len(want) || len(schema.Required) != len(want) {
			t.Errorf("%s: esperaba %d propiedades requeridas, tiene %v / %v", file, len(want), schema.Properties, schema.Required)
		}
		for _, prop := range want {
			if _, ok := schema.Properties[prop]; !ok {
				t.Errorf("%s no declara %q", file, prop)
			}
		}
	}
}
