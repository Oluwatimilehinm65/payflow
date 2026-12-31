-- 1. Allow system accounts (user_id can be NULL for internal treasury/settlement wallets)
ALTER TABLE wallets ALTER COLUMN user_id DROP NOT NULL;

-- Create the System Settlement Wallet for external inflows/outflows
INSERT INTO wallets (id, user_id, currency, balance)
VALUES ('00000000-0000-0000-0000-000000000001', NULL, 'NGN', 0)
ON CONFLICT (id) DO NOTHING;

-- 2. Journal Entries (Parent header grouping balanced debit/credit legs)
CREATE TABLE IF NOT EXISTS journal_entries (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    reference VARCHAR(100) UNIQUE NOT NULL,
    idempotency_key VARCHAR(100) UNIQUE,
    description TEXT NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'SUCCESS',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 3. Double-Entry Ledger Lines (Every journal entry has balanced DEBIT + CREDIT rows)
CREATE TABLE IF NOT EXISTS ledger_entries (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    journal_entry_id UUID NOT NULL REFERENCES journal_entries(id) ON DELETE RESTRICT,
    wallet_id UUID NOT NULL REFERENCES wallets(id) ON DELETE RESTRICT,
    entry_type VARCHAR(10) NOT NULL CHECK (entry_type IN ('DEBIT', 'CREDIT')),
    amount BIGINT NOT NULL CHECK (amount > 0),
    balance_after BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_ledger_journal_id ON ledger_entries(journal_entry_id);
CREATE INDEX IF NOT EXISTS idx_ledger_wallet_id ON ledger_entries(wallet_id);