// Package businesshours deriva el horario de atención de un negocio a partir de las jornadas
// de sus profesionales (DEC-196). Es el único cálculo: el perfil público (`openingHours`,
// `closedOnHolidays`, `today`) y cualquier otro consumidor lo comparten, de modo que lo que el
// cliente ve nunca contradice las jornadas reales. Es puro: no conoce PostgreSQL, HTTP ni
// ningún módulo; quien lo llama le entrega los datos ya leídos.
package businesshours

import "sort"

// Minutos desde la medianoche civil; MinutesPerDay es el cierre «24:00».
const (
	MinutesPerDay = 1440
	// MaxSpansPerDay es el máximo de tramos por día del contrato público (`maxItems: 28`).
	MaxSpansPerDay = 4
)

// Span es un tramo semiabierto [Opens, Closes) en minutos desde la medianoche civil.
type Span struct{ Opens, Closes int }

// Shift es una jornada semanal tal como se guarda: día ISO (1 = lunes … 7 = domingo), minuto de
// inicio y duración. Puede cruzar la medianoche.
type Shift struct{ Weekday, StartMinute, DurationMinutes int }

// Override es la excepción de un día concreto de un profesional: o cierra, o reemplaza sus
// tramos de ese día.
type Override struct {
	Closed bool
	Spans  []Span
}

// Professional reúne lo que importa de una persona que se ofrece en la reserva.
type Professional struct {
	// Week son sus tramos por día ISO (índice 1 a 7), ya con lo que desborda de la noche anterior.
	Week [8][]Span
	// ClosesOnHolidays es el interruptor del calendario de festivos de la persona.
	ClosesOnHolidays bool
	// Overrides son sus excepciones por fecha civil «AAAA-MM-DD».
	Overrides map[string]Override
}

// Segment es un tramo del horario semanal del negocio.
type Segment struct {
	Weekday int
	Span
}

// Expand convierte jornadas en tramos por día ISO. Una jornada que cruza la medianoche termina
// el día en 24:00 y sigue desde las 00:00 del siguiente (el domingo desborda al lunes).
func Expand(shifts []Shift) [8][]Span {
	var week [8][]Span
	for _, s := range shifts {
		if s.Weekday < 1 || s.Weekday > 7 || s.DurationMinutes <= 0 || s.StartMinute < 0 || s.StartMinute >= MinutesPerDay {
			continue
		}
		end := s.StartMinute + s.DurationMinutes
		if end <= MinutesPerDay {
			week[s.Weekday] = append(week[s.Weekday], Span{s.StartMinute, end})
			continue
		}
		week[s.Weekday] = append(week[s.Weekday], Span{s.StartMinute, MinutesPerDay})
		next := s.Weekday%7 + 1
		week[next] = append(week[next], Span{0, min(end-MinutesPerDay, MinutesPerDay)})
	}
	for d := range week {
		week[d] = Merge(week[d])
	}
	return week
}

// Merge ordena los tramos y une los que se solapan o se tocan.
func Merge(spans []Span) []Span {
	if len(spans) == 0 {
		return nil
	}
	sorted := append([]Span(nil), spans...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Opens < sorted[j].Opens })
	out := []Span{sorted[0]}
	for _, s := range sorted[1:] {
		last := &out[len(out)-1]
		if s.Opens <= last.Closes {
			last.Closes = max(last.Closes, s.Closes)
			continue
		}
		out = append(out, s)
	}
	return out
}

// Cap deja a lo sumo limit tramos uniendo los vecinos con el hueco más corto. El horario es
// informativo: prefiere mostrar un tramo algo más largo antes que omitir una franja abierta.
func Cap(spans []Span, limit int) []Span {
	out := append([]Span(nil), spans...)
	for len(out) > limit && len(out) > 1 {
		best := 0
		for i := 1; i < len(out)-1; i++ {
			if out[i+1].Opens-out[i].Closes < out[best+1].Opens-out[best].Closes {
				best = i
			}
		}
		out[best].Closes = out[best+1].Closes
		out = append(out[:best+1], out[best+2:]...)
	}
	return out
}

// Weekly es el horario semanal del negocio: la unión de los tramos de todas las personas, por
// día (lunes primero) y apertura. Sin ninguna jornada devuelve una lista vacía: no se sabe.
func Weekly(people []Professional) []Segment {
	out := []Segment{}
	for day := 1; day <= 7; day++ {
		var spans []Span
		for _, p := range people {
			spans = append(spans, p.Week[day]...)
		}
		for _, s := range Cap(Merge(spans), MaxSpansPerDay) {
			out = append(out, Segment{Weekday: day, Span: s})
		}
	}
	return out
}

// ClosedOnHolidays es verdadero solo si hay personas y TODAS tienen activo el calendario de
// festivos; basta una que atienda en festivo para que el local no cierre ese día.
func ClosedOnHolidays(people []Professional) bool {
	if len(people) == 0 {
		return false
	}
	for _, p := range people {
		if !p.ClosesOnHolidays {
			return false
		}
	}
	return true
}

// Day es lo que rige para la fecha civil date («AAAA-MM-DD», día ISO weekday): por persona, la
// excepción de esa fecha manda sobre el festivo y este sobre la jornada semanal, igual que la
// jornada efectiva del profesional (HU-041). El resultado es la unión de quienes trabajan.
func Day(people []Professional, date string, weekday int, holiday bool) []Span {
	var spans []Span
	for _, p := range people {
		switch o, ok := p.Overrides[date]; {
		case ok && o.Closed:
		case ok:
			spans = append(spans, o.Spans...)
		case holiday && p.ClosesOnHolidays:
		default:
			spans = append(spans, p.Week[weekday]...)
		}
	}
	return Cap(Merge(spans), MaxSpansPerDay)
}
