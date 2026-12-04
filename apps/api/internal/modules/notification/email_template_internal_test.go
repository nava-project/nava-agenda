package notification

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func channel(c float64) float64 {
	c /= 255
	if c <= 0.03928 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func luminance(t *testing.T, hex string) float64 {
	t.Helper()
	n, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	if err != nil {
		t.Fatalf("color inválido %q", hex)
	}
	r, g, b := float64(n>>16&0xff), float64(n>>8&0xff), float64(n&0xff)
	return 0.2126*channel(r) + 0.7152*channel(g) + 0.0722*channel(b)
}

func contrast(t *testing.T, fg, bg string) float64 {
	a, b := luminance(t, fg), luminance(t, bg)
	if a < b {
		a, b = b, a
	}
	return (a + 0.05) / (b + 0.05)
}

// Cada par de texto y fondo que la plantilla pinta debe cumplir AA (4.5:1),
// tanto en claro como en el modo oscuro de la hoja <style>.
func TestEmailTemplate_ColorPairsMeetAA(t *testing.T) {
	pairs := []struct{ name, fg, bg string }{
		{"texto sobre papel", emailTextMain, emailPaper},
		{"texto secundario sobre papel", emailTextMuted, emailPaper},
		{"pie sobre crema", emailTextMuted, emailCream},
		{"rótulo de latón sobre papel", emailBrassText, emailPaper},
		{"rótulo de latón sobre crema", emailBrassText, emailCream},
		{"título sobre papel", emailInk, emailPaper},
		{"marca sobre papel", emailInk, emailPaper},
		{"dígito del código sobre papel", emailInk, emailPaper},
		{"botón", emailCream, emailInk},
		{"sello de cancelado sobre papel", emailDangerText, emailPaper},
		{"hora tachada sobre papel", emailTextMuted, emailPaper},
		// Modo oscuro (hoja <style>).
		{"oscuro: texto sobre tarjeta", "#eef1f8", "#151b35"},
		{"oscuro: secundario sobre tarjeta", "#a9b1c6", "#151b35"},
		{"oscuro: secundario sobre fondo", "#a9b1c6", "#0b1022"},
		{"oscuro: latón sobre tarjeta", "#c9a86f", "#151b35"},
		{"oscuro: latón sobre fondo", "#c9a86f", "#0b1022"},
		{"oscuro: dígito sobre celda", "#eef1f8", "#0b1022"},
		{"oscuro: botón", "#0b1022", "#c9a86f"},
		{"oscuro: sello de cancelado sobre tarjeta del turno", "#ff8f87", "#0b1022"},
		{"oscuro: hora sobre tarjeta del turno", "#eef1f8", "#0b1022"},
		{"oscuro: secundario sobre tarjeta del turno", "#a9b1c6", "#0b1022"},
	}
	for _, p := range pairs {
		if got := contrast(t, p.fg, p.bg); got < 4.5 {
			t.Errorf("%s: contraste %.2f < 4.5 (%s sobre %s)", p.name, got, p.fg, p.bg)
		}
	}
}

func TestEmailTemplate_EscapesEveryDynamicValue(t *testing.T) {
	evil := `<img src=x onerror=alert(1)>"&'`
	html, err := emailContent{
		Preheader:  evil,
		Brand:      evil,
		Title:      evil,
		Greeting:   evil,
		Paragraphs: []string{evil},
		Ticket:     &emailTicket{Seal: evil, Clock: evil, Zone: evil, Day: evil, Rows: []emailDetail{{Label: evil, Value: evil}, {Label: evil, Value: "corto"}}},
		Closing:    []string{evil},
		Code:       evil,
		Button:     &emailButton{Label: evil, URL: "https://nava.test/t?a=1&b=" + evil},
		Footnotes:  []string{evil},
	}.HTML()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "<img") || strings.Contains(html, "onerror=alert(1)>") {
		t.Fatalf("un valor dinámico llegó sin escapar:\n%s", html)
	}
	if !strings.Contains(html, "&lt;img") {
		t.Fatal("el valor escapado debe aparecer en el HTML")
	}
}

func TestEmailTemplate_ButtonRules(t *testing.T) {
	base := emailContent{Title: "T"}

	none, _ := base.HTML()
	if strings.Contains(none, "<a href") {
		t.Fatal("sin botón no debe haber enlace")
	}

	empty := base
	empty.Button = &emailButton{Label: "Ver", URL: ""}
	got, _ := empty.HTML()
	if strings.Contains(got, "<a href") || strings.Contains(empty.Text(), "Ver:") {
		t.Fatal("un botón sin URL no se dibuja ni aparece en el texto")
	}

	bad := base
	bad.Button = &emailButton{Label: "Ver", URL: "javascript:alert(1)"}
	got, _ = bad.HTML()
	if strings.Contains(got, "javascript:alert") {
		t.Fatalf("html/template debe neutralizar una URL javascript:\n%s", got)
	}

	ok := base
	ok.Button = &emailButton{Label: "Ver mi turno", URL: "https://nava.test/turno/abc"}
	got, _ = ok.HTML()
	if !strings.Contains(got, `href="https://nava.test/turno/abc"`) || !strings.Contains(ok.Text(), "Ver mi turno: https://nava.test/turno/abc") {
		t.Fatal("el botón válido debe estar en HTML y en texto")
	}
}

func TestEmailTemplate_StructureForMailClients(t *testing.T) {
	html, err := emailContent{Title: "Hola", Preheader: "Vista previa"}.HTML()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<html lang="es"`, `name="viewport"`, `color-scheme`, `prefers-color-scheme: dark`,
		`role="presentation"`, `max-width:600px`, "Vista previa", "Nava Agenda",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("la plantilla debe contener %q", want)
		}
	}
	if strings.Contains(html, "<script") || strings.Contains(html, "<img") || strings.Contains(html, "http://") {
		t.Error("el correo no debe llevar scripts, imágenes remotas ni recursos http")
	}
}

func TestEmailContent_TextKeepsOrderAndData(t *testing.T) {
	txt := emailContent{
		Brand: "Barbería Centro", Title: "Tu turno fue cancelado",
		Greeting: "Hola Ana,", Paragraphs: []string{"Párrafo."},
		Code:    "123456",
		Ticket:  &emailTicket{Seal: "Cancelado", Clock: "4:30 p. m.", Day: "miércoles 6 de enero", Struck: true, Rows: []emailDetail{{"Servicio", "Corte"}, {"Con", "Laura"}}},
		Closing: []string{"Reserva de nuevo."}, Footnotes: []string{"Ignóralo."},
	}.Text()
	last := -1
	for _, want := range []string{"Barbería Centro", "Tu turno fue cancelado", "Hola Ana,", "Párrafo.", "123456", "◆ Cancelado", "Era el miércoles 6 de enero · 4:30 p. m.", "Servicio: Corte", "Con: Laura", "Reserva de nuevo.", "Ignóralo.", "Potenciado por Nava Agenda"} {
		i := strings.Index(txt, want)
		if i < 0 || i < last {
			t.Fatalf("%q falta o está fuera de orden en:\n%s", want, txt)
		}
		last = i
	}
}

// #753: el código de cifras va en celdas, una por dígito, en la serif.
func TestEmailTemplate_CodeGoesInOneCellPerDigit(t *testing.T) {
	html, err := emailContent{Title: "Escribe tu código", Code: "482913"}.HTML()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(html, `class="cell"`); got != 6 {
		t.Fatalf("esperaba 6 celdas, hay %d", got)
	}
	for _, d := range []string{">4<", ">8<", ">2<", ">9<", ">1<", ">3<"} {
		if !strings.Contains(html, d) {
			t.Errorf("falta la celda %s", d)
		}
	}
	if !strings.Contains(html, `width="16.67%"`) {
		t.Error("las seis celdas se reparten la fila")
	}
	if strings.Contains(html, "monospace") || strings.Contains(html, "Courier") {
		t.Error("el código ya no va en una tipografía de máquina")
	}
}

func TestEmailTemplate_NonDigitCodeStaysInOneBlock(t *testing.T) {
	html, _ := emailContent{Title: "T", Code: "AB-12"}.HTML()
	if strings.Contains(html, `class="cell"`) || !strings.Contains(html, `class="codeblock"`) || !strings.Contains(html, "AB-12") {
		t.Fatal("un código que no es solo de cifras va entero en un bloque")
	}
}

// #753: la marca es texto (rombo en latón, NAVA y Agenda en serif), el rótulo
// junta negocio y motivo, y nada va en mayúsculas espaciadas.
func TestEmailTemplate_FamilyBrandWithoutImagesOrShouting(t *testing.T) {
	// Sin negocio (correos de cuenta) manda la firma de la familia NAVA.
	c := emailContent{Kicker: "Tu cuenta", Title: "Escribe tu código", Code: "482913"}
	html, err := c.HTML()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"&#9670;", ">NAVA<", ">Agenda<", "Instrument Serif", "Nava Agenda · agenda de citas para negocios"} {
		if !strings.Contains(html, want) {
			t.Errorf("la plantilla debe contener %q", want)
		}
	}
	// Los rombos son decorativos: un lector de pantalla no debe decir «rombo negro».
	diamonds := regexp.MustCompile(`<(?:span|td)[^>]*>&#9670;`).FindAllString(html, -1)
	if len(diamonds) < 3 {
		t.Fatalf("esperaba los rombos de la marca, la regla y el pie, hay %d", len(diamonds))
	}
	for _, d := range diamonds {
		if !strings.Contains(d, `aria-hidden="true"`) {
			t.Errorf("rombo sin aria-hidden: %s", d)
		}
	}
}

// DEC-195: con negocio, su nombre (o su logo) es el protagonista y NAVA baja al pie.
func TestEmailTemplate_BusinessIsTheHeroAndNavaPoweredByInFooter(t *testing.T) {
	c := emailContent{Brand: "Barbería Centro", Kicker: "Tu turno", Title: "Hola"}
	html, err := c.HTML()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, ">NAVA<") {
		t.Error("NAVA no debe encabezar un correo de negocio")
	}
	for _, want := range []string{"Barbería Centro", "Potenciado por Nava Agenda"} {
		if !strings.Contains(html, want) {
			t.Errorf("falta %q", want)
		}
	}
	if strings.Contains(html, "<img") {
		t.Error("sin logo no hay imagen")
	}

	c.LogoURL = "https://agenda.test/api/v1/public/businesses/b/logo?v=1"
	html, _ = c.HTML()
	if !strings.Contains(html, `<img src="https://agenda.test/api/v1/public/businesses/b/logo?v=1" alt="Barbería Centro"`) {
		t.Errorf("con logo, la imagen encabeza el correo con el nombre como alt:\n%s", html)
	}
}

// TestEmailTemplate_WritePreviews escribe los correos de ejemplo para revisarlos
// en un navegador (issue #465). Se activa con EMAIL_PREVIEW_DIR=<carpeta>; sin
// ella se omite. Los datos son ficticios.
// previewStart es un día de enero de 2027 a la hora dada, en la zona de Colombia.
func previewStart(t *testing.T, day, hour, minute int) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("America/Bogota")
	if err != nil {
		t.Fatalf("zona: %v", err)
	}
	return time.Date(2027, time.January, day, hour, minute, 0, 0, loc)
}

func mustNotice(t *testing.T, kind string, startsAt time.Time, relativeWhen string) emailContent {
	t.Helper()
	_, c, err := changeNoticeEmail(kind, "Barbería Centro", "", "", "Corte clásico", "Laura Gómez", "Ana", startsAt, relativeWhen)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestEmailTemplate_WritePreviews(t *testing.T) {
	dir := os.Getenv("EMAIL_PREVIEW_DIR")
	if dir == "" {
		t.Skip("EMAIL_PREVIEW_DIR no definido")
	}
	samples := map[string]emailContent{
		"codigo-mi-turno": customerAccessEmail("Barbería Centro", "", "", "482913"),
		"codigo-acceso": {
			Preheader: "Tu código de verificación para entrar a Nava Agenda.", Kicker: "Entrar a tu agenda", Title: "Confirma que eres tú",
			Paragraphs: []string{"Escribe este código en la pantalla para entrar. Vence en pocos minutos."},
			Code:       "482913", Footnotes: []string{"Si no intentaste entrar, ignora este mensaje y considera cambiar tu contraseña."},
		},
		"codigo-recuperacion": {
			Preheader: "Tu código para recuperar el acceso a Nava Agenda.", Kicker: "Recupera tu acceso", Title: "Verifica el código",
			Paragraphs: []string{"Escríbelo en la pantalla para recuperar el acceso a tu cuenta. Vence en pocos minutos."},
			Code:       "482913", Footnotes: []string{"Si no lo solicitaste, ignora este mensaje: tu cuenta sigue segura."},
		},
		// EMAIL_PREVIEW_LOGO: URL de un logo para ver cómo encabeza el correo (DEC-195).
		"confirmado-con-logo": confirmationEmail("Barbería Centro", "emerald", os.Getenv("EMAIL_PREVIEW_LOGO"), "Corte clásico", "Laura Gómez", "Ana",
			previewStart(t, 7, 16, 30), 45, "Calle 10 # 4-21, Centro", false, "https://agenda.nava.test/mi-turno/ejemplo"),
		"confirmado": confirmationEmail("Barbería Centro", "", "", "Corte clásico", "Laura Gómez", "Ana",
			previewStart(t, 7, 16, 30), 45, "Calle 10 # 4-21, Centro", false, "https://agenda.nava.test/mi-turno/ejemplo"),
		"cancelado":    mustNotice(t, changeNoticeCancelled, previewStart(t, 7, 16, 30), ""),
		"recordatorio": mustNotice(t, changeNoticeReminder, previewStart(t, 7, 16, 30), "hoy a las 4:30 p. m."),
		"reprogramado": mustNotice(t, changeNoticeRescheduled, previewStart(t, 8, 10, 0), ""),
		"confirmado-largo": confirmationEmail("Barbería Centro", "", "", "Corte clásico con barba y cejas", "María Fernanda Restrepo", "Ana",
			previewStart(t, 7, 16, 30), 90, "Carrera 45 # 26-85, apartamento 1203, torre 2", true, "https://agenda.nava.test/mi-turno/ejemplo"),
	}
	for name, c := range samples {
		html, err := c.HTML()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".html"), []byte(html), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(c.Text()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// DEC-195: un cliente de correo no resuelve rutas relativas; sin origen o sin logo no hay imagen.
func TestAbsoluteLogoURL(t *testing.T) {
	const path = "/api/v1/public/businesses/b/logo?v=1"
	for _, tc := range []struct{ name, base, path, want string }{
		{"con origen", "https://agenda.test/", path, "https://agenda.test" + path},
		{"sin origen", "", path, ""},
		{"sin logo", "https://agenda.test", "", ""},
		{"ruta ajena", "https://agenda.test", "https://otro.test/x.png", ""},
	} {
		if got := absoluteLogoURL(tc.base, tc.path); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
