package httpapi

import "time"

// LoginRequest es el cuerpo de POST /api/v1/public/auth/login. Cerrado: el
// handler rechaza cualquier campo desconocido (json.Decoder con
// DisallowUnknownFields), según nava-docs/agenda/06-api/estandar-openapi.md sección 9.4.
type LoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// LoginResponse es el cuerpo de una respuesta 200 exitosa. No incluye
// ningún secreto: el token de sesión viaja únicamente en la cabecera
// Set-Cookie, nunca en el body (CA-005-04).
type LoginResponse struct {
	ExpiresAt time.Time `json:"expiresAt"`
}

// BusinessSummary es el payload mínimo de negocio activo de HU-012
// (DEC-060). Nunca incluye zona horaria, contacto ni ningún otro campo de
// HU-020: esos llegan con esa historia, no se adelantan aquí.
type BusinessSummary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// LogoUpdatedAt es la versión del logo del negocio (DEC-195); null si no tiene.
	LogoUpdatedAt *time.Time `json:"logoUpdatedAt"`
}

// SessionContextResponse es el cuerpo de la respuesta 200 de
// GET /private/auth/session (HU-012, DEC-060). Payload mínimo: nunca
// StaffUserID, correo ni nombre del profesional (RN-DAT-02).
type SessionContextResponse struct {
	Business  BusinessSummary `json:"business"`
	ExpiresAt time.Time       `json:"expiresAt"`
}

// ChallengeRequest es el cuerpo de POST /api/v1/public/auth/challenge
// (HU-007, DEC-062).
type ChallengeRequest struct {
	Email string `json:"email"`
}

// ChallengeAcceptedResponse es el cuerpo de la respuesta 202, siempre el
// mismo mensaje fijo (no enumeración, DEC-062).
type ChallengeAcceptedResponse struct {
	Message string `json:"message"`
}

// ChallengeVerifyRequest es el cuerpo de
// POST /api/v1/public/auth/challenge/verify (HU-007, DEC-062).
type ChallengeVerifyRequest struct {
	Email string `json:"email"`
	Code  string `json:"code"`
}

// RecoveryTargetFields es la parte común de los tres pasos de la
// recuperación: el canal elegido y el valor de ese canal (DEC-092,
// DP-SEG-15). channel=email exige email; channel=whatsapp exige phone; el
// campo del otro canal debe faltar.
type RecoveryTargetFields struct {
	Channel string `json:"channel"`
	Email   string `json:"email,omitempty"`
	Phone   string `json:"phone,omitempty"`
}

// RecoveryRequestRequest es el cuerpo de
// POST /api/v1/public/auth/recovery/request (HU-008, DEC-064, DEC-092).
type RecoveryRequestRequest struct {
	RecoveryTargetFields
}

// RecoveryRequestAcceptedResponse es el cuerpo de la respuesta 202,
// siempre el mismo mensaje fijo y sin destino (no enumeración, DEC-065).
type RecoveryRequestAcceptedResponse struct {
	Message string `json:"message"`
}

// RecoveryVerifyRequest es el cuerpo de
// POST /api/v1/public/auth/recovery/verify (HU-008, DEC-064, DEC-092).
type RecoveryVerifyRequest struct {
	RecoveryTargetFields
	Code string `json:"code"`
}

// RecoveryVerifyResponse es el cuerpo de la respuesta 200 exitosa
// (HU-008, DEC-064/DEC-065). resetToken se devuelve una única vez.
type RecoveryVerifyResponse struct {
	ResetToken  string `json:"resetToken"`
	MaskedPhone string `json:"maskedPhone"`
	MaskedEmail string `json:"maskedEmail"`
}

// RecoveryResetPasswordRequest es el cuerpo de
// POST /api/v1/public/auth/recovery/reset-password (HU-008, DEC-063/DEC-064).
type RecoveryResetPasswordRequest struct {
	RecoveryTargetFields
	ResetToken  string `json:"resetToken"`
	NewPassword string `json:"newPassword"`
}
