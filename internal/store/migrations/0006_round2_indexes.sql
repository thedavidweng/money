CREATE INDEX IF NOT EXISTS idx_transactions_active_list
ON transactions (date DESC, pending DESC, id ASC)
WHERE removed = 0;

CREATE INDEX IF NOT EXISTS idx_transactions_active_account_list
ON transactions (account_id, date DESC, pending DESC, id ASC)
WHERE removed = 0;
