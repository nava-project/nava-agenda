package publicbooking

import (
	"regexp"
	"slices"
	"strings"
)

// Google a veces da por buena una dirección con otra placa (#915). Se comparan los
// números de la vía, el cruce y la casa, no el texto, para que Nexos le pida al
// cliente confirmar. No es motivo de rechazo.

// unitNumber son los números que no hacen parte de la placa (apto 301, torre 2).
var unitNumber = regexp.MustCompile(`\b(apto|apartamento|apt|ap|torre|casa|interior|int|bloque|bl|piso|oficina|of|local|manzana|mz|lote|etapa|unidad)\b\.?\s*#?\s*\d+[a-z]?\b`)

var (
	numberWord     = regexp.MustCompile(`\b(numero|número|num|nro|no)\b\.?|n°`)
	detachedLetter = regexp.MustCompile(`(\d)\s+([a-h])\b`)
	plateToken     = regexp.MustCompile(`\d+[a-z]*|[a-zñáéíóú]+`)
)

var streetFamilies = map[string]string{
	"calle": "calle", "cl": "calle", "cll": "calle", "ac": "calle",
	"carrera": "carrera", "cra": "carrera", "cr": "carrera", "kr": "carrera", "kra": "carrera", "ak": "carrera",
	"diagonal": "diagonal", "dg": "diagonal",
	"transversal": "transversal", "tv": "transversal", "trv": "transversal", "transv": "transversal",
}

// plateModifiers cambian el sitio aunque los números coincidan (Calle 26 y Calle 26 Sur).
var plateModifiers = map[string]string{"bis": "bis", "sur": "sur", "este": "este", "norte": "norte", "nte": "norte", "oeste": "oeste"}

type plate struct {
	family    string // vacía si no se sabe (por ejemplo «Avenida»)
	numbers   []string
	modifiers []string
}

func plateOf(text string) plate {
	text = strings.ToLower(text)
	text = unitNumber.ReplaceAllString(text, " ")
	text = numberWord.ReplaceAllString(text, " ")
	text = detachedLetter.ReplaceAllString(text, "$1$2")
	tokens := plateToken.FindAllString(text, -1)

	// Si el texto nombra el tipo de vía, lo anterior no es parte de la placa.
	start := slices.IndexFunc(tokens, func(t string) bool {
		return streetFamilies[t] != "" || t == "avenida" || t == "av" || t == "autopista"
	})
	var p plate
	for _, token := range tokens[max(start, 0):] {
		switch {
		case token[0] >= '0' && token[0] <= '9':
			number := strings.TrimLeft(token, "0")
			p.numbers = append(p.numbers, number)
		case plateModifiers[token] != "":
			p.modifiers = append(p.modifiers, plateModifiers[token])
		case len(p.numbers) == 0:
			if family := streetFamilies[token]; family != "" {
				p.family = family
			}
		default:
			// Otra palabra después de la placa: ya es barrio o ciudad.
			slices.Sort(p.modifiers)
			return p
		}
		if len(p.numbers) == 3 {
			break
		}
	}
	slices.Sort(p.modifiers)
	return p
}

// plateDiffers dice si la dirección encontrada no tiene la placa que pidió el cliente.
// Un texto sin números tampoco se puede comprobar.
func plateDiffers(asked, found string) bool {
	a, f := plateOf(asked), plateOf(found)
	if len(a.numbers) == 0 || !slices.Equal(a.numbers, f.numbers) || !slices.Equal(a.modifiers, f.modifiers) {
		return true
	}
	return a.family != "" && f.family != "" && a.family != f.family
}
