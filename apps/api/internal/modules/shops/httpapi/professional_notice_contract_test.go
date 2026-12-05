// Pruebas de contrato de DEC-198: los DTO reales y las operaciones contra el OpenAPI fuente.
package httpapi_test

import (
	"testing"

	"nava-agenda/internal/modules/shops/httpapi"
)

type professionalNoticePathFile struct {
	List struct {
		Get operation `yaml:"get"`
	} `yaml:"/private/settings/professional-notices"`
	Item struct {
		Put operation `yaml:"put"`
	} `yaml:"/private/settings/professional-notices/{professionalId}"`
	Templates struct {
		Get operation `yaml:"get"`
	} `yaml:"/private/settings/professional-notice-templates"`
	Template struct {
		Put    operation `yaml:"put"`
		Delete operation `yaml:"delete"`
	} `yaml:"/private/settings/professional-notice-templates/{kind}"`
}

func TestContract_ProfessionalNoticeSchemas_MatchDTOFields(t *testing.T) {
	requireProps(t, loadYAML[schemaDoc](t, "api/openapi/components/schemas/ProfessionalNoticeSettings.yaml"),
		jsonKeys(t, httpapi.ProfessionalNoticeResponse{}))
	requireProps(t, loadYAML[schemaDoc](t, "api/openapi/components/schemas/PutProfessionalNoticeRequest.yaml"),
		jsonKeys(t, httpapi.PutProfessionalNoticeRequest{}))
	requireProps(t, loadYAML[schemaDoc](t, "api/openapi/components/schemas/ProfessionalNoticeListResponse.yaml"),
		jsonKeys(t, httpapi.ProfessionalNoticeListResponse{}))
	requireProps(t, loadYAML[schemaDoc](t, "api/openapi/components/schemas/ProfessionalNoticeTemplate.yaml"),
		jsonKeys(t, httpapi.ProfessionalNoticeTemplateResponse{}))
	requireProps(t, loadYAML[schemaDoc](t, "api/openapi/components/schemas/ProfessionalNoticeTemplateListResponse.yaml"),
		jsonKeys(t, httpapi.ProfessionalNoticeTemplateListResponse{}))
	requireProps(t, loadYAML[schemaDoc](t, "api/openapi/components/schemas/PutProfessionalNoticeTemplateRequest.yaml"),
		jsonKeys(t, httpapi.PutProfessionalNoticeTemplateRequest{}))
}

func TestContract_ProfessionalNoticeOperations_SecurityAndResponses(t *testing.T) {
	file := loadYAML[professionalNoticePathFile](t, "api/openapi/paths/settings.yaml")
	cases := []struct {
		op    operation
		id    string
		codes []string
	}{
		{file.List.Get, "listProfessionalNotices", []string{"200", "401", "500"}},
		{file.Item.Put, "putProfessionalNotice", []string{"200", "400", "401", "403", "404", "422", "500"}},
		{file.Templates.Get, "listProfessionalNoticeTemplates", []string{"200", "401", "403", "500"}},
		{file.Template.Put, "putProfessionalNoticeTemplate", []string{"200", "400", "401", "403", "404", "422", "500"}},
		{file.Template.Delete, "resetProfessionalNoticeTemplate", []string{"200", "401", "403", "404", "500"}},
	}
	for _, tc := range cases {
		if tc.op.OperationID != tc.id {
			t.Errorf("expected operationId %q, got %q", tc.id, tc.op.OperationID)
		}
		if len(tc.op.Security) != 1 {
			t.Errorf("%s: debe exigir SessionCookie", tc.id)
		}
		if len(tc.op.Responses) != len(tc.codes) {
			t.Errorf("%s: expected responses %v, got %v", tc.id, tc.codes, tc.op.Responses)
		}
		for _, c := range tc.codes {
			if _, ok := tc.op.Responses[c]; !ok {
				t.Errorf("%s: falta la respuesta %s", tc.id, c)
			}
		}
	}
}
