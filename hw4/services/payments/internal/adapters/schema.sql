CREATE TABLE IF NOT EXISTS accounts (
    user_id numeric(20,0) PRIMARY KEY CHECK (user_id>0 AND user_id<=18446744073709551615),
    balance bigint NOT NULL DEFAULT 0 CHECK (balance>=0 AND balance<=9000000000000000)
);
CREATE TABLE IF NOT EXISTS topups (
    user_id numeric(20,0) NOT NULL REFERENCES accounts(user_id),
    idempotency_key text NOT NULL,
    amount bigint NOT NULL CHECK (amount>0 AND amount<=9000000000000000),
    balance_after bigint NOT NULL CHECK (balance_after>=0 AND balance_after<=9000000000000000),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(user_id,idempotency_key)
);
CREATE TABLE IF NOT EXISTS payments (
    order_id text PRIMARY KEY,
    user_id numeric(20,0) NOT NULL CHECK (user_id>0 AND user_id<=18446744073709551615),
    amount bigint NOT NULL CHECK (amount>0 AND amount<=9000000000000000),
    result text NOT NULL CHECK (result IN ('processing','succeeded','failed')),
    reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((result IN ('processing','succeeded') AND reason='') OR (result='failed' AND reason IN ('account_not_found','insufficient_funds')))
);
