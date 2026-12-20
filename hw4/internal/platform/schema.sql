CREATE TABLE IF NOT EXISTS outbox (
    message_id text PRIMARY KEY,
    payload jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz,
    attempts integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    last_error text NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS outbox_pending ON outbox(next_attempt_at,created_at) WHERE published_at IS NULL;

CREATE TABLE IF NOT EXISTS inbox (
    message_id text PRIMARY KEY,
    payload jsonb NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now(),
    processed_at timestamptz,
    rejected_at timestamptz,
    last_error text NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS inbox_pending ON inbox(received_at) WHERE processed_at IS NULL AND rejected_at IS NULL;
