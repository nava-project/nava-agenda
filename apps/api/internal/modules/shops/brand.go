package shops

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Gender es el género gramatical de un término del vocabulario: solo sirve
// para que los artículos de la interfaz concuerden ("este estilista" /
// "esta estilista"). No describe a ninguna persona.
type Gender string

const (
	GenderMasculine Gender = "masculine"
	GenderFeminine  Gender = "feminine"
)

// IsValid informa si g es uno de los dos valores que business_*_gender_ck
// admite en la base.
func (g Gender) IsValid() bool {
	return g == GenderMasculine || g == GenderFeminine
}

// PanelProfile es el tipo de panel que ve un usuario (DEC-115, DEC-134): `shop`
// es el panel completo de un negocio con equipo, `solo` el de un profesional
// independiente (sin gestión de equipo ni selector de profesional) y `employee` el
// individual limitado de un profesional empleado. Es presentación pura: no limita
// cuántos profesionales existen ni cambia ninguna regla de agenda ni permiso. Ya no
// es un ajuste del negocio: se deriva de los roles del usuario
// (PanelProfileFor).
type PanelProfile string

const (
	PanelProfileShop     PanelProfile = "shop"
	PanelProfileSolo     PanelProfile = "solo"
	PanelProfileEmployee PanelProfile = "employee"
)

// Brand es la marca y el vocabulario que un negocio elige para su panel
// (issue #292, DEC-110). Es un recurso propio de /private/settings/brand,
// separado de Business a propósito: el contrato de HU-020 declara
// exactamente cuatro campos (CA-020-07) y no se amplía.
//
// Accent es una clave de AllowedAccents, nunca un color: el cliente la
// traduce a una paleta con contraste AA comprobado en cada modo. Los
// términos se guardan recortados y en minúsculas; la interfaz capitaliza
// donde corresponde.
//
// Location es la ubicación física opcional que la reserva pública muestra
// (DEC-130, HU-102). Viaja con la marca porque se edita en la misma pantalla de
// Configuración, pero tiene su propia lógica (geocodificación) en BrandService.
//
// El perfil del panel no es parte de la marca: depende de los roles de quien
// consulta (DEC-134) y lo calcula PanelProfileService.
type Brand struct {
	Accent                 string
	BusinessTerm           string
	BusinessTermGender     Gender
	ProfessionalTerm       string
	ProfessionalTermPlural string
	ProfessionalTermGender Gender
	Location               Location
	// LogoUpdatedAt es la versión del logo del negocio (DEC-195); nil si no tiene. Solo
	// se lee: lo escribe LogoService, nunca BrandService.Update.
	LogoUpdatedAt *time.Time
}

// Largos de un término, iguales a business_business_term_ck,
// business_professional_term_ck y business_professional_term_plural_ck:
// el servicio no inventa un límite más laxo que la base ni al revés.
const (
	TermMinLength = 2
	TermMaxLength = 30
)

// AllowedAccents es la lista cerrada de business_brand_accent_ck. Añadir
// una clave exige una migración y la misma clave en la paleta del cliente
// (apps/web/src/shared/model/brandPalette.ts), que prueba su contraste.
var AllowedAccents = [...]string{"brass", "emerald", "sapphire", "ruby", "amethyst", "copper"}

// DefaultBrand es el vocabulario genérico de Nava Agenda (DEC-183): "negocio" y
// "profesional". Coincide con el vocabulario por defecto del cliente
// (apps/web/src/shared/model/vocabulary.ts) y con los DEFAULT de la migración
// 20261121090000_rename_to_business_professional.sql. Un negocio que ya guardó
// su vocabulario no cambia.
var DefaultBrand = Brand{
	Accent:                 "brass",
	BusinessTerm:           "negocio",
	BusinessTermGender:     GenderMasculine,
	ProfessionalTerm:       "profesional",
	ProfessionalTermPlural: "profesionales",
	ProfessionalTermGender: GenderMasculine,
	// La ubicación nace con el interruptor activo y sin dirección (DEC-130): no
	// muestra mapa hasta que alguien captura una dirección.
	Location: Location{HasPhysicalLocation: true},
}

// IsAllowedAccent informa si key pertenece a la lista cerrada de acentos.
func IsAllowedAccent(key string) bool {
	for _, allowed := range AllowedAccents {
		if key == allowed {
			return true
		}
	}
	return false
}

// termShapePattern es la forma de un término: empieza con una letra y sigue
// con letras Unicode, espacios, guion o apóstrofo ("salón de belleza",
// "peluquería canina", "o'brien"). Sin dígitos, signos ni marcado: el valor
// se pinta en títulos y botones, nunca se interpreta como HTML.
var termShapePattern = regexp.MustCompile(`^\p{L}[\p{L} '\-]*$`)

// NormalizeTerm recorta, colapsa los espacios repetidos y pasa a minúsculas,
// igual que business_*_term_ck exige (lower(btrim(...))). No valida: el
// largo y la forma se comprueban aparte con IsValidTerm.
func NormalizeTerm(raw string) string {
	return strings.ToLower(strings.Join(strings.Fields(raw), " "))
}

// IsValidTerm informa si term, ya normalizado, tiene un largo permitido y la
// forma de termShapePattern.
func IsValidTerm(term string) bool {
	length := utf8.RuneCountInString(term)
	if length < TermMinLength || length > TermMaxLength {
		return false
	}
	return termShapePattern.MatchString(term)
}
