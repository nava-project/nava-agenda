package signup

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
)

// CapturingCodeSender envuelve a otro remitente y, tras entregarle el código, lo deja en claro en un
// archivo. Existe SOLO para la verificación visual y los e2e en local/test: cmd/api lo activa con
// APP_SIGNUP_CODE_CAPTURE_FILE y se niega a arrancar en cualquier otro ambiente (mismo doble candado
// que la captura del reto telefónico). Nunca se usa en producción.
type CapturingCodeSender struct {
	inner CodeSender
	path  string
}

// NewCapturingCodeSender envuelve inner.
func NewCapturingCodeSender(inner CodeSender, path string) CapturingCodeSender {
	return CapturingCodeSender{inner: inner, path: path}
}

var _ CodeSender = CapturingCodeSender{}

// SendCode implementa CodeSender.
func (s CapturingCodeSender) SendCode(ctx context.Context, channel, destination, code string) error {
	if err := s.inner.SendCode(ctx, channel, destination, code); err != nil {
		return err
	}
	data, err := json.Marshal(struct {
		Channel     string `json:"channel"`
		Destination string `json:"destination"`
		Code        string `json:"code"`
	}{channel, destination, code})
	if err != nil {
		return fmt.Errorf("signup: serializar captura: %w", err)
	}
	if err := os.WriteFile(s.path, data, 0o600); err != nil {
		return fmt.Errorf("signup: escribir captura: %w", err)
	}
	return nil
}
