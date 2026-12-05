// Package noticetext define el texto de los avisos por correo al profesional (DEC-198):
// los tipos de aviso, los marcadores que una plantilla propia puede usar, el texto de
// fábrica y la validación y sustitución. Es puro: no conoce PostgreSQL, HTTP ni ningún
// módulo. Lo comparten Configuración (que valida lo que guarda el negocio) y el worker
// (que lo redacta con los datos vigentes del turno), de modo que lo que se acepta al
// guardar es siempre lo que se sabe redactar al enviar.
package noticetext

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Kind es el tipo de aviso al profesional (valores de `professional_notice.kind`).
type Kind string

const (
	KindNew         Kind = "new"
	KindCancelled   Kind = "cancelled"
	KindRescheduled Kind = "rescheduled"
	KindReminder    Kind = "reminder"
	KindDigest      Kind = "digest"
)

// Kinds es la lista cerrada, en el orden en que Configuración los muestra.
var Kinds = []Kind{KindNew, KindCancelled, KindRescheduled, KindReminder, KindDigest}

// Valid informa si k es un tipo conocido.
func (k Kind) Valid() bool {
	for _, known := range Kinds {
		if k == known {
			return true
		}
	}
	return false
}

// Límites de la tabla `professional_notice_template`.
const (
	MaxSubjectLength = 150
	MaxBodyLength    = 1000
)

// Marcadores. `{turnos}` es «3 turnos»; `{minutos}`, la anticipación elegida.
const (
	PlaceholderClient       = "cliente"
	PlaceholderService      = "servicio"
	PlaceholderTime         = "hora"
	PlaceholderDate         = "fecha"
	PlaceholderProfessional = "profesional"
	PlaceholderCount        = "turnos"
	PlaceholderMinutes      = "minutos"
)

// Placeholders devuelve, en orden, los marcadores que admite el aviso k.
func Placeholders(k Kind) []string {
	switch k {
	case KindDigest:
		return []string{PlaceholderProfessional, PlaceholderDate, PlaceholderCount}
	case KindReminder:
		return []string{PlaceholderClient, PlaceholderService, PlaceholderTime, PlaceholderDate,
			PlaceholderProfessional, PlaceholderMinutes}
	case KindNew, KindCancelled, KindRescheduled:
		return []string{PlaceholderClient, PlaceholderService, PlaceholderTime, PlaceholderDate,
			PlaceholderProfessional}
	}
	return nil
}

// Template es el asunto y el cuerpo de un aviso.
type Template struct {
	Subject string
	Body    string
}

// Default es el texto de fábrica de k; rige mientras el negocio no guarde uno propio.
func Default(k Kind) Template {
	switch k {
	case KindNew:
		return Template{
			Subject: "Nueva reserva: {cliente}, {fecha} a las {hora}",
			Body:    "{cliente} reservó {servicio} para el {fecha} a las {hora}.",
		}
	case KindCancelled:
		return Template{
			Subject: "Reserva cancelada: {cliente}",
			Body:    "{cliente} canceló su turno de {servicio} del {fecha} a las {hora}. Ese horario quedó libre.",
		}
	case KindRescheduled:
		return Template{
			Subject: "Cambio de hora: {cliente}",
			Body:    "{cliente} cambió su turno de {servicio}. Ahora es el {fecha} a las {hora}.",
		}
	case KindReminder:
		return Template{
			Subject: "Tu próximo turno es a las {hora}: {cliente}",
			Body:    "Dentro de {minutos} minutos tienes {servicio} con {cliente}, el {fecha} a las {hora}.",
		}
	case KindDigest:
		return Template{
			Subject: "Tu agenda de hoy: {turnos}",
			Body:    "Hola, {profesional}. Estos son tus turnos del {fecha}.",
		}
	}
	return Template{}
}

var placeholderPattern = regexp.MustCompile(`\{([^{}]*)\}`)

// Errores de validación. El texto de cada uno se muestra a quien edita la plantilla.
var (
	ErrUnknownKind   = errors.New("tipo de aviso desconocido")
	ErrEmptySubject  = errors.New("el asunto no puede estar vacío")
	ErrEmptyBody     = errors.New("el texto no puede estar vacío")
	ErrSubjectTooBig = fmt.Errorf("el asunto admite hasta %d caracteres", MaxSubjectLength)
	ErrBodyTooBig    = fmt.Errorf("el texto admite hasta %d caracteres", MaxBodyLength)
)

// UnknownPlaceholderError nombra el marcador que no se reconoce.
type UnknownPlaceholderError struct{ Name string }

func (e UnknownPlaceholderError) Error() string {
	return fmt.Sprintf("el marcador {%s} no existe para este aviso", e.Name)
}

// Validate comprueba un texto propio para k: tipo conocido, ni vacío ni demasiado largo
// y solo con marcadores que k admite. Las llaves sueltas se rechazan: un `{` sin cerrar
// saldría tal cual en el correo.
func Validate(k Kind, t Template) error {
	if !k.Valid() {
		return ErrUnknownKind
	}
	subject, body := strings.TrimSpace(t.Subject), strings.TrimSpace(t.Body)
	switch {
	case subject == "":
		return ErrEmptySubject
	case body == "":
		return ErrEmptyBody
	case utf8.RuneCountInString(subject) > MaxSubjectLength:
		return ErrSubjectTooBig
	case utf8.RuneCountInString(body) > MaxBodyLength:
		return ErrBodyTooBig
	}
	allowed := map[string]bool{}
	for _, name := range Placeholders(k) {
		allowed[name] = true
	}
	for _, text := range []string{subject, body} {
		for _, m := range placeholderPattern.FindAllStringSubmatch(text, -1) {
			if !allowed[m[1]] {
				return UnknownPlaceholderError{Name: m[1]}
			}
		}
		stripped := placeholderPattern.ReplaceAllString(text, "")
		if strings.ContainsAny(stripped, "{}") {
			return errors.New("hay una llave { o } sin cerrar")
		}
	}
	return nil
}

// Render sustituye los marcadores de t por values. Un marcador sin valor queda vacío:
// nunca sale un «{cliente}» literal en el correo de alguien.
func Render(t Template, values map[string]string) Template {
	sub := func(text string) string {
		out := placeholderPattern.ReplaceAllStringFunc(text, func(m string) string {
			return values[m[1:len(m)-1]]
		})
		// La hora termina en «p. m.»; si el texto la sigue con un punto, no sale «m..».
		return strings.TrimSpace(strings.ReplaceAll(out, "m..", "m."))
	}
	return Template{Subject: sub(t.Subject), Body: sub(t.Body)}
}
