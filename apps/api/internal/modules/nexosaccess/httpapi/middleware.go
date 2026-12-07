// Package httpapi son los middlewares que protegen las rutas de servicio de Nava
// Nexos: primero la firma (401 uniforme), después el vínculo del negocio (404
// uniforme). El orden importa: sin una firma válida nadie averigua qué negocios
// tienen a Nexos habilitado.
package httpapi

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"

	"nava-agenda/internal/modules/nexosaccess"
	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/clock"
	"nava-agenda/internal/platform/httpserver"
)

// Cabeceras de la firma de Nexos.
const (
	TimestampHeader = "X-Nexos-Timestamp"
	SignatureHeader = "X-Nexos-Signature"
)

// maxSignedBodyBytes acota el cuerpo que se lee para firmar: una cita cabe de sobra.
const maxSignedBodyBytes = 64 << 10

// RequireSignature exige que la llamada venga firmada por Nexos con el secreto dado:
// X-Nexos-Timestamp dentro de la ventana, X-Nexos-Signature válida sobre el método, la
// ruta, la clave de idempotencia y los bytes exactos del cuerpo. Responde siempre el
// mismo 401, sea cual sea el motivo. Con un secreto vacío rechaza todo: el arranque ni
// siquiera monta las rutas en ese caso. Deja el cuerpo intacto para el handler.
func RequireSignature(secret string, clk clock.Clock) func(http.Handler) http.Handler {
	key := []byte(secret)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			requestID := httpserver.RequestIDFromContext(r.Context())
			reject := func() {
				httpserver.WriteProblem(w, httpserver.Translate(
					apperr.Unauthorized("firma de servicio inválida"), requestID))
			}

			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSignedBodyBytes))
			if err != nil {
				reject()
				return
			}
			if err := nexosaccess.Verify(key, clk.Now(),
				r.Header.Get(TimestampHeader), r.Header.Get(SignatureHeader),
				r.Method, r.URL.Path, r.Header.Get(httpserver.IdempotencyKeyHeader), body); err != nil {
				reject()
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			next.ServeHTTP(w, r)
		})
	}
}

// RequireLinkedBusiness deja pasar solo a los negocios que tienen a Nexos habilitado.
// Un slug desconocido, un negocio sin vínculo y uno con el vínculo apagado reciben el
// mismo 404, el de un negocio que no existe.
func RequireLinkedBusiness(gate *nexosaccess.Gate, slugParam string, logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestID := httpserver.RequestIDFromContext(r.Context())
			allowed, err := gate.Allowed(r.Context(), httpserver.URLParam(r, slugParam))
			if err != nil {
				logger.ErrorContext(r.Context(), "nexosaccess: no se pudo comprobar el vínculo", "requestId", requestID)
				httpserver.WriteProblem(w, httpserver.Translate(apperr.Internal(err), requestID))
				return
			}
			if !allowed {
				httpserver.WriteProblem(w, httpserver.Translate(
					apperr.NotFound("no existe un negocio público con ese identificador"), requestID))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
