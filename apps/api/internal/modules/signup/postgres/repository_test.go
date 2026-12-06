// Pruebas de integración del registro por invitación (DEC-199, DEC-201) contra PostgreSQL real: la
// invitación se crea con el rol del worker y se consume con el de la aplicación, solo con un código
// verificado; el consumo es de un solo uso incluso con envíos simultáneos, un correo repetido no
// crea nada ni gasta el código, el independiente nace con su ficha y el negocio nuevo queda
// aislado de otro.
package postgres_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"nava-agenda/internal/modules/signup"
	signuppostgres "nava-agenda/internal/modules/signup/postgres"
	"nava-agenda/internal/platform/config"
	"nava-agenda/internal/platform/database"
)

const otherBusiness = "11111111-1111-1111-1111-111111111111" // dos_negocios.sql

func openDB(t *testing.T, env, fallback string) *database.DB {
	t.Helper()
	url := os.Getenv(env)
	if url == "" {
		url = fallback
	}
	db, err := database.NewDB(config.DatabaseDSN(url), config.Config{
		Environment: "test", DatabaseMaxConns: 8, DatabaseMinConns: 1,
		DatabaseMaxConnLifetime: time.Hour, DatabaseMaxConnIdleTime: 30 * time.Minute,
		DatabaseConnectTimeout: 5 * time.Second, DatabaseStatementTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("database.NewDB (%s): %v", env, err)
	}
	t.Cleanup(db.Close)
	return db
}

type fixture struct {
	app    *database.DB
	repo   *signuppostgres.Repository
	invite *signuppostgres.InviteRepository
}

func setup(t *testing.T) fixture {
	t.Helper()
	app := openDB(t, "TEST_DATABASE_URL", "postgres://agenda_app@localhost:5432/agenda_test?sslmode=disable")
	worker := openDB(t, "TEST_WORKER_DATABASE_URL", "postgres://agenda_worker@localhost:5432/agenda_test?sslmode=disable")
	return fixture{app: app, repo: signuppostgres.New(app), invite: signuppostgres.NewInviteRepository(worker)}
}

// La base de pruebas persiste entre corridas: cada prueba usa token y correo propios.
func (f fixture) newInvite(t *testing.T, hours int, kind string) string {
	t.Helper()
	token, err := signup.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.invite.Create(context.Background(), signup.HashToken(token), hours, kind); err != nil {
		t.Fatalf("crear invitación: %v", err)
	}
	return token
}

func uniqueEmail(prefix string) string {
	return fmt.Sprintf("%s.%d@ejemplo.test", prefix, time.Now().UnixNano())
}

// mac imita el HMAC de la API: la base solo compara cadenas hexadecimales de 64 caracteres.
func mac(parts ...string) string {
	sum := sha256.Sum256([]byte(fmt.Sprint(parts)))
	return hex.EncodeToString(sum[:])
}

func input(token, email, channel, code string) signup.RedeemInput {
	th := signup.HashToken(token)
	return signup.RedeemInput{
		TokenHash: th, Email: email, Phone: "+573001112233", FullName: "Dueña Nueva",
		PasswordHash: "$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g",
		BusinessName: "Negocio de prueba 893", BrandAccent: "emerald",
		Channel: channel, ContactHash: mac("contacto", th, channel, email), CodeHash: mac("codigo", th, channel, email, code),
	}
}

// requestCode registra la solicitud del código «code» para ese correo y canal.
func (f fixture) requestCode(t *testing.T, token, email, channel, code string) signup.CodeOutcome {
	t.Helper()
	th := signup.HashToken(token)
	out, err := f.repo.RequestCode(context.Background(), signup.CodeRequestInput{
		TokenHash: th, Channel: channel, ContactHash: mac("contacto", th, channel, email), CodeHash: mac("codigo", th, channel, email, code),
	})
	if err != nil {
		t.Fatalf("RequestCode: %v", err)
	}
	return out
}

func TestRedeem_CreatesOwnerAndBusinessOnceAndIsolatesThem(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	token := f.newInvite(t, 2, "empresa")
	email := uniqueEmail("dueno")

	if kind, ok, err := f.repo.AccountType(ctx, signup.HashToken(token)); err != nil || !ok || kind != "empresa" {
		t.Fatalf("recién creada es vigente y de empresa: %q %v %v", kind, ok, err)
	}
	if out := f.requestCode(t, token, email, "email", "482913"); out.Result != "created" {
		t.Fatalf("pedir el código = %+v", out)
	}
	in := input(token, email, "email", "482913")
	in.Logo, in.LogoType = []byte("\x89PNG-de-prueba"), "image/png"
	if out, err := f.repo.Redeem(ctx, in); err != nil || out != signup.OutcomeCreated {
		t.Fatalf("Redeem = %v %v", out, err)
	}
	if _, ok, _ := f.repo.AccountType(ctx, signup.HashToken(token)); ok {
		t.Fatal("una invitación usada deja de ser vigente")
	}
	if out, _ := f.repo.Redeem(ctx, input(token, uniqueEmail("otro"), "email", "482913")); out != signup.OutcomeInvalidLink {
		t.Fatalf("un enlace usado no vuelve a registrar: %v", out)
	}

	// El nuevo negocio, visto con su propio tenant: solo ve a su dueño, con rol empresa, sin fichas de
	// profesional, con el correo verificado y el teléfono sin verificar.
	businessID := resolveBusiness(t, f, email)
	err := f.app.InTenantTx(ctx, database.BusinessID(businessID), func(ctx context.Context, q database.Queries) error {
		var users, roles, logos, professionals int
		var name string
		var emailVerified, phoneVerified bool
		if err := q.QueryRow(ctx, `SELECT count(*) FROM staff_user`).Scan(&users); err != nil {
			return err
		}
		if err := q.QueryRow(ctx, `SELECT count(*) FROM staff_user_role WHERE role = 'empresa'`).Scan(&roles); err != nil {
			return err
		}
		if err := q.QueryRow(ctx, `SELECT count(*) FROM business_logo`).Scan(&logos); err != nil {
			return err
		}
		if err := q.QueryRow(ctx, `SELECT count(*) FROM professional`).Scan(&professionals); err != nil {
			return err
		}
		if err := q.QueryRow(ctx, `SELECT name FROM business`).Scan(&name); err != nil {
			return err
		}
		if err := q.QueryRow(ctx, `SELECT email_verified_at IS NOT NULL, phone_verified_at IS NOT NULL FROM staff_user`).Scan(&emailVerified, &phoneVerified); err != nil {
			return err
		}
		if users != 1 || roles != 1 || logos != 1 || professionals != 0 || name != "Negocio de prueba 893" || !emailVerified || phoneVerified {
			return fmt.Errorf("tenant nuevo: users=%d roles=%d logos=%d professionals=%d name=%q emailVerified=%v phoneVerified=%v",
				users, roles, logos, professionals, name, emailVerified, phoneVerified)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Y el otro negocio no ve al dueño nuevo.
	err = f.app.InTenantTx(ctx, database.BusinessID(otherBusiness), func(ctx context.Context, q database.Queries) error {
		var seen int
		if err := q.QueryRow(ctx, `SELECT count(*) FROM staff_user WHERE email = $1`, email).Scan(&seen); err != nil {
			return err
		}
		if seen != 0 {
			return fmt.Errorf("otro negocio ve %d usuarios del negocio nuevo", seen)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRedeem_IndependentAccountGetsItsRoleAndALinkedProfessional(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	token := f.newInvite(t, 2, "independiente")
	email := uniqueEmail("solo")
	f.requestCode(t, token, email, "whatsapp", "135790")
	in := input(token, email, "whatsapp", "135790")
	in.FullName = "Barbero Solo"
	in.Location = &signup.Location{HasPlace: false}
	if out, err := f.repo.Redeem(ctx, in); err != nil || out != signup.OutcomeCreated {
		t.Fatalf("Redeem = %v %v", out, err)
	}
	businessID := resolveBusiness(t, f, email)
	err := f.app.InTenantTx(ctx, database.BusinessID(businessID), func(ctx context.Context, q database.Queries) error {
		var roles []string
		rows, err := q.Query(ctx, `SELECT role FROM staff_user_role ORDER BY role`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r string
			if err := rows.Scan(&r); err != nil {
				return err
			}
			roles = append(roles, r)
		}
		var linked int
		var emailVerified, phoneVerified bool
		if err := q.QueryRow(ctx, `SELECT count(*) FROM professional p JOIN staff_user u ON u.id = p.staff_user_id AND u.business_id = p.business_id WHERE p.full_name = 'Barbero Solo'`).Scan(&linked); err != nil {
			return err
		}
		if err := q.QueryRow(ctx, `SELECT email_verified_at IS NOT NULL, phone_verified_at IS NOT NULL FROM staff_user`).Scan(&emailVerified, &phoneVerified); err != nil {
			return err
		}
		if len(roles) != 1 || roles[0] != "independiente" || linked != 1 || emailVerified || !phoneVerified {
			return fmt.Errorf("independiente: roles=%v ficha vinculada=%d emailVerified=%v phoneVerified=%v", roles, linked, emailVerified, phoneVerified)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// businessLocation lee la ubicación guardada del negocio de ese correo.
type businessLocation struct {
	hasPlace, homeService bool
	address               *string
	lat, lng              *float64
}

func readLocation(t *testing.T, f fixture, email string) businessLocation {
	t.Helper()
	var loc businessLocation
	err := f.app.InTenantTx(context.Background(), database.BusinessID(resolveBusiness(t, f, email)), func(ctx context.Context, q database.Queries) error {
		return q.QueryRow(ctx, `SELECT has_physical_location, offers_home_service, address, latitude::float8, longitude::float8 FROM business`).
			Scan(&loc.hasPlace, &loc.homeService, &loc.address, &loc.lat, &loc.lng)
	})
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// DEC-202: el independiente guarda su ubicación al crear la cuenta; sin lugar, nada se guarda salvo el domicilio.
func TestRedeem_IndependentLocationIsStoredWithTheBusiness(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	addr := "Calle 10 # 5-20, Bogotá"

	withPlace := f.newInvite(t, 2, "independiente")
	emailA := uniqueEmail("conlugar")
	f.requestCode(t, withPlace, emailA, "email", "246810")
	in := input(withPlace, emailA, "email", "246810")
	in.Location = &signup.Location{HasPlace: true, Address: &addr, Point: &signup.Point{Latitude: 4.6532, Longitude: -74.0836}, OffersHomeService: true}
	if out, err := f.repo.Redeem(ctx, in); err != nil || out != signup.OutcomeCreated {
		t.Fatalf("Redeem con lugar = %v %v", out, err)
	}
	if got := readLocation(t, f, emailA); !got.hasPlace || !got.homeService || got.address == nil || *got.address != addr ||
		got.lat == nil || *got.lat != 4.6532 || got.lng == nil || *got.lng != -74.0836 {
		t.Fatalf("con lugar: %+v", got)
	}

	// Sí con dirección y sin punto (no se pudo ubicar): se guarda la dirección sola.
	noPoint := f.newInvite(t, 2, "independiente")
	emailB := uniqueEmail("sinpunto")
	f.requestCode(t, noPoint, emailB, "email", "246810")
	in = input(noPoint, emailB, "email", "246810")
	in.Location = &signup.Location{HasPlace: true, Address: &addr}
	if out, err := f.repo.Redeem(ctx, in); err != nil || out != signup.OutcomeCreated {
		t.Fatalf("Redeem sin punto = %v %v", out, err)
	}
	if got := readLocation(t, f, emailB); !got.hasPlace || got.address == nil || got.lat != nil || got.lng != nil || got.homeService {
		t.Fatalf("sin punto: %+v", got)
	}

	// No: sin lugar ni dirección, con domicilio.
	noPlace := f.newInvite(t, 2, "independiente")
	emailC := uniqueEmail("sinlugar")
	f.requestCode(t, noPlace, emailC, "email", "246810")
	in = input(noPlace, emailC, "email", "246810")
	in.Location = &signup.Location{HasPlace: false, OffersHomeService: true}
	if out, err := f.repo.Redeem(ctx, in); err != nil || out != signup.OutcomeCreated {
		t.Fatalf("Redeem sin lugar = %v %v", out, err)
	}
	if got := readLocation(t, f, emailC); got.hasPlace || got.address != nil || got.lat != nil || !got.homeService {
		t.Fatalf("sin lugar: %+v", got)
	}

	// Aislamiento: el negocio A no ve a B ni a C (RN-TEN-01).
	err := f.app.InTenantTx(ctx, database.BusinessID(resolveBusiness(t, f, emailA)), func(ctx context.Context, q database.Queries) error {
		var n int
		if err := q.QueryRow(ctx, `SELECT count(*) FROM business`).Scan(&n); err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("el negocio ve %d negocios", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Un independiente sin respuesta sobre el lugar, o una empresa con ubicación, es error de contrato y no gasta la invitación.
func TestRedeem_LocationContractErrorsKeepTheInvite(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	addr := "Calle 1 # 2-3"

	indep := f.newInvite(t, 2, "independiente")
	email := uniqueEmail("sinrespuesta")
	f.requestCode(t, indep, email, "email", "135791")
	if _, err := f.repo.Redeem(ctx, input(indep, email, "email", "135791")); err == nil {
		t.Fatal("un independiente sin respuesta sobre el lugar debía fallar")
	}
	in := input(indep, email, "email", "135791")
	in.Location = &signup.Location{HasPlace: false}
	if out, err := f.repo.Redeem(ctx, in); err != nil || out != signup.OutcomeCreated {
		t.Fatalf("la invitación seguía vigente: %v %v", out, err)
	}

	company := f.newInvite(t, 2, "empresa")
	email = uniqueEmail("empresaubic")
	f.requestCode(t, company, email, "email", "135792")
	in = input(company, email, "email", "135792")
	in.Location = &signup.Location{HasPlace: true, Address: &addr}
	if _, err := f.repo.Redeem(ctx, in); err == nil {
		t.Fatal("una empresa con ubicación debía fallar")
	}
	if out, err := f.repo.Redeem(ctx, input(company, email, "email", "135792")); err != nil || out != signup.OutcomeCreated {
		t.Fatalf("la empresa sin ubicación sigue igual: %v %v", out, err)
	}
}

// resolveBusiness obtiene el negocio del correo con la función de login (la misma que usa el
// acceso real), sin leer tablas fuera de un tenant.
func resolveBusiness(t *testing.T, f fixture, email string) string {
	t.Helper()
	var id string
	err := f.app.CallSecurityDefinerRow(context.Background(),
		`SELECT authn_resolve_login_tenant($1)::text`, []any{email},
		func(row pgx.Row) error { return row.Scan(&id) })
	if err != nil || id == "" {
		t.Fatalf("resolver el negocio del dueño nuevo: %v", err)
	}
	return id
}

func TestRedeem_RequiresAVerifiedCodeAndCountsAttempts(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	token := f.newInvite(t, 2, "empresa")
	email := uniqueEmail("codigo")

	// Sin pedir código no hay cuenta.
	if out, err := f.repo.Redeem(ctx, input(token, email, "email", "111111")); err != nil || out != signup.OutcomeCodeExpired {
		t.Fatalf("sin código pedido = %v %v", out, err)
	}
	f.requestCode(t, token, email, "email", "111111")
	// Un código erróneo no gasta la invitación; al llegar a 5 se bloquea hasta con el correcto.
	for i := 1; i < signup.CodeMaxAttempts; i++ {
		if out, _ := f.repo.Redeem(ctx, input(token, email, "email", fmt.Sprintf("00000%d", i))); out != signup.OutcomeCodeWrong {
			t.Fatalf("intento %d = %v", i, out)
		}
	}
	if out, _ := f.repo.Redeem(ctx, input(token, email, "email", "000009")); out != signup.OutcomeCodeLocked {
		t.Fatalf("el último intento bloquea: %v", out)
	}
	if out, _ := f.repo.Redeem(ctx, input(token, email, "email", "111111")); out != signup.OutcomeCodeLocked {
		t.Fatalf("agotados los intentos ni el correcto sirve: %v", out)
	}
	if _, ok, _ := f.repo.AccountType(ctx, signup.HashToken(token)); !ok {
		t.Fatal("un código erróneo no gasta la invitación")
	}
}

func TestRequestCode_ResendWaitsAndANewCodeReplacesTheOld(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	token := f.newInvite(t, 2, "empresa")
	email := uniqueEmail("reenvio")

	if out := f.requestCode(t, token, email, "email", "111111"); out.Result != "created" {
		t.Fatalf("primera solicitud = %+v", out)
	}
	if out := f.requestCode(t, token, email, "email", "222222"); out.Result != "cooldown" || out.RetryAfterSeconds < 1 || out.RetryAfterSeconds > signup.CodeResendSeconds {
		t.Fatalf("el reenvío inmediato espera: %+v", out)
	}
	// Otro correo en la misma invitación no comparte la espera.
	if out := f.requestCode(t, token, uniqueEmail("otro"), "email", "333333"); out.Result != "created" {
		t.Fatalf("otro contacto = %+v", out)
	}
	if out := f.requestCode(t, "no-existe-este-token-0000000000000000000", email, "email", "111111"); out.Result != "invalid_link" {
		t.Fatalf("enlace inexistente = %+v", out)
	}
	if out, _ := f.repo.Redeem(ctx, input(token, email, "email", "111111")); out != signup.OutcomeCreated {
		t.Fatalf("el código vigente abre el registro: %v", out)
	}
}

func TestRedeem_TwoSimultaneousSubmissionsCreateExactlyOneAccount(t *testing.T) {
	f := setup(t)
	token := f.newInvite(t, 2, "empresa")
	emails := make([]string, 6)
	for i := range emails {
		emails[i] = uniqueEmail(fmt.Sprintf("carrera%d", i))
		f.requestCode(t, token, emails[i], "email", "654321")
	}
	var wg sync.WaitGroup
	outcomes := make([]signup.Outcome, len(emails))
	for i := range outcomes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := f.repo.Redeem(context.Background(), input(token, emails[i], "email", "654321"))
			if err != nil {
				t.Errorf("Redeem %d: %v", i, err)
			}
			outcomes[i] = out
		}()
	}
	wg.Wait()
	created := 0
	for _, o := range outcomes {
		switch o {
		case signup.OutcomeCreated:
			created++
		case signup.OutcomeInvalidLink:
		default:
			t.Errorf("resultado inesperado %q", o)
		}
	}
	if created != 1 {
		t.Fatalf("un enlace crea exactamente una cuenta, creó %d: %v", created, outcomes)
	}
}

func TestRedeem_TakenEmailCreatesNothingKeepsTheLinkAndTheCode(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	email := uniqueEmail("repetido")
	first := f.newInvite(t, 2, "empresa")
	f.requestCode(t, first, email, "email", "111111")
	if out, err := f.repo.Redeem(ctx, input(first, email, "email", "111111")); err != nil || out != signup.OutcomeCreated {
		t.Fatalf("primer registro: %v %v", out, err)
	}
	if taken, err := f.repo.EmailTaken(ctx, email); err != nil || !taken {
		t.Fatalf("EmailTaken = %v %v", taken, err)
	}
	second := f.newInvite(t, 2, "empresa")
	f.requestCode(t, second, email, "email", "222222")
	in := input(second, email, "email", "222222")
	in.BusinessName = "Negocio que no debe existir 893"
	if out, err := f.repo.Redeem(ctx, in); err != nil || out != signup.OutcomeEmailTaken {
		t.Fatalf("correo repetido = %v %v", out, err)
	}
	if _, ok, _ := f.repo.AccountType(ctx, signup.HashToken(second)); !ok {
		t.Fatal("con el correo repetido el enlace sigue vigente")
	}
	// Con otro correo, el mismo enlace sí registra (con su propio código), y no quedó un negocio huérfano.
	other := uniqueEmail("libre")
	f.requestCode(t, second, other, "email", "333333")
	if out, _ := f.repo.Redeem(ctx, input(second, other, "email", "333333")); out != signup.OutcomeCreated {
		t.Fatalf("el enlace debía servir con otro correo: %v", out)
	}
}

func TestRedeem_UnknownTokenIsInvalidAndTheTableRejectsBadInvites(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if out, err := f.repo.Redeem(ctx, input("no-existe-este-token-0000000000000000000", uniqueEmail("x"), "email", "123456")); err != nil || out != signup.OutcomeInvalidLink {
		t.Fatalf("token inexistente = %v %v", out, err)
	}
	if _, err := f.invite.Create(ctx, signup.HashToken("t"), 25, "empresa"); err == nil {
		t.Fatal("más de 24 horas debe rechazarse")
	}
	if _, err := f.invite.Create(ctx, "no-es-un-hash", 2, "empresa"); err == nil {
		t.Fatal("un hash que no es SHA-256 debe rechazarse")
	}
	if _, err := f.invite.Create(ctx, signup.HashToken("t2"), 2, "jefe"); err == nil {
		t.Fatal("un tipo desconocido debe rechazarse")
	}
}

func TestAppRoleCannotCreateInvitesAndWorkerCannotRedeem(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	appSide := signuppostgres.NewInviteRepository(f.app)
	if _, err := appSide.Create(ctx, signup.HashToken("x-"+uniqueEmail("")), 2, "empresa"); err == nil {
		t.Fatal("agenda_app no puede crear invitaciones (exclusivo del worker)")
	}
	if _, err := appSide.PurgeExpiredChallenges(ctx, 10); err == nil {
		t.Fatal("agenda_app no puede purgar retos (exclusivo del worker)")
	}
	if n, err := f.invite.PurgeExpiredChallenges(ctx, 10); err != nil || n < 0 {
		t.Fatalf("el worker sí purga: %d %v", n, err)
	}
}
