// Pruebas de la identidad que llega por Nava Nexos: al menos uno de teléfono o correo
// (la reserva pública sigue exigiendo ambos).
package publicbooking_test

import (
	"testing"

	"nava-agenda/internal/modules/publicbooking"
	"nava-agenda/internal/platform/apperr"
)

func TestNormalizeNexosCustomerIdentity_AcceptsOneContactOrBoth(t *testing.T) {
	cases := map[string]publicbooking.CustomerIdentityInput{
		"solo teléfono": {FullName: "Ana Ríos", Phone: "+573001234567"},
		"solo correo":   {FullName: "Ana Ríos", Email: "Ana@Example.com"},
		"los dos":       {FullName: "Ana Ríos", Phone: "+573001234567", Email: "ana@example.com"},
	}
	for name, in := range cases {
		got, err := publicbooking.NormalizeNexosCustomerIdentity(in)
		if err != nil {
			t.Fatalf("%s: error inesperado: %v", name, err)
		}
		if got.FullName != "Ana Ríos" || got.AttendeeName != "Ana Ríos" {
			t.Fatalf("%s: nombre = %+v", name, got)
		}
	}
	solo, _ := publicbooking.NormalizeNexosCustomerIdentity(publicbooking.CustomerIdentityInput{FullName: "Ana", Email: "Ana@Example.com"})
	if solo.Email != "ana@example.com" || solo.Phone != "" {
		t.Fatalf("el correo se normaliza a minúscula y el teléfono queda vacío: %+v", solo)
	}
}

func TestNormalizeNexosCustomerIdentity_RejectsNoContactAndBadFormats(t *testing.T) {
	cases := map[string]publicbooking.CustomerIdentityInput{
		"sin contacto":         {FullName: "Ana Ríos"},
		"contacto en blanco":   {FullName: "Ana Ríos", Phone: "  ", Email: " "},
		"sin nombre":           {Phone: "+573001234567"},
		"teléfono inválido":    {FullName: "Ana Ríos", Phone: "3001234567"},
		"celular +57 inválido": {FullName: "Ana Ríos", Phone: "+57123"},
		"correo inválido":      {FullName: "Ana Ríos", Email: "no-es-correo"},
		"correo con espacios":  {FullName: "Ana Ríos", Email: "a b@example.com"},
	}
	for name, in := range cases {
		_, err := publicbooking.NormalizeNexosCustomerIdentity(in)
		appErr, ok := apperr.As(err)
		if !ok || appErr.Kind != apperr.KindValidation {
			t.Errorf("%s: err = %v, quería un error de validación", name, err)
		}
	}
}

// La reserva pública NO se relaja: sigue exigiendo teléfono y correo.
func TestNormalizeAndValidateCustomerIdentity_PublicStillRequiresBoth(t *testing.T) {
	for name, in := range map[string]publicbooking.CustomerIdentityInput{
		"sin correo":   {FullName: "Ana Ríos", Phone: "+573001234567"},
		"sin teléfono": {FullName: "Ana Ríos", Email: "ana@example.com"},
	} {
		if _, err := publicbooking.NormalizeAndValidateCustomerIdentity(in); err == nil {
			t.Errorf("%s: la reserva pública debe seguir exigiendo ambos datos", name)
		}
	}
}
