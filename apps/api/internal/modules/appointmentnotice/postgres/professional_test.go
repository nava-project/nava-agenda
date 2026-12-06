package postgres_test

import (
	"context"
	"testing"
	"time"

	"nava-agenda/internal/modules/appointmentnotice"
	noticepostgres "nava-agenda/internal/modules/appointmentnotice/postgres"
	"nava-agenda/internal/platform/database"
)

// Pruebas de la cola de avisos al profesional (DEC-198) contra PostgreSQL real y dos
// negocios: qué se encola y qué no (sin correo, apagado, otro negocio), el aviso previo
// con su anticipación, su regeneración al cambiar las preferencias y el ciclo del worker.

// proFixture es un profesional propio (no el compartido) con un turno futuro.
type proFixture struct {
	shop           database.BusinessID
	professionalID string
	appointmentID  string
}

func newProFixture(t *testing.T, db *database.DB, shop database.BusinessID, email string) proFixture {
	t.Helper()
	f := sharedFixture(t, db, shop)
	var professionalID string
	if err := db.InTenantTx(context.Background(), shop, func(ctx context.Context, q database.Queries) error {
		var emailArg *string
		if email != "" {
			emailArg = &email
		}
		return q.QueryRow(ctx,
			`INSERT INTO professional (business_id, full_name, notice_email) VALUES ($1, $2, $3) RETURNING id::text`,
			string(shop), "Profesional aviso "+hex8(t), emailArg).Scan(&professionalID)
	}); err != nil {
		t.Fatalf("newProFixture: %v", err)
	}
	id, _, err := insertSeedAppointment(t, db, shop, professionalID, f.serviceID, true)
	if err != nil {
		t.Fatalf("newProFixture appointment: %v", err)
	}
	return proFixture{shop: shop, professionalID: professionalID, appointmentID: id}
}

func (f proFixture) setting(t *testing.T, db *database.DB, set string, args ...any) {
	t.Helper()
	err := db.InTenantTx(context.Background(), f.shop, func(ctx context.Context, q database.Queries) error {
		if _, err := q.Exec(ctx,
			`INSERT INTO professional_notice_setting (business_id, professional_id) VALUES ($1, $2)
			 ON CONFLICT (professional_id) DO NOTHING`, string(f.shop), f.professionalID); err != nil {
			return err
		}
		_, err := q.Exec(ctx, `UPDATE professional_notice_setting SET `+set+` WHERE professional_id = $1`,
			append([]any{f.professionalID}, args...)...)
		return err
	})
	if err != nil {
		t.Fatalf("setting: %v", err)
	}
}

func (f proFixture) event(t *testing.T, db *database.DB, kind string) {
	t.Helper()
	err := db.InTenantTx(context.Background(), f.shop, func(ctx context.Context, q database.Queries) error {
		return noticepostgres.NewEnqueuer().ProfessionalEventRequired(ctx, q, string(f.shop), f.appointmentID, kind)
	})
	if err != nil {
		t.Fatalf("event: %v", err)
	}
}

func (f proFixture) settingsChanged(t *testing.T, db *database.DB) {
	t.Helper()
	err := db.InTenantTx(context.Background(), f.shop, func(ctx context.Context, q database.Queries) error {
		return noticepostgres.NewEnqueuer().ProfessionalNoticeSettingsChanged(ctx, q, string(f.shop), f.professionalID)
	})
	if err != nil {
		t.Fatalf("settingsChanged: %v", err)
	}
}

func (f proFixture) pending(t *testing.T, db *database.DB, kind string) (runAt time.Time, n int) {
	t.Helper()
	err := db.InTenantTx(context.Background(), f.shop, func(ctx context.Context, q database.Queries) error {
		return q.QueryRow(ctx,
			`SELECT coalesce(max(run_at), 'epoch'), count(*) FROM professional_notice
			  WHERE business_id = $1 AND appointment_id = $2 AND kind = $3 AND status = 'pending'`,
			string(f.shop), f.appointmentID, kind).Scan(&runAt, &n)
	})
	if err != nil {
		t.Fatal(err)
	}
	return runAt, n
}

func TestProfessionalEvent_OnlyWithEmailAndWhenEnabled(t *testing.T) {
	app := appDB(t)

	noEmail := newProFixture(t, app, shopA, "")
	noEmail.event(t, app, "new")
	if _, n := noEmail.pending(t, app, "new"); n != 0 {
		t.Fatal("sin correo de avisos no se encola nada")
	}

	f := newProFixture(t, app, shopA, "avisos."+hex8(t)+"@ejemplo.test")
	f.event(t, app, "new")
	if _, n := f.pending(t, app, "new"); n != 1 {
		t.Fatal("con correo y la preferencia de fábrica (activa) se encola")
	}
	f.event(t, app, "new") // repetir no duplica (RN-REC-01)
	if _, n := f.pending(t, app, "new"); n != 1 {
		t.Fatal("un aviso pendiente por clase y turno")
	}

	f.setting(t, app, `notify_cancelled = false`)
	f.event(t, app, "cancelled")
	if _, n := f.pending(t, app, "cancelled"); n != 0 {
		t.Fatal("con ese aviso apagado no se encola")
	}
	f.event(t, app, "rescheduled")
	if _, n := f.pending(t, app, "rescheduled"); n != 1 {
		t.Fatal("los demás avisos de evento siguen activos")
	}
	f.event(t, app, "reminder")
	if _, n := f.pending(t, app, "reminder"); n != 0 {
		t.Fatal("el aviso previo no es un evento: solo lo programa el recordatorio")
	}
}

func TestProfessionalEvent_TenantIsolation(t *testing.T) {
	app := appDB(t)
	a := newProFixture(t, app, shopA, "a."+hex8(t)+"@ejemplo.test")
	// Desde el negocio B no se puede encolar un aviso del turno del negocio A.
	err := app.InTenantTx(context.Background(), shopB, func(ctx context.Context, q database.Queries) error {
		return noticepostgres.NewEnqueuer().ProfessionalEventRequired(ctx, q, string(shopB), a.appointmentID, "new")
	})
	if err != nil {
		t.Fatalf("ProfessionalEventRequired: %v", err)
	}
	if _, n := a.pending(t, app, "new"); n != 0 {
		t.Fatal("el negocio B no ve ni encola turnos del A")
	}
}

func TestProfessionalReminder_LeadAndRegeneration(t *testing.T) {
	app := appDB(t)
	f := newProFixture(t, app, shopA, "avisos."+hex8(t)+"@ejemplo.test")
	start := startsAt(t, app, shopA, f.appointmentID)

	enqueueReminder(t, app, shopA, f.appointmentID)
	runAt, n := f.pending(t, app, "reminder")
	if n != 1 || !runAt.Equal(start.Add(-30*time.Minute)) {
		t.Fatalf("por defecto sale 30 min antes: n=%d runAt=%v start=%v", n, runAt, start)
	}

	// Cambiar la anticipación mueve el pendiente; no lo duplica.
	f.setting(t, app, `lead_minutes = 120`)
	f.settingsChanged(t, app)
	runAt, n = f.pending(t, app, "reminder")
	if n != 1 || !runAt.Equal(start.Add(-120*time.Minute)) {
		t.Fatalf("la nueva anticipación se aplica: n=%d runAt=%v", n, runAt)
	}

	// Un turno que cambia de hora regenera el MISMO recordatorio con el instante nuevo.
	newStart := start.Add(26 * time.Hour)
	setStart(t, app, shopA, f.appointmentID, newStart, "confirmed")
	enqueueReminder(t, app, shopA, f.appointmentID)
	runAt, n = f.pending(t, app, "reminder")
	if n != 1 || !runAt.Equal(newStart.Add(-120*time.Minute)) {
		t.Fatalf("reprogramar regenera el recordatorio: n=%d runAt=%v", n, runAt)
	}

	// Un turno ya cancelado no se programa.
	other := newProFixture(t, app, shopA, "otro."+hex8(t)+"@ejemplo.test")
	setStart(t, app, shopA, other.appointmentID, time.Time{}, "cancelled_by_customer")
	enqueueReminder(t, app, shopA, other.appointmentID)
	if _, n := other.pending(t, app, "reminder"); n != 0 {
		t.Fatal("un turno no confirmado no se recuerda")
	}
}

func TestProfessionalReminder_BackfillWhenEmailIsAddedAndSkipsWhenDisabled(t *testing.T) {
	app := appDB(t)
	f := newProFixture(t, app, shopA, "") // turno creado ANTES de tener correo de avisos
	enqueueReminder(t, app, shopA, f.appointmentID)
	if _, n := f.pending(t, app, "reminder"); n != 0 {
		t.Fatal("sin correo no hay aviso previo")
	}
	if err := app.InTenantTx(context.Background(), shopA, func(ctx context.Context, q database.Queries) error {
		_, err := q.Exec(ctx, `UPDATE professional SET notice_email = $3 WHERE business_id = $1 AND id = $2`,
			string(shopA), f.professionalID, "nuevo."+hex8(t)+"@ejemplo.test")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.settingsChanged(t, app)
	if _, n := f.pending(t, app, "reminder"); n != 1 {
		t.Fatal("al poner el correo, los turnos futuros reciben su aviso previo")
	}
}

// El ciclo del worker con la cola real: reclamo → contexto con el estado vigente → cierre.
func TestProfessionalWorker_ClaimContextFinish(t *testing.T) {
	app, wdb := appDB(t), workerDB(t)
	email := "worker." + hex8(t) + "@ejemplo.test"
	f := newProFixture(t, app, shopA, email)
	if err := app.InTenantTx(context.Background(), shopA, func(ctx context.Context, q database.Queries) error {
		if _, err := q.Exec(ctx,
			`INSERT INTO professional_notice_template (business_id, kind, subject, body)
			 VALUES ($1, 'new', 'Reserva de {cliente}', '{cliente} a las {hora}')
			 ON CONFLICT (business_id, kind) DO UPDATE SET subject = EXCLUDED.subject, body = EXCLUDED.body`, string(shopA)); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.event(t, app, "new")

	repo := noticepostgres.NewProfessionalWorkerRepository(wdb)
	now := time.Now().UTC().Add(time.Minute)
	var mine appointmentnotice.ProfessionalNotice
	var ctxFound appointmentnotice.ProfessionalContext
	for {
		notices, err := repo.Claim(context.Background(), 50, 120, 5, now)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		if len(notices) == 0 {
			break
		}
		for _, n := range notices {
			c, found, err := repo.Context(context.Background(), n.ID, n.ClaimToken)
			if err != nil || !found {
				t.Fatalf("Context: found=%v err=%v", found, err)
			}
			if c.RecipientEmail == email && c.Kind == "new" {
				mine, ctxFound = n, c
				continue
			}
			// Los avisos ajenos (de otras pruebas) se cierran para no estorbar.
			_, _ = repo.Finish(context.Background(), appointmentnotice.ProfessionalFinishInput{
				NoticeID: n.ID, ClaimToken: n.ClaimToken, Outcome: appointmentnotice.OutcomeSkipped, Code: "past", MaxAttempts: 5, Now: now})
		}
	}
	if mine.ID == "" {
		t.Fatal("el aviso del profesional debía reclamarse")
	}
	if ctxFound.AppointmentStatus != "confirmed" || !ctxFound.Enabled || ctxFound.AttendeeName != "Ana Pérez" ||
		ctxFound.TemplateSubject != "Reserva de {cliente}" || ctxFound.LeadMinutes != 30 || ctxFound.BusinessName == "" {
		t.Fatalf("contexto = %+v", ctxFound)
	}
	// Un token ajeno no lee ni cierra.
	if _, found, _ := repo.Context(context.Background(), mine.ID, "00000000-0000-4000-8000-000000000000"); found {
		t.Fatal("un token ajeno no debe leer el contexto")
	}
	ok, err := repo.Finish(context.Background(), appointmentnotice.ProfessionalFinishInput{
		NoticeID: mine.ID, ClaimToken: mine.ClaimToken, Outcome: appointmentnotice.OutcomeSent, MaxAttempts: 5, Now: now})
	if err != nil || !ok {
		t.Fatalf("Finish: ok=%v err=%v", ok, err)
	}
	var attempts []string
	if err := app.InTenantTx(context.Background(), shopA, func(ctx context.Context, q database.Queries) error {
		rows, err := q.Query(ctx, `SELECT channel || ':' || outcome FROM professional_notice_attempt WHERE notice_id = $1`, mine.ID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				return err
			}
			attempts = append(attempts, s)
		}
		return rows.Err()
	}); err != nil || len(attempts) != 1 || attempts[0] != "email:sent" {
		t.Fatalf("evidencia = %v err=%v", attempts, err)
	}
}

// --- WhatsApp como segundo canal (DEC-200) ---

func (f proFixture) setPhone(t *testing.T, db *database.DB, phone string) {
	t.Helper()
	err := db.InTenantTx(context.Background(), f.shop, func(ctx context.Context, q database.Queries) error {
		_, err := q.Exec(ctx, `UPDATE professional SET notice_phone = NULLIF($3, '') WHERE business_id = $1 AND id = $2`,
			string(f.shop), f.professionalID, phone)
		return err
	})
	if err != nil {
		t.Fatalf("setPhone: %v", err)
	}
}

// El encolado exige el contacto del canal elegido: correo, teléfono o alguno de los dos.
func TestProfessionalEvent_RequiresTheContactOfTheChosenChannel(t *testing.T) {
	app := appDB(t)
	cases := []struct {
		name, channel, email, phone string
		want                        int
	}{
		{"correo con correo", "email", "a@ejemplo.test", "", 1},
		{"correo solo con teléfono", "email", "", "+573001112233", 0},
		{"WhatsApp con teléfono", "whatsapp", "", "+573001112233", 1},
		{"WhatsApp solo con correo", "whatsapp", "b@ejemplo.test", "", 0},
		{"ambos con solo teléfono", "both", "", "+573001112233", 1},
		{"ambos con solo correo", "both", "c@ejemplo.test", "", 1},
		{"ambos sin nada", "both", "", "", 0},
	}
	for _, shop := range []database.BusinessID{shopA, shopB} {
		for _, tc := range cases {
			t.Run(string(shop)[:4]+" "+tc.name, func(t *testing.T) {
				email := tc.email
				if email != "" {
					email = hex8(t) + "." + email
				}
				f := newProFixture(t, app, shop, email)
				f.setPhone(t, app, tc.phone)
				f.setting(t, app, `channel = $2`, tc.channel)
				f.event(t, app, "new")
				if _, n := f.pending(t, app, "new"); n != tc.want {
					t.Fatalf("encolados = %d, quería %d", n, tc.want)
				}
			})
		}
	}
}

// Delivery y ChannelSent corren por las funciones del worker y exigen el token vigente.
func TestProfessionalWorker_DeliveryAndChannelSent(t *testing.T) {
	app, wdb := appDB(t), workerDB(t)
	f := newProFixture(t, app, shopA, "")
	f.setPhone(t, app, "+573001112233")
	f.setting(t, app, `channel = 'whatsapp'`)
	f.event(t, app, "new")

	repo := noticepostgres.NewProfessionalWorkerRepository(wdb)
	now := time.Now().UTC().Add(time.Minute)
	var mine appointmentnotice.ProfessionalNotice
	for {
		notices, err := repo.Claim(context.Background(), 50, 120, 5, now)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		if len(notices) == 0 {
			break
		}
		for _, n := range notices {
			dl, found, err := repo.Delivery(context.Background(), n.ID, n.ClaimToken)
			if err != nil || !found {
				t.Fatalf("Delivery: found=%v err=%v", found, err)
			}
			if dl.Channel == "whatsapp" && dl.RecipientPhone == "+573001112233" {
				mine = n
				continue
			}
			_, _ = repo.Finish(context.Background(), appointmentnotice.ProfessionalFinishInput{
				NoticeID: n.ID, ClaimToken: n.ClaimToken, Outcome: appointmentnotice.OutcomeSkipped, Code: "past", MaxAttempts: 5, Now: now})
		}
	}
	if mine.ID == "" {
		t.Fatal("el aviso por WhatsApp debía reclamarse con su teléfono")
	}
	const foreignToken = "00000000-0000-4000-8000-000000000000"
	if _, found, _ := repo.Delivery(context.Background(), mine.ID, foreignToken); found {
		t.Fatal("un token ajeno no debe leer la entrega ni el teléfono")
	}
	if err := repo.ChannelSent(context.Background(), mine.ID, foreignToken, "whatsapp"); err != nil {
		t.Fatalf("un token ajeno no marca nada, pero tampoco falla: %v", err)
	}
	if dl, _, _ := repo.Delivery(context.Background(), mine.ID, mine.ClaimToken); dl.WhatsAppSent || dl.EmailSent {
		t.Fatalf("nada debía constar como enviado: %+v", dl)
	}
	if err := repo.ChannelSent(context.Background(), mine.ID, mine.ClaimToken, "whatsapp"); err != nil {
		t.Fatalf("ChannelSent: %v", err)
	}
	if dl, _, _ := repo.Delivery(context.Background(), mine.ID, mine.ClaimToken); !dl.WhatsAppSent || dl.EmailSent {
		t.Fatalf("debía constar solo el WhatsApp: %+v", dl)
	}
	if err := repo.ChannelSent(context.Background(), mine.ID, mine.ClaimToken, "sms"); err == nil {
		t.Fatal("un canal desconocido debe rechazarse")
	}
	if ok, err := repo.Finish(context.Background(), appointmentnotice.ProfessionalFinishInput{
		NoticeID: mine.ID, ClaimToken: mine.ClaimToken, Outcome: appointmentnotice.OutcomeSent, MaxAttempts: 5, Now: now}); err != nil || !ok {
		t.Fatalf("Finish: ok=%v err=%v", ok, err)
	}
}

// El resumen diario trae el inicio y el FIN de cada turno (#896): con ellos el worker arma el
// rango «entre las {{5}}» de la plantilla de WhatsApp. Un token ajeno no lee nada.
func TestProfessionalWorker_DigestItemsCarryStartAndEnd(t *testing.T) {
	app, wdb := appDB(t), workerDB(t)
	email := "resumen." + hex8(t) + "@ejemplo.test"
	f := newProFixture(t, app, shopA, email)

	var startsAt, endsAt time.Time
	var tz string
	if err := app.InTenantTx(context.Background(), shopA, func(ctx context.Context, q database.Queries) error {
		return q.QueryRow(ctx,
			`SELECT a.starts_at, a.ends_at, b.timezone FROM appointment a JOIN business b ON b.id = a.business_id
			  WHERE a.id = $1`, f.appointmentID).Scan(&startsAt, &endsAt, &tz)
	}); err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		t.Fatal(err)
	}
	// Las 8:00 del día local del turno: dentro de la ventana en que el reclamo programa el resumen.
	y, m, d := startsAt.In(loc).Date()
	now := time.Date(y, m, d, 8, 0, 0, 0, loc).UTC()

	repo := noticepostgres.NewProfessionalWorkerRepository(wdb)
	var mine appointmentnotice.ProfessionalNotice
	for {
		notices, err := repo.Claim(context.Background(), 50, 120, 5, now)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		if len(notices) == 0 {
			break
		}
		for _, n := range notices {
			c, found, err := repo.Context(context.Background(), n.ID, n.ClaimToken)
			if err == nil && found && c.RecipientEmail == email && c.Kind == "digest" {
				mine = n
				continue
			}
			_, _ = repo.Finish(context.Background(), appointmentnotice.ProfessionalFinishInput{
				NoticeID: n.ID, ClaimToken: n.ClaimToken, Outcome: appointmentnotice.OutcomeSkipped, Code: "past", MaxAttempts: 5, Now: now})
		}
	}
	if mine.ID == "" {
		t.Fatal("el resumen del profesional debía reclamarse")
	}

	items, err := repo.DigestItems(context.Background(), mine.ID, mine.ClaimToken)
	if err != nil {
		t.Fatalf("DigestItems: %v", err)
	}
	if len(items) != 1 || !items[0].StartsAt.Equal(startsAt) || !items[0].EndsAt.Equal(endsAt) ||
		endsAt.Sub(startsAt) != 40*time.Minute || items[0].ServiceName != "Corte clásico" {
		t.Fatalf("items = %+v, quería un turno de %v a %v", items, startsAt, endsAt)
	}
	if other, err := repo.DigestItems(context.Background(), mine.ID, "00000000-0000-4000-8000-000000000000"); err != nil || len(other) != 0 {
		t.Fatalf("un token ajeno no debe leer el resumen: %v err=%v", other, err)
	}
	_, _ = repo.Finish(context.Background(), appointmentnotice.ProfessionalFinishInput{
		NoticeID: mine.ID, ClaimToken: mine.ClaimToken, Outcome: appointmentnotice.OutcomeSkipped, Code: "past", MaxAttempts: 5, Now: now})
}
