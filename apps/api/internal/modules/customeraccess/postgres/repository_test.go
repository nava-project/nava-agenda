// Package postgres_test (pruebas de integración, HU-098) requiere
// PostgreSQL REAL con todas las migraciones aplicadas (incluida
// 20260916120000_add_public_resolve_appointment_token_tenant.sql) y
// database/testdata/{hu098_acceso_turno.sql} cargado. Cada prueba crea su
// propia cita con booking/postgres.Repository.CreateInternal (la misma
// primitiva ya probada en booking/postgres/repository_test.go) sobre los
// negocios dedicados del fixture, y agrega su propia fila
// appointment_access_token con SQL directo: esa tabla es responsabilidad
// de customeraccess/publicbooking, no de booking (nava-docs/agenda/03-desarrollo/
// estrategia-pruebas.md §2 prohíbe mocks para RLS/resolución de tenant sin
// contexto).
//
//	export TEST_DATABASE_URL="postgres://agenda_app:app_test@localhost:5432/postgres?sslmode=disable"
//	go test -race ./internal/modules/customeraccess/postgres/...
package postgres_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"nava-agenda/internal/modules/booking"
	bookingpostgres "nava-agenda/internal/modules/booking/postgres"
	"nava-agenda/internal/modules/customeraccess"
	customeraccesspostgres "nava-agenda/internal/modules/customeraccess/postgres"
	"nava-agenda/internal/platform/config"
	"nava-agenda/internal/platform/database"
	"nava-agenda/internal/platform/idempotency"
)

const (
	testDatabaseURL = "postgres://agenda_app@localhost:5432/agenda_test?sslmode=disable"

	// Par dedicado de hu098_acceso_turno.sql: shopUno exige razón NUNCA
	// (client_allowed=true, reason_required=false, deadline=30) y shopDos
	// prohíbe la cancelación tardía del cliente por completo
	// (client_allowed=false, reason_required=false, deadline=90) -valores
	// deliberadamente distintos para que una fuga cruzada de política sea
	// detectable (CA-098-05).
	shopUno         = "00980001-0098-0098-0098-009800010001"
	professionalUno = "00980011-0098-0098-0098-009800110011"
	serviceUno      = "00980012-0098-0098-0098-009800120012"

	shopDos         = "00980002-0098-0098-0098-009800020002"
	professionalDos = "00980021-0098-0098-0098-009800210021"
	serviceDos      = "00980022-0098-0098-0098-009800220022"
)

func setupTestDB(t *testing.T) *database.DB {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		url = testDatabaseURL
	}
	cfg := config.Config{
		Environment:              "test",
		DatabaseMaxConns:         10,
		DatabaseMinConns:         2,
		DatabaseMaxConnLifetime:  time.Hour,
		DatabaseMaxConnIdleTime:  30 * time.Minute,
		DatabaseConnectTimeout:   5 * time.Second,
		DatabaseStatementTimeout: 10 * time.Second,
	}
	db, err := database.NewDB(config.DatabaseDSN(url), cfg)
	if err != nil {
		t.Fatalf("database.NewDB: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func uniqueDigits(t *testing.T, n int) string {
	t.Helper()
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	digits := make([]byte, n)
	for i, b := range buf {
		digits[i] = '0' + b%10
	}
	return string(digits)
}

// createTestAppointment crea una cita real (booking.CreateInternal) dentro
// de shopID, con un cliente nuevo propio de la prueba, y devuelve la cita
// creada.
func createTestAppointment(t *testing.T, db *database.DB, shopID, professionalID, serviceID string, status booking.Status) booking.Appointment {
	t.Helper()
	repo := bookingpostgres.New(db, idempotency.NewSQLCoordinator())

	fullName := "Cliente de prueba HU-098 " + uniqueDigits(t, 6)
	// Desplazamiento aleatorio de días/minutos para que llamadas repetidas
	// (incluso dentro de la misma prueba, mismo profesional) nunca choquen con
	// appointment_professional_interval_excl ni con una corrida anterior contra el
	// mismo PostgreSQL persistente (agenda_app no puede DELETE
	// appointment, RN-HIS-02, mismo motivo que uniqueSuffix en
	// booking/postgres/repository_test.go).
	offsetDays, err := rand.Int(rand.Reader, big.NewInt(3650))
	if err != nil {
		t.Fatalf("rand.Int: %v", err)
	}
	offsetMinutes, err := rand.Int(rand.Reader, big.NewInt(20))
	if err != nil {
		t.Fatalf("rand.Int: %v", err)
	}
	starts := time.Date(2027, 3, 15, 8, 0, 0, 0, time.UTC).
		AddDate(0, 0, int(offsetDays.Int64())).
		Add(time.Duration(offsetMinutes.Int64()) * time.Hour)

	created, err := repo.CreateInternal(context.Background(), shopID, booking.CreateInternalInput{
		ProfessionalID: professionalID,
		ServiceID:      serviceID,
		AttendeeName:   fullName,
		StartsAt:       starts,
		EndsAt:         starts.Add(30 * time.Minute),
		Origin:         booking.OriginPublic,
		Service: booking.ServiceSnapshot{
			Name:             "Corte de prueba HU-098",
			DurationMinutes:  30,
			PriceAmountCents: 2000000,
			Currency:         "COP",
		},
		Customer: booking.CustomerInput{
			New: &booking.NewCustomerInput{FullName: fullName},
		},
		Actor: booking.Actor{Type: booking.ActorTypeSystem},
	})
	if err != nil {
		t.Fatalf("CreateInternal: %v", err)
	}
	appointment := created.Appointment

	if status != booking.StatusConfirmed {
		err := db.InTenantTx(context.Background(), database.BusinessID(shopID), func(ctx context.Context, q database.Queries) error {
			_, err := q.Exec(ctx, `UPDATE appointment SET status = $1, resolved_at = now() WHERE id = $2`, string(status), appointment.ID)
			return err
		})
		if err != nil {
			t.Fatalf("forzar status %q: %v", status, err)
		}
		appointment.Status = status
	}
	return appointment
}

// tokenState describe cómo insertar la fila appointment_access_token de una
// prueba: vigente, vencida o revocada (DEC-089, CA-098-02).
type tokenState struct {
	expiresIn time.Duration // 0 = sin vencimiento
	expired   bool
	revoked   bool
}

// insertAccessToken genera un token en claro nuevo, inserta su hash con el
// estado pedido y devuelve el valor en claro (lo único que
// ResolveAppointmentByTokenHash acepta).
func insertAccessToken(t *testing.T, db *database.DB, shopID, appointmentID string, st tokenState) string {
	t.Helper()
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	plain := hex.EncodeToString(buf)
	sum := sha256.Sum256([]byte(plain))
	hash := hex.EncodeToString(sum[:])

	issuedAt := time.Now().UTC().Add(-1 * time.Hour)
	if st.expired {
		issuedAt = time.Now().UTC().Add(-120 * 24 * time.Hour)
	}

	var expiresAt *time.Time
	switch {
	case st.expired:
		e := issuedAt.Add(10 * 24 * time.Hour)
		expiresAt = &e
	case st.expiresIn > 0:
		e := issuedAt.Add(st.expiresIn)
		expiresAt = &e
	}

	var revokedAt *time.Time
	if st.revoked {
		r := issuedAt.Add(time.Minute)
		revokedAt = &r
	}

	err := db.InTenantTx(context.Background(), database.BusinessID(shopID), func(ctx context.Context, q database.Queries) error {
		_, err := q.Exec(ctx,
			`INSERT INTO appointment_access_token (business_id, appointment_id, token_hash, issued_at, expires_at, revoked_at)
			 VALUES ($1, $2, $3, $4, $5, $6)`,
			shopID, appointmentID, hash, issuedAt, expiresAt, revokedAt,
		)
		return err
	})
	if err != nil {
		t.Fatalf("insertAccessToken: %v", err)
	}
	return plain
}

func TestResolveAppointmentByTokenHash_ValidToken_ReturnsView(t *testing.T) {
	db := setupTestDB(t)
	repo := customeraccesspostgres.New(db)

	appointment := createTestAppointment(t, db, shopUno, professionalUno, serviceUno, booking.StatusConfirmed)
	tokenPlain := insertAccessToken(t, db, shopUno, appointment.ID, tokenState{expiresIn: 90 * 24 * time.Hour})

	sum := sha256.Sum256([]byte(tokenPlain))
	hash := hex.EncodeToString(sum[:])

	view, found, err := repo.ResolveAppointmentByTokenHash(context.Background(), hash)
	if err != nil {
		t.Fatalf("ResolveAppointmentByTokenHash: %v", err)
	}
	if !found {
		t.Fatal("expected found = true for a valid token")
	}
	if view.BusinessName != "Barbería de prueba HU-098 Uno" {
		t.Fatalf("BusinessName = %q", view.BusinessName)
	}
	if view.Timezone != "America/Bogota" {
		t.Fatalf("Timezone = %q", view.Timezone)
	}
	if view.AttendeeName != appointment.AttendeeName {
		t.Fatalf("AttendeeName = %q, want %q", view.AttendeeName, appointment.AttendeeName)
	}
	if view.ServiceName != "Corte de prueba HU-098" || view.DurationMinutes != 30 {
		t.Fatalf("service snapshot inesperado: %+v", view)
	}
	if view.ProfessionalName != "Barbero HU-098 Uno" {
		t.Fatalf("ProfessionalName = %q", view.ProfessionalName)
	}
	if !view.StartsAt.Equal(appointment.StartsAt) || !view.EndsAt.Equal(appointment.EndsAt) {
		t.Fatalf("intervalo inesperado: %+v", view)
	}
	if view.Status != string(booking.StatusConfirmed) {
		t.Fatalf("Status = %q", view.Status)
	}
	if view.CancellationDeadlineMinutes != 30 || !view.LateCancellationClientAllowed || view.LateCancellationReasonRequired {
		t.Fatalf("política de cancelación inesperada: %+v", view)
	}
}

func TestResolveAppointmentByTokenHash_ExpiredToken_NotFound(t *testing.T) {
	db := setupTestDB(t)
	repo := customeraccesspostgres.New(db)

	appointment := createTestAppointment(t, db, shopUno, professionalUno, serviceUno, booking.StatusConfirmed)
	tokenPlain := insertAccessToken(t, db, shopUno, appointment.ID, tokenState{expired: true})

	sum := sha256.Sum256([]byte(tokenPlain))
	hash := hex.EncodeToString(sum[:])

	_, found, err := repo.ResolveAppointmentByTokenHash(context.Background(), hash)
	if err != nil {
		t.Fatalf("ResolveAppointmentByTokenHash: %v", err)
	}
	if found {
		t.Fatal("un token vencido no debe resolver (CA-098-02)")
	}
}

func TestResolveAppointmentByTokenHash_RevokedToken_NotFound(t *testing.T) {
	db := setupTestDB(t)
	repo := customeraccesspostgres.New(db)

	appointment := createTestAppointment(t, db, shopUno, professionalUno, serviceUno, booking.StatusConfirmed)
	tokenPlain := insertAccessToken(t, db, shopUno, appointment.ID, tokenState{expiresIn: 90 * 24 * time.Hour, revoked: true})

	sum := sha256.Sum256([]byte(tokenPlain))
	hash := hex.EncodeToString(sum[:])

	_, found, err := repo.ResolveAppointmentByTokenHash(context.Background(), hash)
	if err != nil {
		t.Fatalf("ResolveAppointmentByTokenHash: %v", err)
	}
	if found {
		t.Fatal("un token revocado no debe resolver (CA-098-02)")
	}
}

// DEC-136: un turno cancelado conserva el enlace vigente y lo muestra como
// cancelado; solo vencer o anonimizar lo vuelve inaccesible.
func TestResolveAppointmentByTokenHash_CancelledAppointment_StillResolves(t *testing.T) {
	db := setupTestDB(t)
	repo := customeraccesspostgres.New(db)

	appointment := createTestAppointment(t, db, shopUno, professionalUno, serviceUno, booking.StatusCancelledByCustomer)
	tokenPlain := insertAccessToken(t, db, shopUno, appointment.ID, tokenState{expiresIn: 90 * 24 * time.Hour})

	view, found, err := repo.ResolveAppointmentByTokenHash(context.Background(), tokenHash(tokenPlain))
	if err != nil {
		t.Fatalf("ResolveAppointmentByTokenHash: %v", err)
	}
	if !found {
		t.Fatal("un turno cancelado con enlace vigente debe resolver (DEC-136)")
	}
	if view.Status != string(booking.StatusCancelledByCustomer) {
		t.Fatalf("Status = %q, want cancelled_by_customer", view.Status)
	}
}

func TestResolveAppointmentByTokenHash_UnknownToken_NotFound(t *testing.T) {
	db := setupTestDB(t)
	repo := customeraccesspostgres.New(db)

	sum := sha256.Sum256([]byte("token-que-nunca-se-emitio"))
	hash := hex.EncodeToString(sum[:])

	_, found, err := repo.ResolveAppointmentByTokenHash(context.Background(), hash)
	if err != nil {
		t.Fatalf("ResolveAppointmentByTokenHash: %v", err)
	}
	if found {
		t.Fatal("un hash nunca emitido no debe resolver")
	}
}

// TestResolveAppointmentByTokenHash_TenantIsolation cubre CA-098-05: un
// token de shopDos jamás expone datos ni política de shopUno, y viceversa,
// aunque ambas citas existan al mismo tiempo con políticas deliberadamente
// distintas (ver comentario de shopUno/shopDos arriba).
func TestResolveAppointmentByTokenHash_TenantIsolation(t *testing.T) {
	db := setupTestDB(t)
	repo := customeraccesspostgres.New(db)

	apptUno := createTestAppointment(t, db, shopUno, professionalUno, serviceUno, booking.StatusConfirmed)
	tokenUno := insertAccessToken(t, db, shopUno, apptUno.ID, tokenState{expiresIn: 90 * 24 * time.Hour})

	apptDos := createTestAppointment(t, db, shopDos, professionalDos, serviceDos, booking.StatusConfirmed)
	tokenDos := insertAccessToken(t, db, shopDos, apptDos.ID, tokenState{expiresIn: 90 * 24 * time.Hour})

	sumUno := sha256.Sum256([]byte(tokenUno))
	viewUno, foundUno, err := repo.ResolveAppointmentByTokenHash(context.Background(), hex.EncodeToString(sumUno[:]))
	if err != nil || !foundUno {
		t.Fatalf("resolver token de shopUno: found=%v err=%v", foundUno, err)
	}
	if viewUno.BusinessName != "Barbería de prueba HU-098 Uno" {
		t.Fatalf("el token de shopUno resolvió otro negocio: %+v", viewUno)
	}
	if viewUno.CancellationDeadlineMinutes != 30 || !viewUno.LateCancellationClientAllowed {
		t.Fatalf("el token de shopUno trae la política de otro negocio: %+v", viewUno)
	}

	sumDos := sha256.Sum256([]byte(tokenDos))
	viewDos, foundDos, err := repo.ResolveAppointmentByTokenHash(context.Background(), hex.EncodeToString(sumDos[:]))
	if err != nil || !foundDos {
		t.Fatalf("resolver token de shopDos: found=%v err=%v", foundDos, err)
	}
	if viewDos.BusinessName != "Barbería de prueba HU-098 Dos" {
		t.Fatalf("el token de shopDos resolvió otro negocio: %+v", viewDos)
	}
	if viewDos.CancellationDeadlineMinutes != 90 || viewDos.LateCancellationClientAllowed {
		t.Fatalf("el token de shopDos trae la política de otro negocio: %+v", viewDos)
	}
}

// TestResolveAppointmentByTokenHash_Vocabulary_PerTenant cubre DEC-119: el turno
// trae el vocabulario de SU negocio (el inicial en shopUno, el configurado en
// shopDos) sin mezclar el de la otra (CA-098-05, RN-TEN-01).
func TestResolveAppointmentByTokenHash_Vocabulary_PerTenant(t *testing.T) {
	db := setupTestDB(t)
	repo := customeraccesspostgres.New(db)

	// shopDos pasa a llamarse «estudio» y su profesional «tatuadora»; se restaura
	// al terminar porque el negocio del fixture es compartida.
	write := func(business, businessGender, term, plural, gender string) error {
		return db.InTenantTx(context.Background(), database.BusinessID(shopDos), func(ctx context.Context, q database.Queries) error {
			_, err := q.Exec(ctx,
				`UPDATE business
				    SET business_term = $2, business_term_gender = $3,
				        professional_term = $4, professional_term_plural = $5, professional_term_gender = $6
				  WHERE id = $1`,
				shopDos, business, businessGender, term, plural, gender,
			)
			return err
		})
	}
	if err := write("estudio", "masculine", "tatuadora", "tatuadoras", "feminine"); err != nil {
		t.Fatalf("fijar vocabulario: %v", err)
	}
	t.Cleanup(func() { _ = write("barbería", "feminine", "barbero", "barberos", "masculine") })

	apptUno := createTestAppointment(t, db, shopUno, professionalUno, serviceUno, booking.StatusConfirmed)
	tokenUno := insertAccessToken(t, db, shopUno, apptUno.ID, tokenState{expiresIn: 90 * 24 * time.Hour})
	apptDos := createTestAppointment(t, db, shopDos, professionalDos, serviceDos, booking.StatusConfirmed)
	tokenDos := insertAccessToken(t, db, shopDos, apptDos.ID, tokenState{expiresIn: 90 * 24 * time.Hour})

	sumUno := sha256.Sum256([]byte(tokenUno))
	viewUno, found, err := repo.ResolveAppointmentByTokenHash(context.Background(), hex.EncodeToString(sumUno[:]))
	if err != nil || !found {
		t.Fatalf("resolver token de shopUno: found=%v err=%v", found, err)
	}
	if v := viewUno.Vocabulary; v.BusinessTerm != "negocio" || v.BusinessTermGender != "masculine" ||
		v.ProfessionalTerm != "profesional" || v.ProfessionalTermPlural != "profesionales" ||
		v.ProfessionalTermGender != "masculine" {
		t.Fatalf("shopUno debe traer el vocabulario inicial: %+v", v)
	}

	sumDos := sha256.Sum256([]byte(tokenDos))
	viewDos, found, err := repo.ResolveAppointmentByTokenHash(context.Background(), hex.EncodeToString(sumDos[:]))
	if err != nil || !found {
		t.Fatalf("resolver token de shopDos: found=%v err=%v", found, err)
	}
	if v := viewDos.Vocabulary; v.BusinessTerm != "estudio" || v.BusinessTermGender != "masculine" ||
		v.ProfessionalTerm != "tatuadora" || v.ProfessionalTermPlural != "tatuadoras" ||
		v.ProfessionalTermGender != "feminine" {
		t.Fatalf("shopDos debe traer su propio vocabulario: %+v", v)
	}
}

// HU-100 (CA-100-01): «Calificar» solo se ofrece con el turno completado y sin
// reseña; con la reseña ya dejada, la vista la trae y deja de ofrecerla.
func TestResolveAppointmentByTokenHash_CanReview_FollowsStatusAndExistingReview(t *testing.T) {
	db := setupTestDB(t)
	repo := customeraccesspostgres.New(db)
	hashOf := func(plain string) string {
		sum := sha256.Sum256([]byte(plain))
		return hex.EncodeToString(sum[:])
	}

	confirmed := createTestAppointment(t, db, shopUno, professionalUno, serviceUno, booking.StatusConfirmed)
	view, found, err := repo.ResolveAppointmentByTokenHash(context.Background(),
		hashOf(insertAccessToken(t, db, shopUno, confirmed.ID, tokenState{expiresIn: 90 * 24 * time.Hour})))
	if err != nil || !found || view.CanReview || view.Review != nil {
		t.Fatalf("confirmado: found=%v err=%v canReview=%v review=%v", found, err, view.CanReview, view.Review)
	}

	completed := createTestAppointment(t, db, shopUno, professionalUno, serviceUno, booking.StatusCompleted)
	plain := insertAccessToken(t, db, shopUno, completed.ID, tokenState{expiresIn: 90 * 24 * time.Hour})
	view, found, err = repo.ResolveAppointmentByTokenHash(context.Background(), hashOf(plain))
	if err != nil || !found || !view.CanReview || view.Review != nil {
		t.Fatalf("completado sin reseña: found=%v err=%v canReview=%v review=%v", found, err, view.CanReview, view.Review)
	}

	err = db.InTenantTx(context.Background(), database.BusinessID(shopUno), func(ctx context.Context, q database.Queries) error {
		_, err := q.Exec(ctx,
			`INSERT INTO professional_review (business_id, professional_id, appointment_id, rating, comment) VALUES ($1, $2, $3, 4, 'Bien')`,
			shopUno, professionalUno, completed.ID)
		return err
	})
	if err != nil {
		t.Fatalf("insertar reseña: %v", err)
	}
	view, _, err = repo.ResolveAppointmentByTokenHash(context.Background(), hashOf(plain))
	if err != nil || view.CanReview || view.Review == nil || view.Review.Rating != 4 || view.Review.Comment == nil || *view.Review.Comment != "Bien" {
		t.Fatalf("completado con reseña: err=%v canReview=%v review=%+v", err, view.CanReview, view.Review)
	}
}

func tokenHash(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// HU-099: el GET trae lo necesario para el If-Match de la cancelación. El
// versionToken calculado a partir de la vista debe ser EXACTAMENTE el que
// booking valida al cancelar (mismo AppointmentID y updated_at).
func TestResolveAppointmentByTokenHash_ExposesDataForVersionToken(t *testing.T) {
	db := setupTestDB(t)
	repo := customeraccesspostgres.New(db)
	bookingRepo := bookingpostgres.New(db, idempotency.NewSQLCoordinator())

	appointment := createTestAppointment(t, db, shopUno, professionalUno, serviceUno, booking.StatusConfirmed)
	tokenPlain := insertAccessToken(t, db, shopUno, appointment.ID, tokenState{expiresIn: 90 * 24 * time.Hour})

	view, found, err := repo.ResolveAppointmentByTokenHash(context.Background(), tokenHash(tokenPlain))
	if err != nil || !found {
		t.Fatalf("ResolveAppointmentByTokenHash: found=%v err=%v", found, err)
	}
	detail, ok, err := bookingRepo.GetAppointmentDetail(context.Background(), shopUno, appointment.ID)
	if err != nil || !ok {
		t.Fatalf("GetAppointmentDetail: found=%v err=%v", ok, err)
	}
	if got := booking.EncodeVersionToken(view.AppointmentID, view.UpdatedAt); got != detail.VersionToken {
		t.Fatalf("versionToken = %q, want %q", got, detail.VersionToken)
	}
}

func TestResolveCancellationTarget_ValidToken_ReturnsInternalIDs(t *testing.T) {
	db := setupTestDB(t)
	repo := customeraccesspostgres.New(db)

	appointment := createTestAppointment(t, db, shopUno, professionalUno, serviceUno, booking.StatusConfirmed)
	tokenPlain := insertAccessToken(t, db, shopUno, appointment.ID, tokenState{expiresIn: 90 * 24 * time.Hour})

	target, found, err := repo.ResolveCancellationTarget(context.Background(), tokenHash(tokenPlain))
	if err != nil || !found {
		t.Fatalf("ResolveCancellationTarget: found=%v err=%v", found, err)
	}
	if target.BusinessID != shopUno || target.AppointmentID != appointment.ID {
		t.Fatalf("target = %+v", target)
	}
}

func TestResolveCancellationTarget_UnusableTokensAreAllNotFound(t *testing.T) {
	db := setupTestDB(t)
	repo := customeraccesspostgres.New(db)

	appointment := createTestAppointment(t, db, shopUno, professionalUno, serviceUno, booking.StatusConfirmed)
	cases := map[string]string{
		"vencido":     insertAccessToken(t, db, shopUno, appointment.ID, tokenState{expired: true}),
		"revocado":    insertAccessToken(t, db, shopUno, appointment.ID, tokenState{expiresIn: 90 * 24 * time.Hour, revoked: true}),
		"inexistente": "token-que-nunca-se-emitio",
	}
	for name, plain := range cases {
		_, found, err := repo.ResolveCancellationTarget(context.Background(), tokenHash(plain))
		if err != nil || found {
			t.Fatalf("%s: found=%v err=%v, se esperaba not found sin error", name, found, err)
		}
	}
}

// RN-TEN-01: cada token resuelve únicamente a la cita de SU negocio.
func TestResolveCancellationTarget_TenantIsolation(t *testing.T) {
	db := setupTestDB(t)
	repo := customeraccesspostgres.New(db)

	apptUno := createTestAppointment(t, db, shopUno, professionalUno, serviceUno, booking.StatusConfirmed)
	tokenUno := insertAccessToken(t, db, shopUno, apptUno.ID, tokenState{expiresIn: 90 * 24 * time.Hour})
	apptDos := createTestAppointment(t, db, shopDos, professionalDos, serviceDos, booking.StatusConfirmed)
	tokenDos := insertAccessToken(t, db, shopDos, apptDos.ID, tokenState{expiresIn: 90 * 24 * time.Hour})

	uno, foundUno, err := repo.ResolveCancellationTarget(context.Background(), tokenHash(tokenUno))
	if err != nil || !foundUno || uno.BusinessID != shopUno || uno.AppointmentID != apptUno.ID {
		t.Fatalf("token de shopUno: %+v found=%v err=%v", uno, foundUno, err)
	}
	dos, foundDos, err := repo.ResolveCancellationTarget(context.Background(), tokenHash(tokenDos))
	if err != nil || !foundDos || dos.BusinessID != shopDos || dos.AppointmentID != apptDos.ID {
		t.Fatalf("token de shopDos: %+v found=%v err=%v", dos, foundDos, err)
	}
}

// HU-104 (DEC-178): la lectura cuenta solo las reprogramaciones hechas por el
// cliente, y el destino del token trae la zona del negocio.
func TestResolveAppointmentByTokenHash_CountsOnlyCustomerReschedules(t *testing.T) {
	db := setupTestDB(t)
	repo := customeraccesspostgres.New(db)

	appointment := createTestAppointment(t, db, shopUno, professionalUno, serviceUno, booking.StatusConfirmed)
	tokenPlain := insertAccessToken(t, db, shopUno, appointment.ID, tokenState{expiresIn: 90 * 24 * time.Hour})

	err := db.InTenantTx(context.Background(), database.BusinessID(shopUno), func(ctx context.Context, q database.Queries) error {
		for _, actor := range []string{"customer", "system"} {
			var customer any
			if actor == "customer" {
				customer = appointment.CustomerID
			}
			if _, err := q.Exec(ctx, `
				INSERT INTO appointment_history (business_id, appointment_id, event_type, actor_type, actor_customer_id)
				VALUES ($1, $2, 'appointment_rescheduled', $3, $4)`,
				shopUno, appointment.ID, actor, customer); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("insert history: %v", err)
	}

	view, found, err := repo.ResolveAppointmentByTokenHash(context.Background(), tokenHash(tokenPlain))
	if err != nil || !found {
		t.Fatalf("ResolveAppointmentByTokenHash: found=%v err=%v", found, err)
	}
	if view.CustomerReschedules != 1 {
		t.Fatalf("CustomerReschedules = %d, quiero 1 (el del sistema no cuenta)", view.CustomerReschedules)
	}

	target, found, err := repo.ResolveCancellationTarget(context.Background(), tokenHash(tokenPlain))
	if err != nil || !found || target.Timezone == "" || target.Timezone != view.Timezone {
		t.Fatalf("target = %+v found=%v err=%v", target, found, err)
	}
}

// El logo del negocio (DEC-195) llega como ruta pública versionada solo si el negocio tiene
// logo Y enlace público; el de otro negocio no se mezcla.
func TestResolveAppointmentByTokenHash_LogoPath_NeedsLogoAndSlugAndIsPerTenant(t *testing.T) {
	db := setupTestDB(t)
	repo := customeraccesspostgres.New(db)
	ctx := context.Background()

	resolve := func(shop string) *string {
		t.Helper()
		professional, service := professionalUno, serviceUno
		if shop == shopDos {
			professional, service = professionalDos, serviceDos
		}
		appointment := createTestAppointment(t, db, shop, professional, service, booking.StatusConfirmed)
		plain := insertAccessToken(t, db, shop, appointment.ID, tokenState{expiresIn: 24 * time.Hour})
		sum := sha256.Sum256([]byte(plain))
		view, found, err := repo.ResolveAppointmentByTokenHash(ctx, hex.EncodeToString(sum[:]))
		if err != nil || !found {
			t.Fatalf("resolve %s: found=%v err=%v", shop, found, err)
		}
		return view.LogoPath
	}
	exec := func(shop, sql string, args ...any) {
		t.Helper()
		if err := db.InTenantTx(ctx, database.BusinessID(shop), func(ctx context.Context, q database.Queries) error {
			_, err := q.Exec(ctx, sql, args...)
			return err
		}); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	var oldSlug *string
	if err := db.InTenantTx(ctx, database.BusinessID(shopUno), func(ctx context.Context, q database.Queries) error {
		return q.QueryRow(ctx, `SELECT public_slug FROM business WHERE id = $1`, shopUno).Scan(&oldSlug)
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		exec(shopUno, `DELETE FROM business_logo WHERE business_id = $1`, shopUno)
		exec(shopUno, `UPDATE business SET public_slug = $2 WHERE id = $1`, shopUno, oldSlug)
	})

	exec(shopUno, `UPDATE business SET public_slug = NULL WHERE id = $1`, shopUno)
	exec(shopUno, `INSERT INTO business_logo (business_id, content_type, image) VALUES ($1, 'image/png', '\x89')
	               ON CONFLICT (business_id) DO NOTHING`, shopUno)
	if got := resolve(shopUno); got != nil {
		t.Fatalf("con logo pero sin enlace público no hay ruta: %v", *got)
	}

	exec(shopUno, `UPDATE business SET public_slug = 'logo-prueba-uno' WHERE id = $1`, shopUno)
	got := resolve(shopUno)
	if got == nil || !strings.HasPrefix(*got, "/api/v1/public/businesses/logo-prueba-uno/logo?v=") {
		t.Fatalf("LogoPath = %v", got)
	}
	if other := resolve(shopDos); other != nil {
		t.Fatalf("shopDos no tiene logo y no hereda el de shopUno: %v", *other)
	}
}

// El enlace público y la foto de quien atiende (#885) llegan solo con enlace público; la foto es de
// quien atiende ese turno y no se mezcla con la de otro negocio.
func TestResolveAppointmentByTokenHash_BusinessSlugAndProfessionalPhotoPath(t *testing.T) {
	db := setupTestDB(t)
	repo := customeraccesspostgres.New(db)
	ctx := context.Background()

	resolve := func(shop string) customeraccess.AppointmentView {
		t.Helper()
		professional, service := professionalUno, serviceUno
		if shop == shopDos {
			professional, service = professionalDos, serviceDos
		}
		appointment := createTestAppointment(t, db, shop, professional, service, booking.StatusConfirmed)
		plain := insertAccessToken(t, db, shop, appointment.ID, tokenState{expiresIn: 24 * time.Hour})
		sum := sha256.Sum256([]byte(plain))
		view, found, err := repo.ResolveAppointmentByTokenHash(ctx, hex.EncodeToString(sum[:]))
		if err != nil || !found {
			t.Fatalf("resolve %s: found=%v err=%v", shop, found, err)
		}
		return view
	}
	exec := func(shop, sql string, args ...any) {
		t.Helper()
		if err := db.InTenantTx(ctx, database.BusinessID(shop), func(ctx context.Context, q database.Queries) error {
			_, err := q.Exec(ctx, sql, args...)
			return err
		}); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	var oldSlug *string
	if err := db.InTenantTx(ctx, database.BusinessID(shopUno), func(ctx context.Context, q database.Queries) error {
		return q.QueryRow(ctx, `SELECT public_slug FROM business WHERE id = $1`, shopUno).Scan(&oldSlug)
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		exec(shopUno, `DELETE FROM professional_photo WHERE business_id = $1 AND professional_id = $2`, shopUno, professionalUno)
		exec(shopUno, `UPDATE business SET public_slug = $2 WHERE id = $1`, shopUno, oldSlug)
	})

	exec(shopUno, `UPDATE business SET public_slug = NULL WHERE id = $1`, shopUno)
	exec(shopUno, `INSERT INTO professional_photo (business_id, professional_id, content_type, image)
	               VALUES ($1, $2, 'image/png', '\x89') ON CONFLICT (business_id, professional_id) DO NOTHING`,
		shopUno, professionalUno)
	view := resolve(shopUno)
	if view.BusinessSlug != nil || view.ProfessionalPhotoPath != nil {
		t.Fatalf("sin enlace público no hay slug ni foto servible: %v %v", view.BusinessSlug, view.ProfessionalPhotoPath)
	}

	exec(shopUno, `UPDATE business SET public_slug = 'foto-prueba-uno' WHERE id = $1`, shopUno)
	view = resolve(shopUno)
	if view.BusinessSlug == nil || *view.BusinessSlug != "foto-prueba-uno" {
		t.Fatalf("BusinessSlug = %v", view.BusinessSlug)
	}
	prefix := "/api/v1/public/businesses/foto-prueba-uno/professionals/" + professionalUno + "/photo?v="
	if view.ProfessionalPhotoPath == nil || !strings.HasPrefix(*view.ProfessionalPhotoPath, prefix) {
		t.Fatalf("ProfessionalPhotoPath = %v", view.ProfessionalPhotoPath)
	}
	if other := resolve(shopDos); other.ProfessionalPhotoPath != nil {
		t.Fatalf("shopDos no tiene foto y no hereda la de shopUno: %v", *other.ProfessionalPhotoPath)
	}
}
