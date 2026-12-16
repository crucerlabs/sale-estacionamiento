package estacionamiento

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Day es el corte de hoy, en la hora del centro de México.
type Day struct {
	Entries       int64 `json:"entries"`
	Exits         int64 `json:"exits"`
	Inside        int64 `json:"inside"`
	CodiCents     int64 `json:"codi_cents"`
	OutsideCents  int64 `json:"outside_cents"`
	PensionsCents int64 `json:"pensions_cents"`
	// RepeatedCents es lo que se pagó dos veces y hay que devolver.
	RepeatedCents int64   `json:"repeated_cents"`
	Booths        []Booth `json:"booths"`
}

// Booth es lo cobrado en un QR, como una caseta.
type Booth struct {
	Name         string `json:"name"`
	CodiCents    int64  `json:"codi_cents"`
	OutsideCents int64  `json:"outside_cents"`
}

func (s *Service) Today(ctx context.Context, install uuid.UUID) (Day, error) {
	start := startOfDay(s.now())
	end := start.AddDate(0, 0, 1)
	var day Day
	if err := s.db.QueryRow(ctx, `
		SELECT
			count(*) FILTER (WHERE entered_at >= $2 AND entered_at < $3),
			count(*) FILTER (WHERE exited_at >= $2 AND exited_at < $3),
			count(*) FILTER (WHERE exited_at IS NULL)
		FROM tickets WHERE install_id = $1`, install, start, end).Scan(&day.Entries, &day.Exits, &day.Inside); err != nil {
		return Day{}, fmt.Errorf("contar los boletos: %w", err)
	}
	rows, err := s.db.Query(ctx, `
		SELECT coalesce(point_name, 'Sin QR'),
			coalesce(sum(amount_cents) FILTER (WHERE NOT outside), 0)::bigint,
			coalesce(sum(amount_cents) FILTER (WHERE outside), 0)::bigint,
			coalesce(sum(amount_cents) FILTER (WHERE kind = 'pension'), 0)::bigint,
			coalesce(sum(repeated_cents), 0)::bigint
		FROM charges WHERE install_id = $1 AND settled_at >= $2 AND settled_at < $3
		GROUP BY point_id, point_name ORDER BY point_name`, install, start, end)
	if err != nil {
		return Day{}, fmt.Errorf("sumar los cobros: %w", err)
	}
	var booth Booth
	var pensions, repeated int64
	day.Booths = []Booth{}
	_, err = pgx.ForEachRow(rows, []any{&booth.Name, &booth.CodiCents, &booth.OutsideCents, &pensions, &repeated}, func() error {
		day.Booths = append(day.Booths, booth)
		day.CodiCents += booth.CodiCents
		day.OutsideCents += booth.OutsideCents
		day.PensionsCents += pensions
		day.RepeatedCents += repeated
		return nil
	})
	if err != nil {
		return Day{}, fmt.Errorf("leer los cobros: %w", err)
	}
	return day, nil
}

func startOfDay(t time.Time) time.Time {
	local := t.In(mexico)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, mexico)
}
