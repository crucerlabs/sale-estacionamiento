package estacionamiento

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const maxPensions = 1000

var (
	ErrUnknownPension  = errors.New("no hay una pensión con ese número")
	ErrRepeatedPension = errors.New("ya hay una pensión con ese número")
	ErrInvalidPension  = errors.New("la pensión no es válida")
	ErrTooManyPensions = errors.New("ya son demasiadas pensiones")
)

// Pension se reconoce solo por su número: sin nombres ni placas.
type Pension struct {
	ID           uuid.UUID `json:"id"`
	Number       string    `json:"number"`
	MonthlyCents int64     `json:"monthly_cents"`
	// PaidThrough es el último día pagado, como 2027-01-15; vacío si nunca se ha pagado.
	PaidThrough string `json:"paid_through"`
	Current     bool   `json:"current"`
}

const pensionColumns = `id, number, monthly_cents, coalesce(to_char(paid_through, 'YYYY-MM-DD'), '')`

func (s *Service) FindPension(ctx context.Context, install uuid.UUID, raw string) (Pension, error) {
	number, err := NormalizeNumber(raw)
	if err != nil {
		return Pension{}, err
	}
	rows, err := s.db.Query(ctx, `SELECT `+pensionColumns+` FROM pensions WHERE install_id = $1 AND number = $2`, install, number)
	if err != nil {
		return Pension{}, fmt.Errorf("buscar la pensión: %w", err)
	}
	pensions, err := s.collectPensions(rows)
	if err != nil {
		return Pension{}, err
	}
	if len(pensions) == 0 {
		return Pension{}, ErrUnknownPension
	}
	return pensions[0], nil
}

// Pensions son todas las del comercio, por número.
func (s *Service) Pensions(ctx context.Context, install uuid.UUID) ([]Pension, error) {
	rows, err := s.db.Query(ctx, `SELECT `+pensionColumns+` FROM pensions WHERE install_id = $1 ORDER BY number`, install)
	if err != nil {
		return nil, fmt.Errorf("leer las pensiones: %w", err)
	}
	return s.collectPensions(rows)
}

func (s *Service) collectPensions(rows pgx.Rows) ([]Pension, error) {
	today := s.now().In(mexico).Format(time.DateOnly)
	pensions, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (p Pension, err error) {
		err = row.Scan(&p.ID, &p.Number, &p.MonthlyCents, &p.PaidThrough)
		p.Current = p.PaidThrough != "" && p.PaidThrough >= today
		return p, err
	})
	if err != nil {
		return nil, fmt.Errorf("leer una pensión: %w", err)
	}
	return pensions, nil
}

func (s *Service) AddPension(ctx context.Context, install uuid.UUID, raw string, monthlyCents int64) (Pension, error) {
	number, err := NormalizeNumber(raw)
	if err != nil {
		return Pension{}, err
	}
	if monthlyCents < 1 || monthlyCents > maxCents {
		return Pension{}, ErrInvalidPension
	}
	p := Pension{ID: uuid.New(), Number: number, MonthlyCents: monthlyCents}
	tag, err := s.db.Exec(ctx, `
		INSERT INTO pensions (id, install_id, number, monthly_cents)
		SELECT $1, $2, $3, $4 WHERE (SELECT count(*) FROM pensions WHERE install_id = $2) < $5`,
		p.ID, install, number, monthlyCents, maxPensions)
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return Pension{}, ErrRepeatedPension
	}
	if err != nil {
		return Pension{}, fmt.Errorf("dar de alta la pensión: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return Pension{}, ErrTooManyPensions
	}
	return p, nil
}

func (s *Service) SetPensionFee(ctx context.Context, install, id uuid.UUID, monthlyCents int64) error {
	if monthlyCents < 1 || monthlyCents > maxCents {
		return ErrInvalidPension
	}
	tag, err := s.db.Exec(ctx, `UPDATE pensions SET monthly_cents = $3 WHERE id = $1 AND install_id = $2`, id, install, monthlyCents)
	if err != nil {
		return fmt.Errorf("cambiar la cuota: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrUnknownPension
	}
	return nil
}

// RemovePension la da de baja. Sus cobros se quedan en el corte.
func (s *Service) RemovePension(ctx context.Context, install, id uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM pensions WHERE id = $1 AND install_id = $2`, id, install)
	if err != nil {
		return fmt.Errorf("dar de baja la pensión: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrUnknownPension
	}
	return nil
}
