package httpapi

import "time"

// CustomerAppointmentResponse es la proyección mínima que HU-098 expone
// (CA-098-01, CA-098-03), forma exacta del componente OpenAPI
// CustomerAppointmentResponse.yaml: nunca un identificador interno,
// contacto del cliente, nota, historial ni ningún otro turno.
// cancellationDeadlineMinutes/lateCancellation* son los mismos nombres que
// shops/httpapi.BookingPolicyResponse (HU-093): la política vigente de
// cancelación, no un snapshot fijado al reservar.
type CustomerAppointmentResponse struct {
	BusinessName                   string    `json:"businessName"`
	Timezone                       string    `json:"timezone"`
	AttendeeName                   string    `json:"attendeeName"`
	ServiceName                    string    `json:"serviceName"`
	DurationMinutes                int       `json:"durationMinutes"`
	ProfessionalName               string    `json:"professionalName"`
	StartsAt                       time.Time `json:"startsAt"`
	EndsAt                         time.Time `json:"endsAt"`
	Status                         string    `json:"status"`
	CancellationDeadlineMinutes    int       `json:"cancellationDeadlineMinutes"`
	LateCancellationClientAllowed  bool      `json:"lateCancellationClientAllowed"`
	LateCancellationReasonRequired bool      `json:"lateCancellationReasonRequired"`

	Vocabulary PublicVocabularyResponse `json:"vocabulary"`
	// BrandAccent: clave cerrada de BrandAccent.yaml (DEC-110, DEC-194).
	BrandAccent string `json:"brandAccent"`
	// LogoURL es la ruta pública del logo del negocio (DEC-195); null si no tiene.
	LogoURL *string `json:"logoUrl"`
	// BusinessSlug lleva a «Reservar otro turno» (`/reservar/<slug>`); null sin enlace público.
	BusinessSlug *string `json:"businessSlug"`
	// ProfessionalPhotoURL es la ruta pública de la foto de quien atiende; null si no tiene.
	ProfessionalPhotoURL *string `json:"professionalPhotoUrl"`

	// VersionToken es el If-Match de la cancelación (HU-099); BusinessContact*
	// es el contacto público opcional al que acudir si la política la rechaza.
	VersionToken         string  `json:"versionToken"`
	BusinessContactEmail *string `json:"businessContactEmail"`
	BusinessContactPhone *string `json:"businessContactPhone"`

	// CanReview y Review (HU-100): la acción «Calificar» solo se ofrece con el
	// turno completado y sin reseña; Review es la que el cliente ya dejó.
	CanReview bool                    `json:"canReview"`
	Review    *CustomerReviewResponse `json:"review"`

	// RescheduleRemaining (HU-104, DEC-178) son las veces que el cliente
	// todavía puede cambiar la hora de este turno. El plazo se deduce de
	// startsAt y cancellationDeadlineMinutes, el mismo de la cancelación.
	// Es null cuando el negocio no puso tope (DEC-197).
	RescheduleRemaining *int `json:"rescheduleRemaining"`

	// SelfCancellationAvailable (DEC-197) es falso cuando el negocio apagó la cancelación por
	// cuenta del cliente o este ya agotó su tope en 30 días: la interfaz no ofrece cancelar y
	// remite al contacto del negocio.
	SelfCancellationAvailable bool `json:"selfCancellationAvailable"`
}

// CustomerReviewResponse es la forma de CustomerReview.yaml: lo que el cliente
// dejó sobre su turno, sin identificadores internos.
type CustomerReviewResponse struct {
	Rating    int       `json:"rating"`
	Comment   *string   `json:"comment"`
	CreatedAt time.Time `json:"createdAt"`
}

// PublicVocabularyResponse es la forma exacta del componente OpenAPI
// PublicVocabulary.yaml (DEC-119): las palabras con las que el negocio nombra a
// su negocio y a su profesional, para que el cliente lea «tu manicurista» y no
// «tu profesional». Nunca el acento ni el perfil del panel.
type PublicVocabularyResponse struct {
	BusinessTerm           string `json:"businessTerm"`
	BusinessTermGender     string `json:"businessTermGender"`
	ProfessionalTerm       string `json:"professionalTerm"`
	ProfessionalTermPlural string `json:"professionalTermPlural"`
	ProfessionalTermGender string `json:"professionalTermGender"`
}

// CancelAppointmentRequest es el cuerpo opcional de la cancelación (HU-099):
// único campo `reason`. El servidor ignora cualquier intento de fijar estado,
// actor o tiempo porque el decodificador rechaza campos desconocidos.
type CancelAppointmentRequest struct {
	Reason *string `json:"reason"`
}

// RescheduleSlotsResponse es la forma de CustomerRescheduleSlots.yaml
// (HU-104): los inicios a los que el cliente puede mover su turno, en orden
// cronológico, con la zona del negocio para agruparlos por fecha civil.
type RescheduleSlotsResponse struct {
	Timezone string      `json:"timezone"`
	Starts   []time.Time `json:"starts"`
}

// RescheduleAppointmentRequest es el cuerpo de la reprogramación del cliente
// (HU-104): solo el nuevo inicio, tal como lo ofreció la lista de franjas.
// Servicio, profesional y duración no se pueden cambiar (DEC-178).
type RescheduleAppointmentRequest struct {
	StartsAt *string `json:"startsAt"`
}
