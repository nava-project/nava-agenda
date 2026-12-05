// Pruebas de integración de los avisos al profesional (DEC-198) contra PostgreSQL real y
// DOS negocios: preferencias por profesional con valores de fábrica, guardado con correo,
// regeneración de avisos previos en la misma transacción, plantillas propias y aislamiento.
package postgres_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"nava-agenda/internal/modules/shops"
	shopspostgres "nava-agenda/internal/modules/shops/postgres"
	"nava-agenda/internal/platform/database"
	"nava-agenda/internal/platform/noticetext"
)

type recordingNoticeHook struct {
	calls []string
	err   error
}

func (h *recordingNoticeHook) ProfessionalNoticeSettingsChanged(_ context.Context, _ database.Queries, businessID, professionalID string) error {
	h.calls = append(h.calls, businessID+"|"+professionalID)
	return h.err
}

func newNoticeProfessional(t *testing.T, db *database.DB, shopID string) string {
	t.Helper()
	var id string
	err := db.InTenantTx(context.Background(), database.BusinessID(shopID), func(ctx context.Context, q database.Queries) error {
		return q.QueryRow(ctx,
			`INSERT INTO professional (business_id, full_name) VALUES ($1, 'Profesional DEC-198') RETURNING id::text`, shopID).Scan(&id)
	})
	if err != nil {
		t.Fatalf("sembrar profesional: %v", err)
	}
	return id
}

func findNotice(items []shops.ProfessionalNoticeSetting, id string) (shops.ProfessionalNoticeSetting, bool) {
	for _, it := range items {
		if it.ProfessionalID == id {
			return it, true
		}
	}
	return shops.ProfessionalNoticeSetting{}, false
}

func TestProfessionalNotice_DefaultsThenUpsertRegeneratesAndIsolates(t *testing.T) {
	db := setupTestDB(t)
	hook := &recordingNoticeHook{}
	repo := shopspostgres.NewProfessionalNoticeRepository(db, hook)
	ctx := context.Background()
	idA := newNoticeProfessional(t, db, bookingPolicyShopUno)

	items, err := repo.List(ctx, bookingPolicyShopUno)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	got, ok := findNotice(items, idA)
	want := shops.DefaultProfessionalNoticeSetting(idA, "Profesional DEC-198")
	if !ok || got != want {
		t.Fatalf("sin fila guardada rigen los valores de fábrica: %+v, quiero %+v", got, want)
	}

	in := shops.ProfessionalNoticeInput{
		NoticeEmail: "jhonner@ejemplo.test", NotifyNew: true, NotifyCancelled: false, NotifyRescheduled: true,
		DigestEnabled: true, DigestTime: "08:30", LeadEnabled: true, LeadMinutes: 60,
	}
	saved, found, err := repo.Upsert(ctx, bookingPolicyShopUno, idA, in)
	if err != nil || !found {
		t.Fatalf("Upsert: found=%v err=%v", found, err)
	}
	if saved.NoticeEmail != "jhonner@ejemplo.test" || saved.NotifyCancelled || saved.DigestTime != "08:30" || saved.LeadMinutes != 60 {
		t.Fatalf("lo guardado se relee igual: %+v", saved)
	}
	if len(hook.calls) != 1 || hook.calls[0] != bookingPolicyShopUno+"|"+idA {
		t.Fatalf("guardar regenera los avisos previos una vez: %v", hook.calls)
	}

	// Vaciar el correo con todo apagado lo borra (NULL) y vuelve a «sin avisos».
	off := shops.ProfessionalNoticeInput{DigestTime: "07:00", LeadMinutes: 30}
	cleared, _, err := repo.Upsert(ctx, bookingPolicyShopUno, idA, off)
	if err != nil || cleared.NoticeEmail != "" || cleared.NotifyNew || cleared.DigestEnabled || cleared.LeadEnabled {
		t.Fatalf("todo apagado y sin correo: %+v err=%v", cleared, err)
	}

	// El otro negocio no ve a este profesional ni puede escribirle.
	other, err := repo.List(ctx, bookingPolicyShopDos)
	if err != nil {
		t.Fatalf("List otro negocio: %v", err)
	}
	if _, leaked := findNotice(other, idA); leaked {
		t.Fatal("el negocio B no debe ver a los profesionales del A")
	}
	if _, found, err := repo.Upsert(ctx, bookingPolicyShopDos, idA, in); err != nil || found {
		t.Fatalf("escribir al profesional de otro negocio no encuentra nada: found=%v err=%v", found, err)
	}
	after, _ := repo.List(ctx, bookingPolicyShopUno)
	if still, _ := findNotice(after, idA); still.NoticeEmail != "" {
		t.Fatal("el intento del negocio B no escribió nada")
	}
}

func TestProfessionalNotice_HookFailureRollsBackTheSave(t *testing.T) {
	db := setupTestDB(t)
	repo := shopspostgres.NewProfessionalNoticeRepository(db, &recordingNoticeHook{err: errors.New("cola caída")})
	id := newNoticeProfessional(t, db, bookingPolicyShopUno)
	in := shops.ProfessionalNoticeInput{NoticeEmail: "x@ejemplo.test", NotifyNew: true, DigestTime: "07:00", LeadMinutes: 30}
	if _, _, err := repo.Upsert(context.Background(), bookingPolicyShopUno, id, in); err == nil {
		t.Fatal("si no se pueden regenerar los avisos, el guardado se revierte")
	}
	items, _ := shopspostgres.NewProfessionalNoticeRepository(db, nil).List(context.Background(), bookingPolicyShopUno)
	if got, _ := findNotice(items, id); got.NoticeEmail != "" {
		t.Fatalf("el correo no debe quedar guardado: %+v", got)
	}
}

func TestProfessionalNoticeTemplates_UpsertResetAndIsolation(t *testing.T) {
	db := setupTestDB(t)
	repo := shopspostgres.NewProfessionalNoticeRepository(db, nil)
	ctx := context.Background()
	t.Cleanup(func() { _ = repo.DeleteTemplate(ctx, bookingPolicyShopUno, noticetext.KindNew) })

	if err := repo.UpsertTemplate(ctx, bookingPolicyShopUno, noticetext.KindNew,
		noticetext.Template{Subject: "Reserva de {cliente}", Body: "{cliente} a las {hora}"}); err != nil {
		t.Fatalf("UpsertTemplate: %v", err)
	}
	own, err := repo.ListTemplates(ctx, bookingPolicyShopUno)
	if err != nil || own[noticetext.KindNew].Subject != "Reserva de {cliente}" {
		t.Fatalf("ListTemplates: %+v err=%v", own, err)
	}
	if theirs, _ := repo.ListTemplates(ctx, bookingPolicyShopDos); len(theirs[noticetext.KindNew].Subject) != 0 {
		t.Fatal("el negocio B no ve las plantillas del A")
	}
	if err := repo.DeleteTemplate(ctx, bookingPolicyShopUno, noticetext.KindNew); err != nil {
		t.Fatalf("DeleteTemplate: %v", err)
	}
	if again, _ := repo.ListTemplates(ctx, bookingPolicyShopUno); strings.TrimSpace(again[noticetext.KindNew].Subject) != "" {
		t.Fatal("restaurar borra el texto propio")
	}
	if err := repo.DeleteTemplate(ctx, bookingPolicyShopUno, noticetext.KindNew); err != nil {
		t.Fatalf("restaurar es idempotente: %v", err)
	}
}

// DEC-200: el teléfono y el canal se guardan, se releen, se aíslan por negocio y, con WhatsApp
// no disponible, el guardado no los toca.
func TestProfessionalNotice_PhoneAndChannelSaveReloadIsolateAndLeave(t *testing.T) {
	db := setupTestDB(t)
	repo := shopspostgres.NewProfessionalNoticeRepository(db, nil)
	ctx := context.Background()
	id := newNoticeProfessional(t, db, bookingPolicyShopUno)

	in := shops.ProfessionalNoticeInput{
		NoticeEmail: "a@ejemplo.test", NoticePhone: "+573001112233", Channel: shops.NoticeChannelBoth,
		NotifyNew: true, DigestTime: "07:00", LeadMinutes: 30,
	}
	saved, found, err := repo.Upsert(ctx, bookingPolicyShopUno, id, in)
	if err != nil || !found || saved.NoticePhone != "+573001112233" || saved.Channel != "both" {
		t.Fatalf("lo guardado se relee igual: %+v found=%v err=%v", saved, found, err)
	}

	// Sin WhatsApp disponible el guardado conserva teléfono y canal, aunque el cuerpo diga otra cosa.
	in.LeaveWhatsApp, in.Channel, in.NoticePhone, in.NotifyNew = true, shops.NoticeChannelEmail, "", false
	saved, _, err = repo.Upsert(ctx, bookingPolicyShopUno, id, in)
	if err != nil || saved.NoticePhone != "+573001112233" || saved.Channel != "both" || saved.NotifyNew {
		t.Fatalf("el teléfono y el canal no se tocan, lo demás sí: %+v err=%v", saved, err)
	}

	// Vaciar el teléfono lo borra (NULL).
	in.LeaveWhatsApp = false
	saved, _, err = repo.Upsert(ctx, bookingPolicyShopUno, id, in)
	if err != nil || saved.NoticePhone != "" || saved.Channel != "email" {
		t.Fatalf("vaciar el teléfono: %+v err=%v", saved, err)
	}

	// El otro negocio no ve ni cambia el teléfono de este profesional.
	in.NoticePhone, in.Channel = "+573004445566", shops.NoticeChannelWhatsApp
	if _, found, err := repo.Upsert(ctx, bookingPolicyShopDos, id, in); err != nil || found {
		t.Fatalf("escribir al profesional de otro negocio no encuentra nada: found=%v err=%v", found, err)
	}
	items, _ := repo.List(ctx, bookingPolicyShopUno)
	if got, _ := findNotice(items, id); got.NoticePhone != "" || got.Channel != "email" {
		t.Fatalf("el intento del negocio B no escribió nada: %+v", got)
	}
}
