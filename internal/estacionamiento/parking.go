// Package estacionamiento cobra boletos por hora y pensiones de un estacionamiento, con CoDi o en efectivo.
package estacionamiento

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // La imagen del servidor no trae zonas horarias.

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"modulo/kit/sale"
)

const maxInside = 500

var (
	ErrInvalidNumber = errors.New("el número no es válido")
	ErrNotInside     = errors.New("no hay un carro dentro con ese boleto")
	ErrAlreadyInside = errors.New("ese boleto ya está dentro")
	ErrStillOwes     = errors.New("el boleto todavía debe")

	validNumber = regexp.MustCompile(`^[A-Z0-9-]{1,20}$`)
	mexico      = mustLoad("America/Mexico_City")
)

func mustLoad(name string) *time.Location {
	location, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return location
}

type Service struct {
	db      *pgxpool.Pool
	sale    *sale.Client
	origins sale.Origins
	log     *slog.Logger
	now     func() time.Time
}

func New(db *pgxpool.Pool, client *sale.Client, origins sale.Origins, log *slog.Logger) *Service {
	return &Service{db: db, sale: client, origins: origins, log: log, now: time.Now}
}

// SetClock cambia la hora del servicio, para probar estancias largas sin esperar.
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// NormalizeNumber acepta lo que escribe una persona o un lector de códigos: sin espacios y en mayúsculas.
func NormalizeNumber(raw string) (string, error) {
	number := strings.ToUpper(strings.TrimSpace(raw))
	if !validNumber.MatchString(number) {
		return "", ErrInvalidNumber
	}
	return number, nil
}

func (s *Service) Tariff(ctx context.Context, install uuid.UUID) (Tariff, error) {
	t := DefaultTariff
	err := s.db.QueryRow(ctx, `
		SELECT first_hour_cents, fraction_minutes, fraction_cents, grace_minutes, daily_cap_cents, lost_ticket_cents, exit_minutes
		FROM parking_settings WHERE install_id = $1`, install).
		Scan(&t.FirstHourCents, &t.FractionMinutes, &t.FractionCents, &t.GraceMinutes, &t.DailyCapCents, &t.LostTicketCents, &t.ExitMinutes)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultTariff, nil
	}
	if err != nil {
		return Tariff{}, fmt.Errorf("leer la tarifa: %w", err)
	}
	return t, nil
}

func (s *Service) SetTariff(ctx context.Context, install uuid.UUID, t Tariff) error {
	if err := t.Validate(); err != nil {
		return err
	}
	if _, err := s.db.Exec(ctx, `
		INSERT INTO parking_settings (install_id, first_hour_cents, fraction_minutes, fraction_cents, grace_minutes, daily_cap_cents, lost_ticket_cents, exit_minutes)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (install_id) DO UPDATE SET first_hour_cents = excluded.first_hour_cents, fraction_minutes = excluded.fraction_minutes,
			fraction_cents = excluded.fraction_cents, grace_minutes = excluded.grace_minutes, daily_cap_cents = excluded.daily_cap_cents,
			lost_ticket_cents = excluded.lost_ticket_cents, exit_minutes = excluded.exit_minutes`,
		install, t.FirstHourCents, t.FractionMinutes, t.FractionCents, t.GraceMinutes, t.DailyCapCents, t.LostTicketCents, t.ExitMinutes); err != nil {
		return fmt.Errorf("guardar la tarifa: %w", err)
	}
	return nil
}

// Ticket es un boleto que sigue dentro, con lo que debe en este momento.
type Ticket struct {
	ID           uuid.UUID `json:"-"`
	Number       string    `json:"number"`
	EnteredAt    time.Time `json:"-"`
	EnteredLabel string    `json:"entered_label"`
	StayLabel    string    `json:"stay_label"`
	DueCents     int64     `json:"due_cents"`
	PaidCents    int64     `json:"paid_cents"`
	// LostPaid dice que ya se cobró el boleto perdido: no se cobra otra vez.
	LostPaid bool `json:"lost_paid"`
	// FeeCents es lo que cuesta todo el tiempo dentro, sin restar lo pagado.
	FeeCents int64 `json:"-"`
	// ExitByLabel es hasta qué hora puede salir sin pagar más; vacío si no ha pagado.
	ExitByLabel string `json:"exit_by_label,omitempty"`
}

// Enter registra la entrada de un boleto en la caseta donde se abrió la pantalla.
func (s *Service) Enter(ctx context.Context, team sale.Team, raw string) (Ticket, error) {
	number, err := NormalizeNumber(raw)
	if err != nil {
		return Ticket{}, err
	}
	now := s.now()
	_, err = s.db.Exec(ctx, `
		INSERT INTO tickets (id, install_id, number, entered_at, entry_point_id, entry_point_name, entry_member)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		uuid.New(), team.InstallID, number, now, team.Point.ID, team.Point.Name, team.Member.ID)
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return Ticket{}, ErrAlreadyInside
	}
	if err != nil {
		return Ticket{}, fmt.Errorf("registrar la entrada: %w", err)
	}
	return Ticket{Number: number, EnteredAt: now, EnteredLabel: clock(now), StayLabel: stayLabel(0)}, nil
}

const insideQuery = `
	SELECT t.id, t.number, t.entered_at, coalesce(sum(c.amount_cents), 0)::bigint, coalesce(sum(c.lost_cents), 0)::bigint, max(c.settled_at)
	FROM tickets t LEFT JOIN charges c ON c.ticket_id = t.id AND c.settled_at IS NOT NULL
	WHERE t.install_id = $1 AND t.exited_at IS NULL`

// Find busca un boleto que sigue dentro.
func (s *Service) Find(ctx context.Context, install uuid.UUID, raw string) (Ticket, error) {
	number, err := NormalizeNumber(raw)
	if err != nil {
		return Ticket{}, err
	}
	tariff, err := s.Tariff(ctx, install)
	if err != nil {
		return Ticket{}, err
	}
	rows, err := s.db.Query(ctx, insideQuery+` AND t.number = $2 GROUP BY t.id`, install, number)
	if err != nil {
		return Ticket{}, fmt.Errorf("buscar el boleto: %w", err)
	}
	tickets, err := s.collect(rows, tariff)
	if err != nil {
		return Ticket{}, err
	}
	if len(tickets) == 0 {
		return Ticket{}, ErrNotInside
	}
	return tickets[0], nil
}

// Inside son los boletos que siguen dentro, del que entró primero al último. Con point, solo los que entraron por ese QR.
func (s *Service) Inside(ctx context.Context, install uuid.UUID, point *uuid.UUID) ([]Ticket, error) {
	tariff, err := s.Tariff(ctx, install)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, insideQuery+` AND ($3::uuid IS NULL OR t.entry_point_id = $3) GROUP BY t.id ORDER BY t.entered_at LIMIT $2`,
		install, maxInside, point)
	if err != nil {
		return nil, fmt.Errorf("leer los boletos dentro: %w", err)
	}
	return s.collect(rows, tariff)
}

func (s *Service) collect(rows pgx.Rows, tariff Tariff) ([]Ticket, error) {
	now := s.now()
	tickets := []Ticket{}
	for rows.Next() {
		var t Ticket
		var settled Settled
		var last *time.Time
		if err := rows.Scan(&t.ID, &t.Number, &t.EnteredAt, &settled.Cents, &settled.LostCents, &last); err != nil {
			return nil, fmt.Errorf("leer un boleto: %w", err)
		}
		if last != nil {
			settled.Last = *last
		}
		t.EnteredLabel, t.StayLabel = clock(t.EnteredAt), stayLabel(now.Sub(t.EnteredAt))
		t.DueCents, t.PaidCents = tariff.Due(t.EnteredAt, now, settled), settled.Cents
		t.LostPaid, t.FeeCents = settled.LostCents > 0, tariff.Fee(now.Sub(t.EnteredAt))
		if exitBy := settled.Last.Add(time.Duration(tariff.ExitMinutes) * time.Minute); last != nil && !now.After(exitBy) {
			t.ExitByLabel = clock(exitBy)
		}
		tickets = append(tickets, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("leer los boletos: %w", err)
	}
	return tickets, nil
}

// Exit registra la salida, solo si el boleto ya no debe nada.
func (s *Service) Exit(ctx context.Context, team sale.Team, raw string) (Ticket, error) {
	ticket, err := s.Find(ctx, team.InstallID, raw)
	if err != nil {
		return Ticket{}, err
	}
	if ticket.DueCents > 0 {
		return ticket, ErrStillOwes
	}
	if _, err := s.db.Exec(ctx, `UPDATE tickets SET exited_at = $3, exit_member = $4 WHERE id = $1 AND install_id = $2 AND exited_at IS NULL`,
		ticket.ID, team.InstallID, s.now(), team.Member.ID); err != nil {
		return Ticket{}, fmt.Errorf("registrar la salida: %w", err)
	}
	return ticket, nil
}

// ownerMember es quien aparece como responsable cuando el dueño cierra un boleto.
const ownerMember = "dueño"

// Close da por salido un boleto sin cobrarlo, como uno cuyo carro se fue sin registrar la salida. Solo el dueño.
func (s *Service) Close(ctx context.Context, install uuid.UUID, raw string) error {
	number, err := NormalizeNumber(raw)
	if err != nil {
		return err
	}
	tag, err := s.db.Exec(ctx, `UPDATE tickets SET exited_at = $3, exit_member = $4 WHERE install_id = $1 AND number = $2 AND exited_at IS NULL`,
		install, number, s.now(), ownerMember)
	if err != nil {
		return fmt.Errorf("cerrar el boleto: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotInside
	}
	return nil
}

func clock(t time.Time) string { return t.In(mexico).Format("15:04") }

func stayLabel(stay time.Duration) string {
	minutes := int64(stay / time.Minute)
	if minutes < 60 {
		return fmt.Sprintf("%d min", minutes)
	}
	return fmt.Sprintf("%d h %d min", minutes/60, minutes%60)
}

// pesos da formato a centavos como los lee una persona: $1,234.50.
func pesos(cents int64) string {
	whole, rest := cents/100, cents%100
	digits := fmt.Sprint(whole)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return fmt.Sprintf("$%s.%02d", digits, rest)
}
