// Package nexosaccess decide quién puede usar el endpoint con el que Nava Nexos
// crea citas: que la llamada venga firmada por Nexos (HMAC-SHA256 con marca de
// tiempo, contra la repetición) y que el negocio tenga a Nexos habilitado.
//
// No crea citas: eso es publicbooking.ConfirmationService con el canal de Nexos.
// Este módulo solo autoriza, y lo hace sin importar a ningún otro módulo: el
// negocio se resuelve por un puerto que el arranque implementa.
package nexosaccess
