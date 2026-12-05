// Package signup implementa el registro por invitación (issue #889, DEC-199): un enlace de
// un solo uso, que vence en 24 h como máximo, crea al dueño de un negocio y su negocio en
// una sola transacción. El núcleo no importa Chi ni PostgreSQL ni otros módulos: la política
// de contraseña, la validación del logo y el límite por IP llegan como funciones y puertos.
package signup
