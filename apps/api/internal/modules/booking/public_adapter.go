package booking

import (
	"context"
	"time"

	"nava-agenda/internal/platform/idempotency"
)

// PublicAppointmentAdapter satisface, de forma puramente estructural,
// publicbooking.PublicAppointmentPort (HU-097): traduce los tipos
// universales que ese puerto declara hacia CreatePublicInput y llama a
// Repository.CreatePublic, sin duplicar SQL ni la traducción de errores de
// booking/postgres. publicbooking nunca importa booking (CA-002-06); este
// adaptador vive en booking exactamente por el motivo contrario: booking sí
// puede conocer los tipos universales que su propio puerto expone.
type PublicAppointmentAdapter struct {
	repo Repository
}

// NewPublicAppointmentAdapter construye el adaptador a partir del
// repositorio real (booking/postgres.New(db, coord), el mismo que ya usan
// ManualBookingService/AgendaService/DetailService en cmd/api).
func NewPublicAppointmentAdapter(repo Repository) PublicAppointmentAdapter {
	return PublicAppointmentAdapter{repo: repo}
}

// CreatePublicAppointment implementa publicbooking.PublicAppointmentPort.
func (a PublicAppointmentAdapter) CreatePublicAppointment(
	ctx context.Context,
	businessID, businessName, timezone string,
	professionalID, serviceID string,
	startsAt, endsAt time.Time,
	attendeeName string,
	serviceName string,
	durationMinutes int,
	priceAmountCents int64,
	currency string,
	customerNote *string,
	homeAddress *string, homeLatitude, homeLongitude *float64,
	customerExistingID *string,
	customerUpdatePhone *string,
	customerUpdateEmail *string,
	customerFullName, customerPhone, customerEmail string,
	tokenPlain, tokenHash string,
	tokenIssuedAt, tokenExpiresAt time.Time,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
) (idempotency.Decision, idempotency.StoredResponse, error) {
	input := newCreatePublicInput(
		professionalID, serviceID, startsAt, endsAt, attendeeName, serviceName,
		durationMinutes, priceAmountCents, currency, customerNote,
		homeAddress, homeLatitude, homeLongitude, businessName, timezone, tokenPlain,
		customerExistingID, customerUpdatePhone, customerUpdateEmail,
		customerFullName, customerPhone, customerEmail, tokenHash, tokenIssuedAt, tokenExpiresAt)
	if err := input.validate(); err != nil {
		return idempotency.Decision{}, idempotency.StoredResponse{}, err
	}

	result, err := a.repo.CreatePublic(ctx, businessID, input, key, fingerprint)
	if err != nil {
		return idempotency.Decision{}, idempotency.StoredResponse{}, err
	}
	return result.Decision, result.Response, nil
}

// ReplayPublicAppointment implementa publicbooking.PublicAppointmentPort.
func (a PublicAppointmentAdapter) ReplayPublicAppointment(
	ctx context.Context,
	businessID string,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
) (idempotency.Decision, idempotency.StoredResponse, error) {
	result, err := a.repo.ReplayPublic(ctx, businessID, key, fingerprint)
	if err != nil {
		return idempotency.Decision{}, idempotency.StoredResponse{}, err
	}
	return result.Decision, result.Response, nil
}

// stringPtrOrNil convierte una cadena vacía en nil (NewCustomerInput.Phone/
// Email son opcionales, mismo criterio que ManualBookingService.
// normalizeOptional): el puerto público solo declara string porque
// customerFullName siempre es obligatorio, pero phone/email pueden llegar
// vacíos cuando DEC-085 no encontró coincidencia y HU-096 igual los exige
// -en ese caso SIEMPRE llegan no vacíos; esta función cubre, de forma
// defensiva, el caso teórico de una cadena vacía.
func stringPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	v := s
	return &v
}

// newCreatePublicInput traduce los tipos universales del puerto a CreatePublicInput.
// Lo comparten la reserva pública y la de Nava Nexos.
func newCreatePublicInput(
	professionalID, serviceID string,
	startsAt, endsAt time.Time,
	attendeeName, serviceName string,
	durationMinutes int,
	priceAmountCents int64,
	currency string,
	customerNote *string,
	homeAddress *string, homeLatitude, homeLongitude *float64,
	businessName, timezone, tokenPlain string,
	customerExistingID, customerUpdatePhone, customerUpdateEmail *string,
	customerFullName, customerPhone, customerEmail string,
	tokenHash string,
	tokenIssuedAt, tokenExpiresAt time.Time,
) CreatePublicInput {
	customer := CustomerInput{}
	if customerExistingID != nil {
		id := *customerExistingID
		customer.ExistingID = &id
	} else {
		customer.New = &NewCustomerInput{
			FullName: customerFullName,
			Phone:    stringPtrOrNil(customerPhone),
			Email:    stringPtrOrNil(customerEmail),
		}
	}

	var home *HomeService
	if homeAddress != nil && homeLatitude != nil && homeLongitude != nil {
		home = &HomeService{Address: *homeAddress, Latitude: *homeLatitude, Longitude: *homeLongitude}
	}

	input := CreatePublicInput{
		ProfessionalID: professionalID,
		ServiceID:      serviceID,
		AttendeeName:   attendeeName,
		StartsAt:       startsAt,
		EndsAt:         endsAt,
		Service: ServiceSnapshot{
			Name:             serviceName,
			DurationMinutes:  durationMinutes,
			PriceAmountCents: priceAmountCents,
			Currency:         currency,
		},
		CustomerNote:        customerNote,
		HomeService:         home,
		BusinessName:        businessName,
		Timezone:            timezone,
		TokenPlain:          tokenPlain,
		Customer:            customer,
		CustomerUpdatePhone: customerUpdatePhone,
		CustomerUpdateEmail: customerUpdateEmail,
		TokenHash:           tokenHash,
		TokenIssuedAt:       tokenIssuedAt,
		TokenExpiresAt:      tokenExpiresAt,
	}
	return input
}

// nexosRepository es lo que NexosAppointmentAdapter necesita del repositorio real:
// la misma creación pública (el origen nexos viaja en la entrada) y su consulta de
// repetición con la operación y la vigencia propias de Nexos.
type nexosRepository interface {
	CreatePublic(ctx context.Context, businessID string, input CreatePublicInput, key idempotency.Key, fingerprint idempotency.Fingerprint) (CreatePublicResult, error)
	ReplayNexos(ctx context.Context, businessID string, key idempotency.Key, fingerprint idempotency.Fingerprint) (CreatePublicResult, error)
}

// NexosAppointmentAdapter satisface, de forma estructural,
// publicbooking.NexosAppointmentPort. Igual que PublicAppointmentAdapter, existe en
// booking para que publicbooking nunca lo importe (CA-002-06).
type NexosAppointmentAdapter struct {
	repo nexosRepository
}

// NewNexosAppointmentAdapter construye el adaptador a partir del repositorio real
// (booking/postgres.Repository).
func NewNexosAppointmentAdapter(repo nexosRepository) NexosAppointmentAdapter {
	return NexosAppointmentAdapter{repo: repo}
}

// CreateNexosAppointment implementa publicbooking.NexosAppointmentPort.
func (a NexosAppointmentAdapter) CreateNexosAppointment(
	ctx context.Context,
	businessID, businessName, timezone string,
	professionalID, serviceID string,
	startsAt, endsAt time.Time,
	attendeeName string,
	serviceName string,
	durationMinutes int,
	priceAmountCents int64,
	currency string,
	customerNote *string,
	customerExistingID *string,
	customerUpdatePhone *string,
	customerUpdateEmail *string,
	customerFullName, customerPhone, customerEmail string,
	tokenPlain, tokenHash string,
	tokenIssuedAt, tokenExpiresAt time.Time,
	professionalName, manageURL string,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
) (idempotency.Decision, idempotency.StoredResponse, error) {
	input := newCreatePublicInput(
		professionalID, serviceID, startsAt, endsAt, attendeeName, serviceName,
		durationMinutes, priceAmountCents, currency, customerNote,
		nil, nil, nil, businessName, timezone, tokenPlain,
		customerExistingID, customerUpdatePhone, customerUpdateEmail,
		customerFullName, customerPhone, customerEmail, tokenHash, tokenIssuedAt, tokenExpiresAt)
	input.Nexos = &NexosCreation{ProfessionalName: professionalName, ManageURL: manageURL}
	if err := input.validate(); err != nil {
		return idempotency.Decision{}, idempotency.StoredResponse{}, err
	}
	result, err := a.repo.CreatePublic(ctx, businessID, input, key, fingerprint)
	if err != nil {
		return idempotency.Decision{}, idempotency.StoredResponse{}, err
	}
	return result.Decision, result.Response, nil
}

// ReplayNexosAppointment implementa publicbooking.NexosAppointmentPort.
func (a NexosAppointmentAdapter) ReplayNexosAppointment(
	ctx context.Context,
	businessID string,
	key idempotency.Key,
	fingerprint idempotency.Fingerprint,
) (idempotency.Decision, idempotency.StoredResponse, error) {
	result, err := a.repo.ReplayNexos(ctx, businessID, key, fingerprint)
	if err != nil {
		return idempotency.Decision{}, idempotency.StoredResponse{}, err
	}
	return result.Decision, result.Response, nil
}
