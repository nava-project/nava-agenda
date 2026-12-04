package notification

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"
	"testing"
)

// accentContrast calcula la relación de contraste WCAG 2.x entre dos #rrggbb.
func accentContrast(a, b string) float64 {
	lum := func(hex string) float64 {
		var r, g, bl int
		if _, err := fmt.Sscanf(hex, "#%02x%02x%02x", &r, &g, &bl); err != nil {
			panic(err)
		}
		ch := func(v int) float64 {
			c := float64(v) / 255
			if c <= 0.03928 {
				return c / 12.92
			}
			return math.Pow((c+0.055)/1.055, 2.4)
		}
		return 0.2126*ch(r) + 0.7152*ch(g) + 0.0722*ch(bl)
	}
	la, lb := lum(a), lum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// Los colores de los correos son los de la paleta cerrada del frontend
// (brandPalette.ts); si alguien cambia uno sin el otro, falla aquí.
func TestEmailAccentsMatchPalette(t *testing.T) {
	src, err := os.ReadFile("../../../../web/src/shared/model/brandPalette.ts")
	if err != nil {
		t.Skipf("brandPalette.ts no disponible: %v", err)
	}
	re := regexp.MustCompile(`key: '([a-z]+)', label: '[^']+', ink: '(#[0-9a-f]{6})', ivory: '(#[0-9a-f]{6})'`)
	found := re.FindAllStringSubmatch(string(src), -1)
	if len(found) != len(emailAccents) {
		t.Fatalf("la paleta tiene %d acentos y los correos %d", len(found), len(emailAccents))
	}
	for _, m := range found {
		got, ok := emailAccents[m[1]]
		if !ok || got.Night != m[2] || got.Day != m[3] {
			t.Errorf("acento %s: correos %+v, paleta ink=%s ivory=%s", m[1], got, m[2], m[3])
		}
	}
}

func TestEmailAccentsAreReadable(t *testing.T) {
	for key, a := range emailAccents {
		if r := accentContrast(emailOnAccentDay, a.Day); r < 4.5 {
			t.Errorf("%s día: botón %.2f < 4.5", key, r)
		}
		if r := accentContrast(a.Day, emailPaper); r < 4.5 {
			t.Errorf("%s día: texto sobre papel %.2f < 4.5", key, r)
		}
		if r := accentContrast(emailOnAccentNight, a.Night); r < 4.5 {
			t.Errorf("%s noche: botón %.2f < 4.5", key, r)
		}
	}
}

func TestEmailPaintsBusinessAccent(t *testing.T) {
	c := emailContent{
		Brand: "Barbería Centro", BrandAccent: "emerald", Title: "Tu turno está listo",
		Button: &emailButton{Label: "Ver mi turno", URL: "https://agenda.nava.wtf/mi-turno/x"},
	}
	html, err := c.HTML()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"#1c6a4d", "#4cb58a"} {
		if !strings.Contains(html, want) {
			t.Errorf("falta el color %s del negocio", want)
		}
	}
	// Sin negocio (correos de cuenta) se conserva el latón de la familia NAVA.
	plain, err := emailContent{Title: "Código", Button: c.Button}.HTML()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain, "#1c6a4d") || !strings.Contains(plain, emailBrass) {
		t.Error("el correo de cuenta debe conservar el latón")
	}
}
