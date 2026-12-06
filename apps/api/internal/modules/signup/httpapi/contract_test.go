// Pruebas de contrato de DEC-201: los DTO reales contra los esquemas del OpenAPI fuente y el
// multipart del registro contra los campos que el handler lee.
package httpapi_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"gopkg.in/yaml.v3"

	signuphttpapi "nava-agenda/internal/modules/signup/httpapi"
)

type schemaDoc struct {
	Properties map[string]any `yaml:"properties"`
	Required   []string       `yaml:"required"`
}

func repoFile(t *testing.T, rel string) []byte {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "redocly.yaml")); statErr == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no se encontró redocly.yaml subiendo desde el directorio de la prueba")
		}
		dir = parent
	}
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func loadSchema(t *testing.T, rel string) schemaDoc {
	t.Helper()
	var s schemaDoc
	if err := yaml.Unmarshal(repoFile(t, rel), &s); err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	return s
}

func jsonKeys(t *testing.T, v any) []string {
	t.Helper()
	raw, _ := json.Marshal(v)
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// requireProps comprueba que el esquema declare exactamente los campos del DTO y que todos sean
// obligatorios salvo los `optional` (la ubicación del independiente, DEC-202).
func requireProps(t *testing.T, schema schemaDoc, want []string, optional ...string) {
	t.Helper()
	isOptional := func(name string) bool {
		for _, o := range optional {
			if o == name {
				return true
			}
		}
		return false
	}
	if len(schema.Properties) != len(want) {
		t.Fatalf("se esperaban %d propiedades, el esquema tiene %d: %v", len(want), len(schema.Properties), schema.Properties)
	}
	for _, prop := range want {
		if _, ok := schema.Properties[prop]; !ok {
			t.Errorf("el esquema no declara %q", prop)
		}
		found := false
		for _, r := range schema.Required {
			found = found || r == prop
		}
		if isOptional(prop) {
			if found {
				t.Errorf("el esquema marca %q como required y debe ser opcional", prop)
			}
			continue
		}
		if !found {
			t.Errorf("el esquema no marca %q como required", prop)
		}
	}
}

func TestContract_SignupSchemas_MatchDTOFields(t *testing.T) {
	requireProps(t, loadSchema(t, "api/openapi/components/schemas/SignupCodeRequest.yaml"), jsonKeys(t, signuphttpapi.SendCodeRequest{}),
		"hasPhysicalLocation", "address", "latitude", "longitude", "offersHomeService")
	// Con `omitempty`, el DTO vacío no serializa el punto: se añade a mano como campo opcional.
	sentKeys := append(jsonKeys(t, signuphttpapi.SendCodeResponse{}), "latitude", "longitude")
	requireProps(t, loadSchema(t, "api/openapi/components/schemas/SignupCodeSent.yaml"), sentKeys, "latitude", "longitude")
	requireProps(t, loadSchema(t, "api/openapi/components/schemas/SignupInviteStatus.yaml"), jsonKeys(t, signuphttpapi.StatusResponse{}))
}

// El multipart del registro declara exactamente los campos que el handler lee, y ya no «companyName».
func TestContract_RegisterMultipartFields_MatchTheHandler(t *testing.T) {
	var file struct {
		Token struct {
			Post struct {
				RequestBody struct {
					Content struct {
						Multipart struct {
							Schema schemaDoc `yaml:"schema"`
						} `yaml:"multipart/form-data"`
					} `yaml:"content"`
				} `yaml:"requestBody"`
			} `yaml:"post"`
		} `yaml:"/public/signup/{token}"`
	}
	if err := yaml.Unmarshal(repoFile(t, "api/openapi/paths/public-signup.yaml"), &file); err != nil {
		t.Fatal(err)
	}
	schema := file.Token.Post.RequestBody.Content.Multipart.Schema
	// Los que lee Register: r.FormValue(...) y r.FormFile("logo").
	handlerFields := []string{"address", "brandAccent", "businessName", "channel", "code", "email", "fullName", "hasPhysicalLocation",
		"latitude", "logo", "longitude", "offersHomeService", "password", "passwordConfirmation", "phone"}
	got := make([]string, 0, len(schema.Properties))
	for k := range schema.Properties {
		got = append(got, k)
	}
	sort.Strings(got)
	if len(got) != len(handlerFields) {
		t.Fatalf("campos del multipart = %v, el handler lee %v", got, handlerFields)
	}
	for i := range got {
		if got[i] != handlerFields[i] {
			t.Fatalf("campos del multipart = %v, el handler lee %v", got, handlerFields)
		}
	}
	for _, r := range []string{"email", "phone", "fullName", "password", "passwordConfirmation", "channel", "code"} {
		found := false
		for _, x := range schema.Required {
			found = found || x == r
		}
		if !found {
			t.Errorf("%q debe ser obligatorio en el multipart", r)
		}
	}
}
