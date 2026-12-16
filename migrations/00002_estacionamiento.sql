-- +goose Up
CREATE TABLE parking_settings (
    install_id uuid PRIMARY KEY,
    first_hour_cents bigint NOT NULL CHECK (first_hour_cents >= 0),
    fraction_minutes bigint NOT NULL CHECK (fraction_minutes BETWEEN 1 AND 60),
    fraction_cents bigint NOT NULL CHECK (fraction_cents >= 0),
    grace_minutes bigint NOT NULL CHECK (grace_minutes BETWEEN 0 AND 60),
    daily_cap_cents bigint NOT NULL CHECK (daily_cap_cents >= 0),
    lost_ticket_cents bigint NOT NULL CHECK (lost_ticket_cents >= 0),
    exit_minutes bigint NOT NULL CHECK (exit_minutes BETWEEN 1 AND 60)
);

-- Sin placas ni nombres: el boleto de papel es lo único que reconoce el carro.
CREATE TABLE tickets (
    id uuid PRIMARY KEY,
    install_id uuid NOT NULL,
    number text NOT NULL,
    entered_at timestamptz NOT NULL,
    entry_point_id uuid NOT NULL,
    entry_point_name text NOT NULL,
    entry_member text NOT NULL,
    exited_at timestamptz,
    exit_member text,
    CHECK ((exited_at IS NULL) = (exit_member IS NULL))
);
CREATE UNIQUE INDEX tickets_inside ON tickets (install_id, number) WHERE exited_at IS NULL;
CREATE INDEX tickets_entered ON tickets (install_id, entered_at);
CREATE INDEX tickets_exited ON tickets (install_id, exited_at) WHERE exited_at IS NOT NULL;

CREATE TABLE pensions (
    id uuid PRIMARY KEY,
    install_id uuid NOT NULL,
    number text NOT NULL,
    monthly_cents bigint NOT NULL CHECK (monthly_cents > 0),
    paid_through date,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (install_id, number)
);

-- Un cobro solo cuenta cuando SALE dice que se pagó o que se cobró fuera de SALE.
CREATE TABLE charges (
    id uuid PRIMARY KEY,
    install_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('ticket', 'pension')),
    ticket_id uuid REFERENCES tickets (id),
    pension_id uuid REFERENCES pensions (id) ON DELETE SET NULL,
    amount_cents bigint NOT NULL CHECK (amount_cents > 0),
    lost_cents bigint NOT NULL DEFAULT 0 CHECK (lost_cents BETWEEN 0 AND amount_cents),
    -- Lo que costaba todo el tiempo dentro al proponer: dice si otro cobro ya lo había cubierto.
    fee_cents bigint NOT NULL DEFAULT 0 CHECK (fee_cents >= 0),
    -- Lo que se pagó dos veces porque otro cobro ya lo cubría: el dueño lo devuelve.
    repeated_cents bigint NOT NULL DEFAULT 0 CHECK (repeated_cents BETWEEN 0 AND amount_cents),
    concept text NOT NULL,
    created_at timestamptz NOT NULL,
    payment_id uuid UNIQUE,
    settled_at timestamptz,
    outside boolean NOT NULL DEFAULT false,
    point_id uuid,
    point_name text,
    CHECK ((payment_id IS NULL) = (settled_at IS NULL)),
    CHECK (kind = 'pension' OR ticket_id IS NOT NULL)
);
CREATE INDEX charges_ticket ON charges (ticket_id) WHERE settled_at IS NOT NULL;
CREATE INDEX charges_settled ON charges (install_id, settled_at) WHERE settled_at IS NOT NULL;

-- +goose Down
DROP TABLE charges;
DROP TABLE pensions;
DROP TABLE tickets;
DROP TABLE parking_settings;
