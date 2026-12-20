CREATE TABLE IF NOT EXISTS orders (
    id text PRIMARY KEY,
    user_id numeric(20,0) NOT NULL CHECK (user_id>0 AND user_id<=18446744073709551615),
    amount bigint NOT NULL CHECK (amount>0 AND amount<=9000000000000000),
    description text NOT NULL CHECK (length(trim(description))>0 AND octet_length(description)<=2000),
    status text NOT NULL CHECK (status IN ('NEW','FINISHED','CANCELLED')),
    reason text NOT NULL DEFAULT '',
    idempotency_key text NOT NULL,
    created_at timestamptz NOT NULL,
    UNIQUE(user_id,idempotency_key),
    CHECK ((status IN ('NEW','FINISHED') AND reason='') OR (status='CANCELLED' AND reason IN ('account_not_found','insufficient_funds')))
);
CREATE INDEX IF NOT EXISTS orders_by_user ON orders(user_id,created_at,id);
