package shops_test

import (
	"context"
	"strings"
	"testing"

	"nava-agenda/internal/modules/shops"
	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/noticetext"
)

const noticeProfessionalID = "d1980000-0000-4000-8000-000000000001"

type fakeNoticeRepo struct {
	upserts   []shops.ProfessionalNoticeInput
	templates map[noticetext.Kind]noticetext.Template
	notFound  bool
}

func (f *fakeNoticeRepo) List(context.Context, string) ([]shops.ProfessionalNoticeSetting, error) {
	return nil, nil
}
func (f *fakeNoticeRepo) Upsert(_ context.Context, _, id string, in shops.ProfessionalNoticeInput) (shops.ProfessionalNoticeSetting, bool, error) {
	if f.notFound {
		return shops.ProfessionalNoticeSetting{}, false, nil
	}
	f.upserts = append(f.upserts, in)
	return shops.ProfessionalNoticeSetting{ProfessionalID: id, NoticeEmail: in.NoticeEmail}, true, nil
}
func (f *fakeNoticeRepo) ListTemplates(context.Context, string) (map[noticetext.Kind]noticetext.Template, error) {
	return f.templates, nil
}
func (f *fakeNoticeRepo) UpsertTemplate(_ context.Context, _ string, k noticetext.Kind, t noticetext.Template) error {
	if f.templates == nil {
		f.templates = map[noticetext.Kind]noticetext.Template{}
	}
	f.templates[k] = t
	return nil
}
func (f *fakeNoticeRepo) DeleteTemplate(_ context.Context, _ string, k noticetext.Kind) error {
	delete(f.templates, k)
	return nil
}

func validNotice() shops.ProfessionalNoticeInput {
	return shops.ProfessionalNoticeInput{
		NoticeEmail: " Jhonner@Ejemplo.TEST ", NotifyNew: true, NotifyCancelled: true, NotifyRescheduled: true,
		DigestEnabled: true, DigestTime: "07:00", LeadEnabled: true, LeadMinutes: 30,
	}
}

func TestProfessionalNoticeService_PutValidates(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*shops.ProfessionalNoticeInput)
		want   string
	}{
		{"correo obligatorio con avisos activos", func(in *shops.ProfessionalNoticeInput) { in.NoticeEmail = "  " }, "falta el correo"},
		{"correo mal formado", func(in *shops.ProfessionalNoticeInput) { in.NoticeEmail = "sin-arroba" }, "formato"},
		{"anticipación fuera de la lista", func(in *shops.ProfessionalNoticeInput) { in.LeadMinutes = 45 }, "15, 30, 60 o 120"},
		{"hora del resumen fuera de cuartos", func(in *shops.ProfessionalNoticeInput) { in.DigestTime = "07:10" }, "cuartos de hora"},
		{"hora del resumen inválida", func(in *shops.ProfessionalNoticeInput) { in.DigestTime = "25:00" }, "cuartos de hora"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeNoticeRepo{}
			in := validNotice()
			tc.mutate(&in)
			_, err := shops.NewProfessionalNoticeService(repo).Put(context.Background(), "b", noticeProfessionalID, in)
			appErr, ok := apperr.As(err)
			if !ok || appErr.Kind != apperr.KindValidation || !strings.Contains(appErr.Message, tc.want) {
				t.Fatalf("error = %v, quiero validación que contenga %q", err, tc.want)
			}
			if len(repo.upserts) != 0 {
				t.Fatal("un rechazo no escribe nada")
			}
		})
	}
}

func TestProfessionalNoticeService_PutNormalizesAndAllowsNoEmailWhenAllOff(t *testing.T) {
	repo := &fakeNoticeRepo{}
	svc := shops.NewProfessionalNoticeService(repo)
	saved, err := svc.Put(context.Background(), "b", noticeProfessionalID, validNotice())
	if err != nil || saved.NoticeEmail != "jhonner@ejemplo.test" {
		t.Fatalf("el correo se guarda recortado y en minúsculas: %+v err=%v", saved, err)
	}
	off := shops.ProfessionalNoticeInput{DigestTime: "07:00", LeadMinutes: 30}
	if _, err := svc.Put(context.Background(), "b", noticeProfessionalID, off); err != nil {
		t.Fatalf("con todo apagado el correo no es obligatorio: %v", err)
	}
}

func TestProfessionalNoticeService_PutUnknownProfessionalIsNotFound(t *testing.T) {
	svc := shops.NewProfessionalNoticeService(&fakeNoticeRepo{notFound: true})
	if _, err := svc.Put(context.Background(), "b", noticeProfessionalID, validNotice()); !isKind(err, apperr.KindNotFound) {
		t.Fatalf("profesional inexistente = %v", err)
	}
	if _, err := svc.Put(context.Background(), "b", "no-es-uuid", validNotice()); !isKind(err, apperr.KindNotFound) {
		t.Fatalf("forma inválida = %v", err)
	}
}

func isKind(err error, k apperr.Kind) bool {
	appErr, ok := apperr.As(err)
	return ok && appErr.Kind == k
}

func TestProfessionalNoticeService_Templates(t *testing.T) {
	repo := &fakeNoticeRepo{}
	svc := shops.NewProfessionalNoticeService(repo)
	ctx := context.Background()

	all, err := svc.Templates(ctx, "b")
	if err != nil || len(all) != len(noticetext.Kinds) {
		t.Fatalf("Templates: %d err=%v", len(all), err)
	}
	for _, tpl := range all {
		if tpl.Custom || tpl.Subject != tpl.DefaultSubject || len(tpl.Placeholders) == 0 {
			t.Fatalf("sin texto propio rige el de fábrica: %+v", tpl)
		}
	}

	if _, err := svc.PutTemplate(ctx, "b", noticetext.KindNew, noticetext.Template{Subject: "x", Body: "hola {nombre}"}); !isKind(err, apperr.KindValidation) {
		t.Fatalf("un marcador inventado se rechaza: %v", err)
	}
	if _, err := svc.PutTemplate(ctx, "b", "otro", noticetext.Template{Subject: "x", Body: "y"}); !isKind(err, apperr.KindNotFound) {
		t.Fatalf("un tipo desconocido es 404: %v", err)
	}
	own, err := svc.PutTemplate(ctx, "b", noticetext.KindNew, noticetext.Template{Subject: " Reserva de {cliente} ", Body: "{cliente} a las {hora}"})
	if err != nil || !own.Custom || own.Subject != "Reserva de {cliente}" {
		t.Fatalf("PutTemplate: %+v err=%v", own, err)
	}
	reset, err := svc.ResetTemplate(ctx, "b", noticetext.KindNew)
	if err != nil || reset.Custom || reset.Subject != reset.DefaultSubject {
		t.Fatalf("ResetTemplate: %+v err=%v", reset, err)
	}
}
