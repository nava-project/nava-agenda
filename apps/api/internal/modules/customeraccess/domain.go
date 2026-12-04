package customeraccess

import "time"

// MaxTokenLength acota el valor recibido en la ruta antes de hashear o
// consultar nada: el token real que HU-097 emite (confirm.go,
// accessTokenBytes) siempre codifica en base64.RawURLEncoding.EncodeToString
// exactamente 43 caracteres (32 bytes, DEC-089); un valor más largo nunca
// puede coincidir con ninguna fila y se descarta sin tocar la base de datos
// (defensa barata contra una ruta arbitrariamente larga).
const MaxTokenLength = 256

// AppointmentView es la proyección mínima que HU-098 expone (CA-098-03):
// nunca un identificador interno, contacto del cliente, nota, historial ni
// ningún otro turno. professionalName/serviceName/attendeeName ya son los
// snapshots o nombres vigentes que el resto del sistema usa para mostrar al
// cliente (mismo criterio que ConfirmedPublicAppointmentResponse, HU-097).
type AppointmentView struct {
	BusinessName                   string
	Timezone                       string
	AttendeeName                   string
	ServiceName                    string
	DurationMinutes                int
	ProfessionalName               string
	StartsAt                       time.Time
	EndsAt                         time.Time
	Status                         string
	CancellationDeadlineMinutes    int
	LateCancellationClientAllowed  bool
	LateCancellationReasonRequired bool
	Vocabulary                     Vocabulary
	// BrandAccent es la clave de acento del negocio (DEC-110, DEC-194).
	BrandAccent string
	// LogoPath es la ruta pública del logo del negocio (DEC-195), versionada con `v`; nil si el
	// negocio no tiene logo o no tiene enlace público (el logo se sirve por su slug).
	LogoPath *string
	// BusinessSlug es el enlace público del negocio (`/reservar/<slug>`); nil si no tiene.
	BusinessSlug *string
	// ProfessionalPhotoPath es la ruta pública de la foto de quien atiende, versionada con `v`;
	// nil si no tiene foto o el negocio no tiene enlace público.
	ProfessionalPhotoPath *string

	// BusinessContactEmail/Phone son el contacto público opcional del
	// negocio (HU-020, el mismo que ya muestra la reserva pública): es el
	// «contacto seguro» al que el cliente acude cuando la política rechaza su
	// cancelación (CA-099-06, RN-CAN-01).
	BusinessContactEmail *string
	BusinessContactPhone *string

	// AppointmentID y UpdatedAt son internos: solo sirven para calcular
	// VersionToken (If-Match de la cancelación, HU-099) y nunca se serializan.
	AppointmentID string
	UpdatedAt     time.Time
	VersionToken  string

	// CustomerReschedules son las reprogramaciones que el propio cliente ya
	// hizo (HU-104, DEC-178); RescheduleRemaining es lo que le queda según el
	// límite que fija booking, y solo se calcula si la reprogramación está
	// configurada en el servicio.
	CustomerReschedules int
	// RescheduleRemaining es nil cuando el negocio no puso tope (DEC-197).
	RescheduleRemaining *int

	// SelfService son los límites de autogestión del negocio (DEC-197) y lo que el cliente ya
	// gastó; SelfCancellationAvailable es lo que de ellos se deduce para «Mi turno».
	SelfService               SelfService
	SelfCancellationAvailable bool

	// CanReview es verdadero solo con el turno `completed` y sin reseña (HU-100,
	// CA-100-01); Review trae la que el cliente ya dejó, si existe.
	CanReview bool
	Review    *ReviewView
}

// SelfService son los límites de autogestión que fija cada negocio (DEC-197) con lo que el
// cliente ya consumió. Los límites nulos son «sin tope»; RecentCancellations son las
// cancelaciones propias del cliente en los últimos 30 días.
type SelfService struct {
	RescheduleLimit     *int
	CancellationAllowed bool
	CancellationLimit   *int
	RecentCancellations int
}

// ReviewView es la reseña que el cliente dejó sobre su turno (HU-100): solo
// calificación, comentario y fecha, sin identificadores internos.
type ReviewView struct {
	Rating    int
	Comment   *string
	CreatedAt time.Time
}

// Vocabulary es la palabra con la que el negocio llama a su negocio y a su
// profesional (DEC-110, DEC-119), con el plural del profesional y el género
// gramatical de ambas (`masculine` o `feminine`) para que la interfaz pública
// concuerde. Es un subconjunto de shops.Brand sin acento ni perfil del panel;
// este paquete no importa shops (CA-002-06), así que repite su propia forma
// mínima. La base garantiza forma y largo (business_*_term_ck); un
// negocio que nunca lo configuró tiene los valores iniciales.
type Vocabulary struct {
	BusinessTerm           string
	BusinessTermGender     string
	ProfessionalTerm       string
	ProfessionalTermPlural string
	ProfessionalTermGender string
}

// CancellationTarget es el turno al que un token vigente da acceso, resuelto
// para ejecutar una orden del cliente sobre él: cancelar (HU-099) o
// reprogramar (HU-104). Son identificadores internos: nunca salen del
// servidor. Timezone es la zona del negocio, que la lista de franjas
// devuelve para que la interfaz agrupe por fecha civil (RN-DIS-07).
type CancellationTarget struct {
	BusinessID    string
	AppointmentID string
	Timezone      string
}
