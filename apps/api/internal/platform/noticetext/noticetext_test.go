package noticetext

import (
	"errors"
	"strings"
	"testing"
)

func TestDefaultsAreValidForTheirKind(t *testing.T) {
	for _, k := range Kinds {
		if err := Validate(k, Default(k)); err != nil {
			t.Errorf("el texto de fábrica de %s no valida: %v", k, err)
		}
	}
}

func TestValidate(t *testing.T) {
	cases := []struct {
		name string
		kind Kind
		in   Template
		want string
	}{
		{"tipo desconocido", "otro", Template{"a", "b"}, "desconocido"},
		{"asunto vacío", KindNew, Template{" ", "b"}, "asunto"},
		{"texto vacío", KindNew, Template{"a", ""}, "texto no puede"},
		{"marcador ajeno al tipo", KindDigest, Template{"{cliente}", "b"}, "{cliente}"},
		{"marcador inventado", KindNew, Template{"a", "hola {nombre}"}, "{nombre}"},
		{"llave sin cerrar", KindNew, Template{"a", "hola {cliente"}, "llave"},
		{"asunto largo", KindNew, Template{strings.Repeat("a", MaxSubjectLength+1), "b"}, "asunto admite"},
		{"texto largo", KindNew, Template{"a", strings.Repeat("a", MaxBodyLength+1)}, "texto admite"},
	}
	for _, c := range cases {
		err := Validate(c.kind, c.in)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, esperaba que contuviera %q", c.name, err, c.want)
		}
	}
	var unknown UnknownPlaceholderError
	if err := Validate(KindNew, Template{"a", "{x}"}); !errors.As(err, &unknown) || unknown.Name != "x" {
		t.Errorf("debe devolver UnknownPlaceholderError con el nombre, no %v", err)
	}
	if err := Validate(KindReminder, Template{"En {minutos} min", "{cliente} a las {hora}"}); err != nil {
		t.Errorf("un texto propio válido debe aceptarse: %v", err)
	}
}

func TestRender(t *testing.T) {
	got := Render(Template{"Reserva de {cliente}", "{cliente} a las {hora} {nada}"},
		map[string]string{"cliente": "Laura", "hora": "3:30 p. m."})
	if got.Subject != "Reserva de Laura" || got.Body != "Laura a las 3:30 p. m." {
		t.Errorf("render inesperado: %+v", got)
	}
}

func TestRenderDoesNotDoubleTheDotAfterTheClock(t *testing.T) {
	got := Render(Template{"a", "Será a las {hora}."}, map[string]string{"hora": "3:30 p. m."})
	if got.Body != "Será a las 3:30 p. m." {
		t.Errorf("cuerpo = %q", got.Body)
	}
}
