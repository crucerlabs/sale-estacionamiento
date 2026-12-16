package estacionamiento

import (
	"testing"
	"time"
)

func TestFeeCobraHoraYFraccion(t *testing.T) {
	tariff := Tariff{
		FirstHourCents: 3000, FractionMinutes: 15, FractionCents: 800, GraceMinutes: 10,
		DailyCapCents: 25000, LostTicketCents: 20000, ExitMinutes: 15,
	}
	for _, c := range []struct {
		name string
		stay time.Duration
		want int64
	}{
		{"recién entró", 0, 0},
		{"dentro de la tolerancia", 10 * time.Minute, 0},
		{"un segundo después de la tolerancia", 10*time.Minute + time.Second, 3000},
		{"la primera hora completa", time.Hour, 3000},
		{"menos de un milisegundo no cuenta", time.Hour + time.Microsecond, 3000},
		{"un minuto de la segunda hora cobra una fracción", time.Hour + time.Minute, 3800},
		{"dos horas y cuarto", 2*time.Hour + 15*time.Minute, 3000 + 5*800},
		{"el tope del día", 20 * time.Hour, 25000},
		{"un día justo", 24 * time.Hour, 25000},
		{"un día y unos minutos empieza otra vez", 24*time.Hour + 5*time.Minute, 25000 + 3000},
		{"dos días y dos horas", 50 * time.Hour, 2*25000 + 3000 + 4*800},
	} {
		if got := tariff.Fee(c.stay); got != c.want {
			t.Errorf("%s: cobró %d, esperaba %d", c.name, got, c.want)
		}
	}
}

func TestFeeSinTopeNoTieneLimite(t *testing.T) {
	tariff := Tariff{FirstHourCents: 3000, FractionMinutes: 30, FractionCents: 1000}
	if got := tariff.Fee(25 * time.Hour); got != 3000+48*1000 {
		t.Errorf("cobró %d", got)
	}
	if got := tariff.Fee(500 * time.Millisecond); got != 3000 {
		t.Errorf("sin tolerancia, medio segundo ya cobra la primera hora: %d", got)
	}
}

func TestDueRestaLoCobradoYDaTiempoParaSalir(t *testing.T) {
	tariff := Tariff{FirstHourCents: 3000, FractionMinutes: 15, FractionCents: 800, ExitMinutes: 15}
	entered := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	paid := entered.Add(2 * time.Hour)
	for _, c := range []struct {
		name    string
		now     time.Time
		settled Settled
		want    int64
	}{
		{"sin pagar", paid, Settled{}, 3000 + 4*800},
		{"pagó y sale a tiempo", paid.Add(15 * time.Minute), Settled{Cents: 6200, Last: paid}, 0},
		{"pagó y se quedó: solo la diferencia", paid.Add(16 * time.Minute), Settled{Cents: 6200, Last: paid}, 2 * 800},
		{"el cargo por boleto perdido no cuenta como tiempo", paid.Add(16 * time.Minute), Settled{Cents: 6200 + 20000, LostCents: 20000, Last: paid}, 2 * 800},
	} {
		if got := tariff.Due(entered, c.now, c.settled); got != c.want {
			t.Errorf("%s: debe %d, esperaba %d", c.name, got, c.want)
		}
	}
}

func TestValidaLaTarifa(t *testing.T) {
	good := DefaultTariff
	if err := good.Validate(); err != nil {
		t.Fatalf("la tarifa de fábrica no pasa: %v", err)
	}
	for name, change := range map[string]func(*Tariff){
		"primera hora negativa":         func(t *Tariff) { t.FirstHourCents = -1 },
		"fracción de cero minutos":      func(t *Tariff) { t.FractionMinutes = 0 },
		"fracción de más de una hora":   func(t *Tariff) { t.FractionMinutes = 61 },
		"tolerancia de más de una hora": func(t *Tariff) { t.GraceMinutes = 61 },
		"tope menor a la primera hora":  func(t *Tariff) { t.DailyCapCents = t.FirstHourCents - 1 },
		"boleto perdido enorme":         func(t *Tariff) { t.LostTicketCents = maxCents + 1 },
		"sin tiempo para salir":         func(t *Tariff) { t.ExitMinutes = 0 },
	} {
		bad := DefaultTariff
		change(&bad)
		if bad.Validate() == nil {
			t.Errorf("%s: la aceptó", name)
		}
	}
}
