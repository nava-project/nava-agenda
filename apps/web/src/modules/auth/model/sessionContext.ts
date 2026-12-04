// Contexto mínimo de sesión que HU-012 rehidrata desde
// GET /private/auth/session (DEC-060). Espejo tipado del cuerpo real del
// contrato: nunca StaffUserID, correo ni nombre del profesional (RN-DAT-02).
export interface SessionContext {
  businessId: string
  businessName: string
  /** Versión del logo del negocio (DEC-195); null si no tiene. */
  businessLogoUpdatedAt: string | null
  expiresAt: string
}
