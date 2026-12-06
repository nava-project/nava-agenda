// Command invite genera una invitación de registro (issue #889, DEC-199) e imprime su enlace
// de un solo uso y su vencimiento. No envía correo: quien lo corre entrega el enlace. Se
// conecta como agenda_worker (el único rol que puede crear invitaciones, DEC-040) y solo
// guarda el SHA-256 del token; el token en claro aparece únicamente en la salida estándar.
//
// Uso en producción (desde el directorio de despliegue):
//
//	docker compose exec worker with-secrets invite --horas 24
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"nava-agenda/internal/modules/signup"
	signuppostgres "nava-agenda/internal/modules/signup/postgres"
	"nava-agenda/internal/platform/config"
	"nava-agenda/internal/platform/database"
)

const maxHours = 24

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr *os.File) error {
	fs := flag.NewFlagSet("invite", flag.ContinueOnError)
	fs.SetOutput(stderr)
	hours := fs.Int("horas", maxHours, "horas de vigencia del enlace (1 a 24)")
	kind := fs.String("tipo", signup.AccountEmpresa, "tipo de cuenta que crea el enlace: empresa o independiente")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *hours < 1 || *hours > maxHours {
		return fmt.Errorf("--horas debe estar entre 1 y %d", maxHours)
	}

	if !signup.ValidAccountType(*kind) {
		return errors.New("--tipo debe ser empresa o independiente")
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	base := strings.TrimRight(cfg.PublicWebBaseURL, "/")
	if base == "" {
		return errors.New("falta APP_PUBLIC_WEB_BASE_URL: sin él no se puede armar el enlace")
	}

	// Igual que el worker: fuera de local/test la URL del worker es obligatoria.
	dsn := cfg.WorkerDatabaseURL
	if dsn == "" {
		dsn = cfg.DatabaseURL
	}
	db, err := database.NewDB(dsn, cfg)
	if err != nil {
		return errors.New("no se pudo conectar a la base de datos")
	}
	defer db.Close()

	token, err := signup.NewToken()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	expires, err := signuppostgres.NewInviteRepository(db).Create(ctx, signup.HashToken(token), *hours, *kind)
	if err != nil {
		return errors.New("no se pudo crear la invitación")
	}

	loc, lerr := time.LoadLocation("America/Bogota")
	if lerr != nil {
		loc = time.UTC
	}
	fmt.Fprintf(stdout, "Enlace: %s/registro/%s\n", base, token)
	fmt.Fprintf(stdout, "Tipo:   %s\n", *kind)
	fmt.Fprintf(stdout, "Vence:  %s (hora de Colombia)\n", expires.In(loc).Format("2006-01-02 15:04"))
	fmt.Fprintln(stdout, "Un solo uso. No se envió ningún correo: entrega el enlace a la persona.")
	return nil
}
