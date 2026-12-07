package nexosaccess_test

import (
	"context"
	"errors"
	"testing"

	"nava-agenda/internal/modules/nexosaccess"
)

type fakeResolver struct {
	id    string
	found bool
	err   error
}

func (f fakeResolver) ResolveBusinessID(context.Context, string) (string, bool, error) {
	return f.id, f.found, f.err
}

type fakeLinks struct {
	enabled bool
	err     error
	asked   *string
}

func (f fakeLinks) IsEnabled(_ context.Context, id string) (bool, error) {
	if f.asked != nil {
		*f.asked = id
	}
	return f.enabled, f.err
}

func TestGate_OnlyALinkedAndEnabledBusinessIsAllowed(t *testing.T) {
	var asked string
	cases := []struct {
		name     string
		resolver fakeResolver
		links    fakeLinks
		want     bool
	}{
		{"vinculado y habilitado", fakeResolver{id: "b1", found: true}, fakeLinks{enabled: true, asked: &asked}, true},
		{"vínculo apagado o sin fila", fakeResolver{id: "b1", found: true}, fakeLinks{enabled: false}, false},
		{"slug desconocido", fakeResolver{found: false}, fakeLinks{enabled: true}, false},
	}
	for _, c := range cases {
		got, err := nexosaccess.NewGate(c.resolver, c.links).Allowed(context.Background(), "slug")
		if err != nil || got != c.want {
			t.Errorf("%s: got %v, err %v; quería %v", c.name, got, err, c.want)
		}
	}
	if asked != "b1" {
		t.Fatalf("el vínculo se consulta con el negocio resuelto, no con el slug (consultó %q)", asked)
	}
}

func TestGate_AFailureIsAnErrorNeverAnAllow(t *testing.T) {
	boom := errors.New("boom")
	if ok, err := nexosaccess.NewGate(fakeResolver{err: boom}, fakeLinks{enabled: true}).Allowed(context.Background(), "s"); ok || err == nil {
		t.Fatalf("un fallo al resolver no debe autorizar (ok=%v err=%v)", ok, err)
	}
	if ok, err := nexosaccess.NewGate(fakeResolver{id: "b", found: true}, fakeLinks{enabled: true, err: boom}).Allowed(context.Background(), "s"); ok || err == nil {
		t.Fatalf("un fallo al leer el vínculo no debe autorizar (ok=%v err=%v)", ok, err)
	}
}
