package publicbooking

import (
	"regexp"
	"strings"

	"nava-agenda/internal/platform/apperr"
)

// Límites y formas iguales a booking.CustomerFullNameMaxLength/
// CustomerNoteMaxLength/AttendeeNameMaxLength y sus mismos patrones de
// teléfono/correo (customer_phone_ck/customer_email_ck). Se duplican aquí a
// propósito (CA-002-06, mismo criterio que serviceIDPattern frente a
// catalog.LooksLikeServiceID en domain.go): el núcleo de publicbooking no
// importa booking.
const (
	CustomerFullNameMaxLength = 120
	CustomerNoteMaxLength     = 500
	AttendeeNameMaxLength     = 120
)

var customerPhonePattern = regexp.MustCompile(`^\+[1-9][0-9]{7,14}$`)

// colombianPhonePattern endurece el prefijo +57 (DEC-141): el mercado es
// Colombia y el teléfono recibe avisos por WhatsApp, así que un número con
// menos o más de 10 dígitos nacionales es un error de captura aunque sea
// E.164 válido. Los demás prefijos conservan el rango general.
var colombianPhonePattern = regexp.MustCompile(`^\+57[0-9]{10}$`)

// customerEmailShapePattern refleja customer_email_ck: al menos un
// carácter, '@', al menos un carácter, '.', al menos un carácter. La forma
// canónica (minúsculas, sin espacios) se valida aparte.
var customerEmailShapePattern = regexp.MustCompile(`^.+@.+\..+$`)

// CustomerIdentityInput son los datos que HU-096 captura del formulario
// público, todavía sin normalizar (HU-097 los persistirá, DP-PUB-05/CT-011
// resueltas). A diferencia de booking.NewCustomerInput (HU-061, teléfono y
// correo opcionales por RN-CIT-02), aquí los tres campos de contacto son
// obligatorios (CA-096-02): la reserva pública siempre necesita poder
// contactar al cliente.
type CustomerIdentityInput struct {
	FullName       string
	Phone          string
	Email          string
	Note           *string
	ForSomeoneElse bool
	AttendeeName   *string
}

// CustomerIdentity es la forma ya normalizada y validada: AttendeeName
// siempre queda resuelto (CA-096-01), nunca vacío.
type CustomerIdentity struct {
	FullName     string
	Phone        string
	Email        string
	Note         *string
	AttendeeName string
}

// NormalizeAndValidateCustomerIdentity aplica RN-RES-01 a RN-RES-03 y
// RN-DAT-01/RN-DAT-02: recorta y normaliza cada campo, exige nombre,
// teléfono y correo no vacíos con la forma aprobada, acota la nota y
// resuelve AttendeeName sin pedirlo dos veces cuando el cliente reserva
// para sí mismo (CA-096-01). No consulta la base de datos: la
// reconciliación de `customer` (DEC-085) es una decisión aparte
// (ReconcilePublicCustomer), porque depende de datos ya persistidos.
func NormalizeAndValidateCustomerIdentity(in CustomerIdentityInput) (CustomerIdentity, error) {
	return normalizeCustomerIdentity(in, true)
}

// NormalizeNexosCustomerIdentity es la misma validación para una cita que crea
// Nava Nexos: nombre obligatorio y AL MENOS UNO de teléfono o correo, no los dos.
// En el chat web puede no haber teléfono, y la persona pidió que se le avise «tanto
// en el correo y número de teléfono o como lo solicite». La reserva pública sigue
// exigiendo ambos (RN-RES-01, RN-RES-02): esta función no la relaja. Cada dato que
// llega se valida con el mismo formato que la pública.
func NormalizeNexosCustomerIdentity(in CustomerIdentityInput) (CustomerIdentity, error) {
	if strings.TrimSpace(in.Phone) == "" && strings.TrimSpace(in.Email) == "" {
		return CustomerIdentity{}, errIdentityContactRequired()
	}
	return normalizeCustomerIdentity(in, false)
}

func normalizeCustomerIdentity(in CustomerIdentityInput, requireBoth bool) (CustomerIdentity, error) {
	fullName := strings.TrimSpace(in.FullName)
	if fullName == "" {
		return CustomerIdentity{}, errIdentityFullNameRequired()
	}
	if len(fullName) > CustomerFullNameMaxLength {
		return CustomerIdentity{}, errIdentityFullNameTooLong()
	}

	phone := strings.TrimSpace(in.Phone)
	if phone == "" && requireBoth {
		return CustomerIdentity{}, errIdentityPhoneRequired()
	}
	if phone != "" && (!customerPhonePattern.MatchString(phone) ||
		(strings.HasPrefix(phone, "+57") && !colombianPhonePattern.MatchString(phone))) {
		return CustomerIdentity{}, errIdentityPhoneInvalid()
	}

	email := strings.ToLower(strings.TrimSpace(in.Email))
	if email == "" && requireBoth {
		return CustomerIdentity{}, errIdentityEmailRequired()
	}
	if email != "" && (strings.ContainsAny(email, " \t\n\r") || !customerEmailShapePattern.MatchString(email) || len(email) > 254) {
		return CustomerIdentity{}, errIdentityEmailInvalid()
	}

	var note *string
	if in.Note != nil {
		trimmed := strings.TrimSpace(*in.Note)
		if len(trimmed) > CustomerNoteMaxLength {
			return CustomerIdentity{}, errIdentityNoteTooLong()
		}
		if trimmed != "" {
			note = &trimmed
		}
	}

	// CA-096-01: para sí mismo, el nombre atendido se deriva del cliente sin
	// pedirlo dos veces. Para otra persona, un nombre no vacío adicional es
	// obligatorio -distinto del propio cliente en forma, aunque coincida por
	// coincidencia no se rechaza (RN-RES-03 no lo exige).
	attendeeName := fullName
	if in.ForSomeoneElse {
		if in.AttendeeName == nil {
			return CustomerIdentity{}, errIdentityAttendeeNameRequired()
		}
		trimmedAttendee := strings.TrimSpace(*in.AttendeeName)
		if trimmedAttendee == "" {
			return CustomerIdentity{}, errIdentityAttendeeNameRequired()
		}
		if len(trimmedAttendee) > AttendeeNameMaxLength {
			return CustomerIdentity{}, errIdentityAttendeeNameTooLong()
		}
		attendeeName = trimmedAttendee
	}

	return CustomerIdentity{
		FullName:     fullName,
		Phone:        phone,
		Email:        email,
		Note:         note,
		AttendeeName: attendeeName,
	}, nil
}

func errIdentityFullNameRequired() error {
	return apperr.Validation("el nombre del cliente es obligatorio")
}

func errIdentityFullNameTooLong() error {
	return apperr.Validation("el nombre del cliente excede el largo máximo")
}

func errIdentityContactRequired() error {
	return apperr.Validation("indica al menos un teléfono o un correo")
}

func errIdentityPhoneRequired() error {
	return apperr.Validation("el teléfono del cliente es obligatorio")
}

func errIdentityPhoneInvalid() error {
	return apperr.Validation("el teléfono del cliente tiene un formato inválido")
}

func errIdentityEmailRequired() error {
	return apperr.Validation("el correo del cliente es obligatorio")
}

func errIdentityEmailInvalid() error {
	return apperr.Validation("el correo del cliente tiene un formato inválido")
}

func errIdentityNoteTooLong() error {
	return apperr.Validation("la nota excede el largo máximo")
}

func errIdentityAttendeeNameRequired() error {
	return apperr.Validation("el nombre de la persona atendida es obligatorio")
}

func errIdentityAttendeeNameTooLong() error {
	return apperr.Validation("el nombre de la persona atendida excede el largo máximo")
}

// CustomerReconciliation es la decisión de identidad ya calculada (DEC-205, que
// reemplaza la sobrescritura de DEC-085): si ReuseCustomerID es nil, se crea un
// customer nuevo con los datos dados; si no, se reutiliza esa fila SIN modificar su
// contacto, tampoco para completar un dato vacío. Ningún canal público está
// verificado, así que no cambia la ficha de nadie.
type CustomerReconciliation struct {
	ReuseCustomerID *string
}

// ReconcilePublicCustomer decide qué `customer` usa una reserva pública o de Nexos a
// partir de los identificadores ya encontrados (o nil) por teléfono y por correo
// dentro del mismo negocio (RN-TEN-01, CustomerRepository.FindCustomerMatches).
func ReconcilePublicCustomer(phoneMatchID, emailMatchID *string) CustomerReconciliation {
	switch {
	case phoneMatchID == nil && emailMatchID == nil:
		return CustomerReconciliation{}
	case phoneMatchID != nil && emailMatchID != nil && *phoneMatchID != *emailMatchID:
		// Conflicto: cada campo coincide con una fila distinta. No se fusionan
		// (DEC-085): se crea un customer nuevo con los datos dados.
		return CustomerReconciliation{}
	case phoneMatchID != nil:
		id := *phoneMatchID
		return CustomerReconciliation{ReuseCustomerID: &id}
	default:
		id := *emailMatchID
		return CustomerReconciliation{ReuseCustomerID: &id}
	}
}
