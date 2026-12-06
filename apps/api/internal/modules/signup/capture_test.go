package signup_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"nava-agenda/internal/modules/signup"
)

func TestCapturingCodeSender_WritesTheCodeOnlyAfterTheInnerSenderSucceeds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codigo.json")
	inner := &fakeSender{}
	cap := signup.NewCapturingCodeSender(inner, path)
	if err := cap.SendCode(context.Background(), "email", "dueno@ejemplo.test", "482913"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Channel, Destination, Code string }
	if err := json.Unmarshal(data, &got); err != nil || got.Code != "482913" || got.Channel != "email" || got.Destination != "dueno@ejemplo.test" {
		t.Fatalf("captura = %s %v", data, err)
	}
	if len(inner.sent) != 1 {
		t.Fatal("el remitente real también recibe el código")
	}

	// Si el remitente real falla no queda ninguna captura nueva.
	os.Remove(path)
	failing := signup.NewCapturingCodeSender(&fakeSender{err: errors.New("caído")}, path)
	if err := failing.SendCode(context.Background(), "email", "x@ejemplo.test", "111111"); err == nil {
		t.Fatal("el error del remitente se propaga")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("un envío fallido no deja captura")
	}
}
