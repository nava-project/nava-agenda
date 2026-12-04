package businesshours_test

import (
	"reflect"
	"testing"

	bh "nava-agenda/internal/platform/businesshours"
)

func person(holiday bool, shifts ...bh.Shift) bh.Professional {
	return bh.Professional{Week: bh.Expand(shifts), ClosesOnHolidays: holiday}
}

func TestWeekly_UnionsOverlappingAndTouchingSpans(t *testing.T) {
	a := person(false, bh.Shift{Weekday: 1, StartMinute: 9 * 60, DurationMinutes: 4 * 60})  // 9-13
	b := person(false, bh.Shift{Weekday: 1, StartMinute: 12 * 60, DurationMinutes: 4 * 60}, // 12-16
		bh.Shift{Weekday: 1, StartMinute: 16 * 60, DurationMinutes: 60}) // 16-17 toca el anterior
	c := person(false, bh.Shift{Weekday: 1, StartMinute: 19 * 60, DurationMinutes: 60}) // 19-20 aparte
	got := bh.Weekly([]bh.Professional{a, b, c})
	want := []bh.Segment{{1, bh.Span{540, 1020}}, {1, bh.Span{1140, 1200}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestWeekly_NoShiftsIsEmptyNotClosed(t *testing.T) {
	if got := bh.Weekly([]bh.Professional{person(false)}); got == nil || len(got) != 0 {
		t.Fatalf("got %#v, want empty non-nil list", got)
	}
	if got := bh.Weekly(nil); got == nil || len(got) != 0 {
		t.Fatalf("got %#v, want empty non-nil list", got)
	}
}

func TestExpand_CrossMidnightSpillsToNextDayAndSundayToMonday(t *testing.T) {
	week := bh.Expand([]bh.Shift{{Weekday: 7, StartMinute: 22 * 60, DurationMinutes: 4 * 60}})
	if !reflect.DeepEqual(week[7], []bh.Span{{1320, 1440}}) || !reflect.DeepEqual(week[1], []bh.Span{{0, 120}}) {
		t.Fatalf("domingo %v lunes %v", week[7], week[1])
	}
}

func TestWeekly_CapsAtFourSpansPerDayMergingTheSmallestGaps(t *testing.T) {
	var shifts []bh.Shift
	for _, start := range []int{0, 120, 240, 600, 720, 1000} { // seis tramos de 30 min; el hueco más corto es 90
		shifts = append(shifts, bh.Shift{Weekday: 2, StartMinute: start, DurationMinutes: 30})
	}
	got := bh.Weekly([]bh.Professional{person(false, shifts...)})
	if len(got) != bh.MaxSpansPerDay {
		t.Fatalf("got %d spans, want %d: %v", len(got), bh.MaxSpansPerDay, got)
	}
	if got[0].Opens != 0 || got[len(got)-1].Closes != 1030 {
		t.Fatalf("la unión no debe recortar los extremos: %v", got)
	}
}

func TestClosedOnHolidays_OnlyWhenEveryoneClosesThem(t *testing.T) {
	yes, no := person(true), person(false)
	cases := []struct {
		name   string
		people []bh.Professional
		want   bool
	}{
		{"todos", []bh.Professional{yes, yes}, true},
		{"uno atiende", []bh.Professional{yes, no}, false},
		{"nadie", nil, false},
	}
	for _, c := range cases {
		if got := bh.ClosedOnHolidays(c.people); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDay_OverridesBeatHolidayAndHolidayBeatsWeek(t *testing.T) {
	const date, weekday = "2027-01-11", 1
	shift := bh.Shift{Weekday: weekday, StartMinute: 9 * 60, DurationMinutes: 8 * 60} // 9-17

	t.Run("cierre de todos los que trabajan deja el día vacío", func(t *testing.T) {
		a, b := person(false, shift), person(false, shift)
		closed := bh.Override{Closed: true}
		a.Overrides = map[string]bh.Override{date: closed}
		b.Overrides = map[string]bh.Override{date: closed}
		if got := bh.Day([]bh.Professional{a, b}, date, weekday, false); len(got) != 0 {
			t.Fatalf("got %v, want none", got)
		}
	})
	t.Run("el cierre de uno solo no cierra el local", func(t *testing.T) {
		a, b := person(false, shift), person(false, shift)
		a.Overrides = map[string]bh.Override{date: {Closed: true}}
		if got := bh.Day([]bh.Professional{a, b}, date, weekday, false); !reflect.DeepEqual(got, []bh.Span{{540, 1020}}) {
			t.Fatalf("got %v", got)
		}
	})
	t.Run("la excepción que abre reemplaza la jornada", func(t *testing.T) {
		a := person(false, shift)
		a.Overrides = map[string]bh.Override{date: {Spans: []bh.Span{{600, 660}}}}
		if got := bh.Day([]bh.Professional{a}, date, weekday, false); !reflect.DeepEqual(got, []bh.Span{{600, 660}}) {
			t.Fatalf("got %v", got)
		}
	})
	t.Run("festivo: cierran quienes tienen el calendario activo, atienden los demás", func(t *testing.T) {
		closes, works := person(true, shift), person(false, bh.Shift{Weekday: weekday, StartMinute: 600, DurationMinutes: 120})
		if got := bh.Day([]bh.Professional{closes, works}, date, weekday, true); !reflect.DeepEqual(got, []bh.Span{{600, 720}}) {
			t.Fatalf("got %v, want only the one who works", got)
		}
		if got := bh.Day([]bh.Professional{closes}, date, weekday, true); len(got) != 0 {
			t.Fatalf("todos cierran: got %v", got)
		}
	})
	t.Run("una excepción abierta gana al festivo", func(t *testing.T) {
		a := person(true, shift)
		a.Overrides = map[string]bh.Override{date: {Spans: []bh.Span{{480, 540}}}}
		if got := bh.Day([]bh.Professional{a}, date, weekday, true); !reflect.DeepEqual(got, []bh.Span{{480, 540}}) {
			t.Fatalf("got %v", got)
		}
	})
}
