package estacionamiento

import (
	"errors"
	"time"
)

const (
	maxCents      = 1_000_000
	minutesPerDay = 24 * 60
)

var ErrInvalidTariff = errors.New("la tarifa no es válida")

// Tariff es lo que cobra el estacionamiento, en centavos y minutos.
type Tariff struct {
	FirstHourCents  int64 `json:"first_hour_cents"`
	FractionMinutes int64 `json:"fraction_minutes"`
	FractionCents   int64 `json:"fraction_cents"`
	GraceMinutes    int64 `json:"grace_minutes"`
	// DailyCapCents en cero es sin tope.
	DailyCapCents   int64 `json:"daily_cap_cents"`
	LostTicketCents int64 `json:"lost_ticket_cents"`
	ExitMinutes     int64 `json:"exit_minutes"`
}

var DefaultTariff = Tariff{
	FirstHourCents: 3000, FractionMinutes: 15, FractionCents: 800, GraceMinutes: 10,
	DailyCapCents: 25000, LostTicketCents: 20000, ExitMinutes: 15,
}

func (t Tariff) Validate() error {
	inRange := func(v, lo, hi int64) bool { return v >= lo && v <= hi }
	if !inRange(t.FirstHourCents, 0, maxCents) || !inRange(t.FractionCents, 0, maxCents) ||
		!inRange(t.LostTicketCents, 0, maxCents) || !inRange(t.DailyCapCents, 0, maxCents) ||
		!inRange(t.FractionMinutes, 1, 60) || !inRange(t.GraceMinutes, 0, 60) || !inRange(t.ExitMinutes, 1, 60) ||
		(t.DailyCapCents != 0 && t.DailyCapCents < t.FirstHourCents) {
		return ErrInvalidTariff
	}
	return nil
}

// Fee es lo que cuesta estar ese tiempo. Cada minuto empezado cuenta; con tope, cada día empieza otra vez.
// Lo de menos de un milisegundo no cuenta: la base pierde los nanosegundos.
func (t Tariff) Fee(stay time.Duration) int64 {
	minutes := int64((stay.Truncate(time.Millisecond) + time.Minute - 1) / time.Minute)
	if minutes <= t.GraceMinutes {
		return 0
	}
	if t.DailyCapCents == 0 {
		return t.span(minutes)
	}
	fee := minutes / minutesPerDay * t.DailyCapCents
	if rest := minutes % minutesPerDay; rest > 0 {
		fee += min(t.DailyCapCents, t.span(rest))
	}
	return fee
}

func (t Tariff) span(minutes int64) int64 {
	fee := t.FirstHourCents
	if extra := minutes - 60; extra > 0 {
		fee += (extra + t.FractionMinutes - 1) / t.FractionMinutes * t.FractionCents
	}
	return fee
}

// Settled es lo ya cobrado de un boleto: el total, cuánto fue por boleto perdido y cuándo fue el último cobro.
type Settled struct {
	Cents     int64
	LostCents int64
	Last      time.Time
}

// Due es lo que falta pagar ahora. Después de un cobro hay unos minutos para salir sin pagar más.
func (t Tariff) Due(entered, now time.Time, settled Settled) int64 {
	if !settled.Last.IsZero() && !now.After(settled.Last.Add(time.Duration(t.ExitMinutes)*time.Minute)) {
		return 0
	}
	return max(0, t.Fee(now.Sub(entered))-(settled.Cents-settled.LostCents))
}
