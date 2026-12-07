package nexosaccess

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// SignatureTolerance es cuánto puede diferir la marca de tiempo firmada del reloj
// de Agenda, hacia atrás o hacia delante. Una llamada capturada deja de servir
// pasado ese tiempo (contra la repetición); la clave de idempotencia cubre el resto.
const SignatureTolerance = 300 * time.Second

// ErrInvalidSignature es el único motivo que se le da a quien llama: falte la
// cabecera, la firma no coincida o la marca de tiempo esté fuera de ventana. No
// distinguirlos evita decirle a un atacante qué parte acertó.
var ErrInvalidSignature = errors.New("nexosaccess: firma inválida")

// signaturePrefix es el esquema de la cabecera X-Nexos-Signature: `sha256=<hex>`.
const signaturePrefix = "sha256="

// Sign calcula la cabecera X-Nexos-Signature de una llamada. La firma cubre, en este
// orden y separados por punto: la marca de tiempo (segundos desde 1970), el método
// HTTP, la ruta completa con el slug, la clave de idempotencia y los bytes exactos
// del cuerpo. Atar la ruta y la clave impide reusar una firma en otro negocio o con
// otra clave; atar la marca de tiempo impide reproducirla pasada la ventana.
func Sign(secret []byte, timestamp, method, path, idempotencyKey string, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write([]byte(strings.ToUpper(method)))
	mac.Write([]byte("."))
	mac.Write([]byte(path))
	mac.Write([]byte("."))
	mac.Write([]byte(idempotencyKey))
	mac.Write([]byte("."))
	mac.Write(body)
	return signaturePrefix + hex.EncodeToString(mac.Sum(nil))
}

// Verify comprueba la firma recibida contra el reloj dado. Compara en tiempo
// constante. Con un secreto vacío rechaza todo.
func Verify(secret []byte, now time.Time, timestamp, signature, method, path, idempotencyKey string, body []byte) error {
	if len(secret) == 0 || timestamp == "" || signature == "" {
		return ErrInvalidSignature
	}
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return ErrInvalidSignature
	}
	skew := now.Sub(time.Unix(seconds, 0))
	if skew < 0 {
		skew = -skew
	}
	if skew > SignatureTolerance {
		return ErrInvalidSignature
	}
	want := Sign(secret, timestamp, method, path, idempotencyKey, body)
	if !hmac.Equal([]byte(want), []byte(signature)) {
		return ErrInvalidSignature
	}
	return nil
}
