package publicbooking

import (
	"regexp"
	"slices"
	"strings"
)

// La placa son los números de vía, cruce y casa (#915). Sin los tres no se sabe
// cuál es la casa y la dirección se rechaza. Con los tres, Google a veces da por
// buena otra placa: se comparan los números, no el texto, para que Nexos le pida
// al cliente confirmar.

// unitNumber son los números que no hacen parte de la placa (apto 301, torre 2).
var unitNumber = regexp.MustCompile(`\b(apto|apartamento|apt|ap|torre|casa|interior|int|bloque|bl|piso|oficina|of|local|manzana|mz|lote|etapa|unidad)\b\.?\s*#?\s*\d+[a-z]?\b`)

// dateStreet es una vía que lleva el nombre de una fecha («Avenida 1 de Mayo»):
// ese número no es parte de la placa.
var dateStreet = regexp.MustCompile(`\b\d+\s+de\s+(enero|febrero|marzo|abril|mayo|junio|julio|agosto|septiembre|octubre|noviembre|diciembre)\b`)

var (
	numberWord     = regexp.MustCompile(`\b(numero|número|num|nro|no|n)\b\.?|n°`)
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
	// namedStreet: la vía tiene nombre y no número («Av. Suba # 106-21»).
	namedStreet bool
}

// missing devuelve los números que faltan, en orden: «street», «cross», «house».
// Vacío es una placa completa. Con la vía con nombre bastan cruce y casa.
func (p plate) missing() []string {
	parts := []string{"street", "cross", "house"}
	if p.namedStreet {
		parts = parts[1:]
	}
	return parts[min(len(p.numbers), len(parts)):]
}

func plateOf(text string) plate {
	text = strings.ToLower(text)
	text = unitNumber.ReplaceAllString(text, " ")
	text = numberWord.ReplaceAllString(text, " ")
	dated := dateStreet.MatchString(text)
	text = dateStreet.ReplaceAllString(text, " ")
	text = detachedLetter.ReplaceAllString(text, "$1$2")
	tokens := plateToken.FindAllString(text, -1)

	// Si el texto nombra el tipo de vía, lo anterior no es parte de la placa.
	start := slices.IndexFunc(tokens, func(t string) bool {
		return streetFamilies[t] != "" || t == "avenida" || t == "av" || t == "autopista"
	})
	var p plate
	if start >= 0 && start+1 < len(tokens) && (tokens[start] == "avenida" || tokens[start] == "av" || tokens[start] == "autopista") {
		next := tokens[start+1]
		p.namedStreet = streetFamilies[next] == "" && (next[0] < '0' || next[0] > '9')
	}
	p.namedStreet = p.namedStreet || dated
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
		case token == "con" || streetFamilies[token] != "":
			// «Calle 10 con carrera 20»: la otra vía es el cruce.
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

// missingPlateParts dice qué números de la placa no trae un texto.
func missingPlateParts(text string) []string { return plateOf(text).missing() }

// plateDiffers dice si la dirección encontrada no tiene la placa que pidió el cliente.
func plateDiffers(asked, found string) bool {
	a, f := plateOf(asked), plateOf(found)
	if !slices.Equal(a.numbers, f.numbers) || !slices.Equal(a.modifiers, f.modifiers) {
		return true
	}
	return a.family != "" && f.family != "" && a.family != f.family
}
