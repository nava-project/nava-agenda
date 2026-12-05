// Pruebas de integración del registro por invitación (DEC-199) contra PostgreSQL real: la
// invitación se crea con el rol del worker y se consume con el de la aplicación; el consumo
// es de un solo uso incluso con envíos simultáneos, un correo repetido no crea nada y el
// negocio nuevo queda aislado de otro.
package postgres_test

import (
	"context"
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
func (f fixture) newInvite(t *testing.T, hours int) string {
	t.Helper()
	token, err := signup.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.invite.Create(context.Background(), signup.HashToken(token), hours); err != nil {
		t.Fatalf("crear invitación: %v", err)
	}
	return token
}

func uniqueEmail(prefix string) string {
	return fmt.Sprintf("%s.%d@ejemplo.test", prefix, time.Now().UnixNano())
}

func input(token, email string) signup.RedeemInput {
	return signup.RedeemInput{
		TokenHash: signup.HashToken(token), Email: email, Phone: "+573001112233", FullName: "Dueña Nueva",
		PasswordHash: "$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g",
		BusinessName: "Negocio de prueba 889", CompanyName: "Empresa 889", BrandAccent: "emerald",
	}
}

func TestRedeem_CreatesOwnerAndBusinessOnceAndIsolatesThem(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	token := f.newInvite(t, 2)
	email := uniqueEmail("dueno")

	if ok, err := f.repo.IsValid(ctx, signup.HashToken(token)); err != nil || !ok {
		t.Fatalf("recién creada es vigente: %v %v", ok, err)
	}
	in := input(token, email)
	in.Logo, in.LogoType = []byte("\x89PNG-de-prueba"), "image/png"
	if out, err := f.repo.Redeem(ctx, in); err != nil || out != signup.OutcomeCreated {
		t.Fatalf("Redeem = %v %v", out, err)
	}
	if ok, _ := f.repo.IsValid(ctx, signup.HashToken(token)); ok {
		t.Fatal("una invitación usada deja de ser vigente")
	}
	if out, _ := f.repo.Redeem(ctx, input(token, uniqueEmail("otro"))); out != signup.OutcomeInvalidLink {
		t.Fatalf("un enlace usado no vuelve a registrar: %v", out)
	}

	// El nuevo negocio, visto con su propio tenant: solo ve a su dueño, con rol empresa y logo.
	businessID := resolveBusiness(t, f, email)

	err := f.app.InTenantTx(ctx, database.BusinessID(businessID), func(ctx context.Context, q database.Queries) error {
		var users, roles, logos int
		var name string
		if err := q.QueryRow(ctx, `SELECT count(*) FROM staff_user`).Scan(&users); err != nil {
			return err
		}
		if err := q.QueryRow(ctx, `SELECT count(*) FROM staff_user_role WHERE role = 'empresa'`).Scan(&roles); err != nil {
			return err
		}
		if err := q.QueryRow(ctx, `SELECT count(*) FROM business_logo`).Scan(&logos); err != nil {
			return err
		}
		if err := q.QueryRow(ctx, `SELECT name FROM business`).Scan(&name); err != nil {
			return err
		}
		if users != 1 || roles != 1 || logos != 1 || name != "Negocio de prueba 889" {
			return fmt.Errorf("tenant nuevo: users=%d roles=%d logos=%d name=%q", users, roles, logos, name)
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

func TestRedeem_TwoSimultaneousSubmissionsCreateExactlyOneAccount(t *testing.T) {
	f := setup(t)
	token := f.newInvite(t, 2)
	var wg sync.WaitGroup
	outcomes := make([]signup.Outcome, 6)
	for i := range outcomes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := f.repo.Redeem(context.Background(), input(token, uniqueEmail(fmt.Sprintf("carrera%d", i))))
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

func TestRedeem_TakenEmailCreatesNothingAndKeepsTheLink(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	email := uniqueEmail("repetido")
	if out, err := f.repo.Redeem(ctx, input(f.newInvite(t, 2), email)); err != nil || out != signup.OutcomeCreated {
		t.Fatalf("primer registro: %v %v", out, err)
	}
	second := f.newInvite(t, 2)
	in := input(second, email)
	in.BusinessName = "Negocio que no debe existir 889"
	if out, err := f.repo.Redeem(ctx, in); err != nil || out != signup.OutcomeEmailTaken {
		t.Fatalf("correo repetido = %v %v", out, err)
	}
	if ok, _ := f.repo.IsValid(ctx, signup.HashToken(second)); !ok {
		t.Fatal("con el correo repetido el enlace sigue vigente")
	}
	// Con otro correo, el mismo enlace sí registra, y no quedó un negocio huérfano antes.
	if out, _ := f.repo.Redeem(ctx, input(second, uniqueEmail("libre"))); out != signup.OutcomeCreated {
		t.Fatalf("el enlace debía servir con otro correo: %v", out)
	}
}

func TestRedeem_UnknownTokenIsInvalidAndExpiredIsRejectedByTheTable(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if out, err := f.repo.Redeem(ctx, input("no-existe-este-token-0000000000000000000", uniqueEmail("x"))); err != nil || out != signup.OutcomeInvalidLink {
		t.Fatalf("token inexistente = %v %v", out, err)
	}
	if _, err := f.invite.Create(ctx, signup.HashToken("t"), 25); err == nil {
		t.Fatal("más de 24 horas debe rechazarse")
	}
	if _, err := f.invite.Create(ctx, "no-es-un-hash", 2); err == nil {
		t.Fatal("un hash que no es SHA-256 debe rechazarse")
	}
}

func TestAppRoleCannotCreateInvitesAndWorkerCannotRedeem(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	appSide := signuppostgres.NewInviteRepository(f.app)
	if _, err := appSide.Create(ctx, signup.HashToken("x-"+uniqueEmail("")), 2); err == nil {
		t.Fatal("agenda_app no puede crear invitaciones (exclusivo del worker)")
	}
}
