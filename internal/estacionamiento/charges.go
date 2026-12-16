package estacionamiento

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"modulo/kit/sale"
)

// PaymentClosedOutside es un cobro que el comercio cerró como "Cobrado fuera de SALE", como en efectivo.
const PaymentClosedOutside = "payment.closed_outside"

const maxConcept = 40

var (
	ErrNothingDue  = errors.New("no hay nada que cobrar")
	ErrUnknownKind = errors.New("no se sabe qué se cobra")
	ErrLostPaid    = errors.New("ya se cobró el boleto perdido")
)

// Charge es lo que una pantalla pide cobrar: un boleto o un mes de pensión. El monto lo pone el servidor.
type Charge struct {
	Kind   string `json:"kind"`
	Number string `json:"number"`
	// Lost suma el cargo por boleto perdido. Solo lo puede pedir la caseta.
	Lost bool `json:"lost"`
}

type pending struct {
	kind      string
	ticketID  *uuid.UUID
	pensionID *uuid.UUID
	amount    int64
	lost      int64
	fee       int64
	concept   string
}

// Propose calcula el cobro con la tarifa del comercio, se lo propone a SALE y lo guarda sin saldar.
func (s *Service) Propose(ctx context.Context, screen sale.Screen, pass string, install uuid.UUID, charge Charge) (proposalID string, err error) {
	var p pending
	switch {
	case charge.Kind == "ticket":
		p, err = s.ticketCharge(ctx, install, charge.Number, charge.Lost && screen == sale.TeamScreen)
	case charge.Kind == "pension" && !charge.Lost:
		p, err = s.pensionCharge(ctx, install, charge.Number)
	default:
		err = ErrUnknownKind
	}
	if err != nil {
		return "", err
	}
	id := uuid.New()
	proposalID, err = s.sale.ProposeFrom(ctx, screen, sale.Proposal{
		SessionToken: pass, InstallID: install, AmountCents: p.amount, Concept: p.concept,
		Metadata: map[string]string{"charge_id": id.String()},
	})
	if err != nil {
		return "", err
	}
	// Se guarda cuando SALE ya revisó el pase: si no, cualquiera podría llenar la base.
	if _, err := s.db.Exec(ctx, `
		INSERT INTO charges (id, install_id, kind, ticket_id, pension_id, amount_cents, lost_cents, fee_cents, concept, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		id, install, p.kind, p.ticketID, p.pensionID, p.amount, p.lost, p.fee, p.concept, s.now()); err != nil {
		return "", fmt.Errorf("guardar el cobro: %w", err)
	}
	return proposalID, nil
}

func (s *Service) ticketCharge(ctx context.Context, install uuid.UUID, number string, lost bool) (pending, error) {
	ticket, err := s.Find(ctx, install, number)
	if err != nil {
		return pending{}, err
	}
	if lost && ticket.LostPaid {
		return pending{}, ErrLostPaid
	}
	p := pending{kind: "ticket", ticketID: &ticket.ID, amount: ticket.DueCents, fee: ticket.FeeCents}
	if lost {
		tariff, err := s.Tariff(ctx, install)
		if err != nil {
			return pending{}, err
		}
		p.lost = tariff.LostTicketCents
		p.amount += p.lost
	}
	if p.amount == 0 {
		return pending{}, ErrNothingDue
	}
	detail := ticket.StayLabel
	if lost {
		detail = "perdido"
	}
	p.concept = concept("Boleto "+ticket.Number, detail)
	return p, nil
}

func (s *Service) pensionCharge(ctx context.Context, install uuid.UUID, number string) (pending, error) {
	pension, err := s.FindPension(ctx, install, number)
	if err != nil {
		return pending{}, err
	}
	return pending{
		kind: "pension", pensionID: &pension.ID, amount: pension.MonthlyCents,
		concept: concept("Pensión "+pension.Number, "1 mes"),
	}, nil
}

// concept junta lo que se cobra y su detalle, y suelta el detalle si no cabe en lo que acepta SALE.
func concept(what, detail string) string {
	if full := what + " · " + detail; utf8.RuneCountInString(full) <= maxConcept {
		return full
	}
	return what
}

// Settle salda el cobro que propuso el módulo. Si es de una pensión, la alarga un mes; si otro cobro ya
// había cubierto lo mismo, anota cuánto se pagó de más para que el dueño lo devuelva.
func (s *Service) Settle(outside bool) sale.Apply {
	return func(ctx context.Context, tx pgx.Tx, paid sale.Payment) error {
		id, err := uuid.Parse(paid.Metadata["charge_id"])
		if err != nil {
			return nil
		}
		var pointID *uuid.UUID
		var pointName *string
		if paid.Point != nil {
			pointID, pointName = &paid.Point.ID, &paid.Point.Name
		}
		var kind string
		var pensionID *uuid.UUID
		err = tx.QueryRow(ctx, `
			UPDATE charges SET payment_id = $3, settled_at = $4, outside = $5, point_id = $6, point_name = $7
			WHERE id = $1 AND install_id = $2 AND settled_at IS NULL
			RETURNING kind, pension_id`,
			id, paid.InstallID, paid.PaymentID, paid.PaidAt, outside, pointID, pointName).Scan(&kind, &pensionID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("saldar el cobro: %w", err)
		}
		switch {
		case kind == "ticket":
			return markRepeated(ctx, tx, paid.InstallID, id)
		case pensionID == nil:
			s.log.Warn("se pagó el mes de una pensión dada de baja", "charge", id)
			return nil
		default:
			return extendPension(ctx, tx, paid.InstallID, *pensionID, paid.PaidAt)
		}
	}
}

// markRepeated anota lo que este cobro pagó y otro cobro saldado ya cubría, como cuando el conductor paga
// desde su celular y la caseta le cobra al mismo tiempo. Un cobro de tiempo cubre de fee_cents menos su monto
// hasta fee_cents; lo repetido es lo que se encima con lo que cubren los demás.
func markRepeated(ctx context.Context, tx pgx.Tx, install, id uuid.UUID) error {
	// Con el boleto bloqueado, dos pagos que llegan juntos se ven uno al otro.
	if _, err := tx.Exec(ctx, `SELECT FROM tickets WHERE id = (SELECT ticket_id FROM charges WHERE id = $1 AND install_id = $2) FOR UPDATE`,
		id, install); err != nil {
		return fmt.Errorf("bloquear el boleto: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE charges c SET repeated_cents =
			greatest(0, least(c.fee_cents, coalesce((SELECT max(o.fee_cents) FROM charges o WHERE o.ticket_id = c.ticket_id
				AND o.id <> c.id AND o.settled_at IS NOT NULL AND o.amount_cents > o.lost_cents), 0))
				- (c.fee_cents - (c.amount_cents - c.lost_cents))) +
			CASE WHEN c.lost_cents > 0 AND EXISTS (SELECT FROM charges o WHERE o.ticket_id = c.ticket_id AND o.id <> c.id
				AND o.settled_at IS NOT NULL AND o.lost_cents > 0)
			THEN c.lost_cents ELSE 0 END
		WHERE c.id = $1 AND c.install_id = $2`, id, install); err != nil {
		return fmt.Errorf("revisar si el cobro se repitió: %w", err)
	}
	return nil
}

func extendPension(ctx context.Context, tx pgx.Tx, install, pension uuid.UUID, paidAt time.Time) error {
	today := paidAt.In(mexico).Format(time.DateOnly)
	if _, err := tx.Exec(ctx, `
		UPDATE pensions SET paid_through = (greatest(coalesce(paid_through, $3::date), $3::date) + interval '1 month')::date
		WHERE id = $1 AND install_id = $2`, pension, install, today); err != nil {
		return fmt.Errorf("alargar la pensión: %w", err)
	}
	return nil
}
