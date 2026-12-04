package httpapi

import (
	"time"

	"nava-agenda/internal/platform/httpserver"
)

// PublicBusinessProfileResponse es la representación pública mínima de
// un negocio habilitado (HU-090, CA-090-01, CA-090-04), forma exacta del
// componente OpenAPI PublicBusinessProfile.yaml. contactEmail/
// contactPhone viajan siempre presentes, con valor null explícito cuando el
// negocio no tiene ese contacto configurado, igual que
// shops/httpapi.BusinessSettingsResponse.
type PublicBusinessProfileResponse struct {
	Name         string                   `json:"name"`
	Timezone     string                   `json:"timezone"`
	ContactEmail *string                  `json:"contactEmail"`
	ContactPhone *string                  `json:"contactPhone"`
	Vocabulary   PublicVocabularyResponse `json:"vocabulary"`
	// Location es null salvo que el negocio muestre un local (DEC-130, HU-102).
	Location *PublicLocationResponse `json:"location"`
	// OffersHomeService indica si el negocio atiende a domicilio (DEC-131, HU-103).
	OffersHomeService bool `json:"offersHomeService"`
	// BrandAccent es la clave del color de marca del negocio (DEC-171).
	BrandAccent string `json:"brandAccent"`
	// LogoUpdatedAt es la versión del logo (DEC-195); null sin logo. Con ella el cliente
	// pide /public/businesses/{slug}/logo?v=… y la caché nunca sirve uno viejo.
	LogoUpdatedAt *time.Time `json:"logoUpdatedAt"`
	// OpeningHours es el horario del local (DEC-182); lista vacía, nunca null,
	// si no está configurado.
	OpeningHours []PublicOpeningSegmentResponse `json:"openingHours"`
	// ClosedOnHolidays indica que el local cierra los festivos colombianos.
	ClosedOnHolidays bool `json:"closedOnHolidays"`
	// Today es lo que rige hoy con el festivo aplicado; null sin horario.
	Today *PublicOpeningTodayResponse `json:"today"`
}

// PublicOpeningSegmentResponse es la forma exacta del componente OpenAPI
// OpeningHoursSegment.yaml (DEC-182).
type PublicOpeningSegmentResponse struct {
	DayOfWeek string `json:"dayOfWeek"`
	Opens     string `json:"opens"`
	Closes    string `json:"closes"`
}

// PublicOpeningTodayResponse es la forma exacta del componente OpenAPI
// PublicOpeningToday.yaml (DEC-182).
type PublicOpeningTodayResponse struct {
	Date      string                          `json:"date"`
	DayOfWeek string                          `json:"dayOfWeek"`
	Holiday   *string                         `json:"holiday"`
	Hours     []PublicOpeningIntervalResponse `json:"hours"`
}

// PublicOpeningIntervalResponse es la forma exacta del componente OpenAPI
// PublicOpeningInterval.yaml (DEC-182).
type PublicOpeningIntervalResponse struct {
	Opens  string `json:"opens"`
	Closes string `json:"closes"`
}

// PublicLocationResponse es la forma exacta del componente OpenAPI
// PublicLocation.yaml: la dirección en texto y las coordenadas con las que el
// navegador centra el mapa. Nunca llega con el interruptor apagado ni sin
// coordenadas: en ese caso location es null.
type PublicLocationResponse struct {
	Address   string  `json:"address"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// PublicVocabularyResponse es la forma exacta del componente OpenAPI
// PublicVocabulary.yaml (DEC-119): las palabras con las que el negocio nombra a
// su negocio y a su profesional. El acento viaja aparte, en brandAccent (DEC-171).
type PublicVocabularyResponse struct {
	BusinessTerm           string `json:"businessTerm"`
	BusinessTermGender     string `json:"businessTermGender"`
	ProfessionalTerm       string `json:"professionalTerm"`
	ProfessionalTermPlural string `json:"professionalTermPlural"`
	ProfessionalTermGender string `json:"professionalTermGender"`
}

// PublicServiceResponse es la proyección pública mínima de un servicio
// (HU-091, CA-091-01), forma exacta del componente OpenAPI
// PublicServiceResponse.yaml: nunca isActive, deactivatedAt, createdAt ni
// updatedAt (esos campos son alcance exclusivo del catálogo privado,
// HU-022/HU-024).
type PublicServiceResponse struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Description     *string `json:"description"`
	DurationMinutes int     `json:"durationMinutes"`
	Price           string  `json:"price"`
	Currency        string  `json:"currency"`
}

// PublicServiceListResponse es una página del catálogo público de
// servicios (HU-091), misma forma que ServiceListResponse.yaml del
// catálogo privado.
type PublicServiceListResponse struct {
	Items      []PublicServiceResponse `json:"items"`
	NextCursor *string                 `json:"nextCursor"`
}

// PublicProfessionalResponse es la proyección pública mínima de un profesional con
// asignación vigente (HU-092, CA-092-02), forma exacta del componente
// OpenAPI PublicProfessionalResponse.yaml: id, nombre y, por DEC-127, descripción
// (null si no tiene) y photoUpdatedAt (null si no tiene fotografía; si la
// tiene, versiona la URL de la imagen). Nunca ningún otro campo del profesional.
type PublicProfessionalResponse struct {
	ID             string     `json:"id"`
	FullName       string     `json:"fullName"`
	Description    *string    `json:"description"`
	PhotoUpdatedAt *time.Time `json:"photoUpdatedAt"`
	// Rating y RatingCount (DEC-128 §5): promedio de 1 decimal y total de las
	// reseñas no ocultas; rating es null sin ninguna.
	Rating      *float64 `json:"rating"`
	RatingCount int      `json:"ratingCount"`
}

// PublicProfessionalListResponse es la lista completa de profesionales elegibles para
// el servicio activo resuelto (HU-092). Sin paginar: ver
// publicbooking.PublicProfessionalListResult.
type PublicProfessionalListResponse struct {
	Items []PublicProfessionalResponse `json:"items"`
}

// PublicProfessionalServicesResponse es la proyección pública agregada de un
// profesional (DEC-162), forma exacta del componente OpenAPI
// PublicProfessionalServicesResponse.yaml: id y nombre con el mismo saneamiento que
// PublicProfessionalResponse, más los ids de los servicios activos que hace.
// serviceIds nunca es null ni vacío (solo se listan profesionales con al menos una
// asignación vigente).
type PublicProfessionalServicesResponse struct {
	ID         string   `json:"id"`
	FullName   string   `json:"fullName"`
	ServiceIDs []string `json:"serviceIds"`
}

// PublicProfessionalServicesListResponse es la lista completa de profesionales
// elegibles con sus servicios (DEC-162). Sin paginar, como
// PublicProfessionalListResponse.
type PublicProfessionalServicesListResponse struct {
	Items []PublicProfessionalServicesResponse `json:"items"`
}

// AvailabilitySlotResponse es un inicio público válido (HU-094, CA-094-01),
// forma exacta del componente OpenAPI AvailabilitySlotResponse.yaml.
type AvailabilitySlotResponse struct {
	StartsAt time.Time `json:"startsAt"`
}

// ConfirmPublicAppointmentRequest es el cuerpo de POST /public/businesses/
// {slug}/services/{serviceId}/professionals/{professionalId}/appointments (HU-097).
// Cerrado: el handler rechaza cualquier campo desconocido. Nunca declara
// businessId, customerId, status, origin, precio, duración ni ningún
// otro dato que el servidor derive o revalide (CA-097-02); startsAt es el
// instante absoluto ISO 8601 que el cliente eligió de entre los `slots` de
// HU-094 (nunca una hora civil, a diferencia de CreateManualAppointmentRequest).
type ConfirmPublicAppointmentRequest struct {
	StartsAt       string  `json:"startsAt"`
	FullName       string  `json:"fullName"`
	Phone          string  `json:"phone"`
	Email          string  `json:"email"`
	Note           *string `json:"note"`
	ForSomeoneElse bool    `json:"forSomeoneElse"`
	AttendeeName   *string `json:"attendeeName"`
	// HomeService es null para un turno en el local (DEC-131, HU-103). Con valor,
	// la dirección elegida con el autocompletado de Google Places y sus
	// coordenadas; el servidor revalida que el negocio ofrezca domicilio.
	HomeService *HomeServiceRequest `json:"homeService"`
}

// HomeServiceRequest es la dirección del cliente para un turno a domicilio
// (DEC-131): la forma exacta del componente OpenAPI HomeServiceAddress.yaml.
// Cerrada como el resto del cuerpo. Es dato personal (RN-DAT-02): no se registra.
type HomeServiceRequest struct {
	Address   string  `json:"address"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// ConfirmedPublicAppointmentResponse es la respuesta 201 de HU-097, forma
// exacta que booking/postgres.publicAppointmentResponseWire serializa
// dentro de la transacción atómica (idempotency_record.response_body):
// ambas deben coincidir campo a campo (mismo criterio que
// AppointmentResponse.yaml frente a manualAppointmentResponseWire).
// accessToken viaja EN CLARO, la única vez que existe fuera de la
// transacción (DEC-089); nunca vuelve a aparecer en ninguna otra respuesta.
type ConfirmedPublicAppointmentResponse struct {
	AttendeeName    string  `json:"attendeeName"`
	BusinessName    string  `json:"businessName"`
	ServiceName     string  `json:"serviceName"`
	DurationMinutes int     `json:"durationMinutes"`
	PriceAmount     string  `json:"priceAmount"`
	Currency        string  `json:"currency"`
	StartsAt        string  `json:"startsAt"`
	EndsAt          string  `json:"endsAt"`
	Timezone        string  `json:"timezone"`
	AccessToken     string  `json:"accessToken"`
	CustomerNote    *string `json:"customerNote"`
}

// AlternativeSlotResponse es una franja alternativa (RN-CON-05, DEC-090),
// misma forma que AvailabilitySlotResponse.
type AlternativeSlotResponse struct {
	StartsAt time.Time `json:"startsAt"`
}

// ScheduleConflictProblemResponse extiende httpserver.Problem con
// `alternatives` (RFC 9457, extensión abierta: Problem.yaml declara
// additionalProperties abierto exactamente para este caso). Nunca se
// construye a mano fuera de writeScheduleConflictProblem: Translate sigue
// siendo el único punto que decide type/title/code/status/detail seguros
// (CA-003-02); esta forma solo agrega el dato público adicional que
// Translate no puede conocer.
type ScheduleConflictProblemResponse struct {
	httpserver.Problem
	Alternatives []AlternativeSlotResponse `json:"alternatives"`
}

// AvailabilityResponse es la respuesta completa de HU-094: los inicios
// válidos ya ordenados, más el contexto mínimo para interpretarlos sin
// ambigüedad (RN-DIS-07). Un arreglo `slots` vacío cubre por igual "sin
// disponibilidad hoy" y serviceId/professionalId ajeno, inexistente, inactivo o
// sin asignación vigente: la causa nunca se distingue (mismo criterio que
// CA-092-03).
type AvailabilityResponse struct {
	Slots           []AvailabilitySlotResponse `json:"slots"`
	DurationMinutes int                        `json:"durationMinutes"`
	Timezone        string                     `json:"timezone"`
	SlotGridMinutes int                        `json:"slotGridMinutes"`
}

// ProfessionalAvailabilitySlotResponse es un inicio válido atribuido a un profesional
// (DEC-162), forma exacta del componente OpenAPI
// ProfessionalAvailabilitySlotResponse.yaml.
type ProfessionalAvailabilitySlotResponse struct {
	ProfessionalID string    `json:"professionalId"`
	StartsAt       time.Time `json:"startsAt"`
}

// ServiceAvailabilityResponse es la respuesta del agregado de disponibilidad
// por servicio (DEC-162): los inicios de todos los profesionales elegibles,
// ordenados por (startsAt, professionalId), más el mismo contexto que
// AvailabilityResponse. Un `slots` vacío cubre "sin franjas" y un
// serviceId ajeno, inexistente, inactivo o sin profesionales: la causa nunca se
// distingue.
type ServiceAvailabilityResponse struct {
	Slots           []ProfessionalAvailabilitySlotResponse `json:"slots"`
	DurationMinutes int                                    `json:"durationMinutes"`
	Timezone        string                                 `json:"timezone"`
	SlotGridMinutes int                                    `json:"slotGridMinutes"`
}

// PublicGoogleReviewsResponse es la forma exacta del componente OpenAPI
// PublicGoogleReviews.yaml (HU-101, DEC-129). La estructura vacía explícita
// (rating null, ratingCount 0, mapsUrl null, reviews []) significa «nada que
// mostrar»; reviews nunca es null.
type PublicGoogleReviewsResponse struct {
	Rating      *float64                     `json:"rating"`
	RatingCount int                          `json:"ratingCount"`
	MapsURL     *string                      `json:"mapsUrl"`
	Reviews     []PublicGoogleReviewResponse `json:"reviews"`
}

// PublicGoogleReviewResponse es la forma exacta de PublicGoogleReview.yaml: una
// reseña de Google con la atribución a su autor.
type PublicGoogleReviewResponse struct {
	AuthorName   string  `json:"authorName"`
	AuthorURL    *string `json:"authorUrl"`
	Rating       int     `json:"rating"`
	Text         *string `json:"text"`
	RelativeTime *string `json:"relativeTime"`
}
