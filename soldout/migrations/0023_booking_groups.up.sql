CREATE TABLE booking_groups (
 id uuid PRIMARY KEY,
 idempotency_key text NOT NULL UNIQUE,
 payload jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
COMMENT ON TABLE booking_groups IS 'booking: неизменяемый результат группового hold и ключ идемпотентности';
