package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/oluwatimilehinm65/payflow/internal/models"
	"github.com/jackc/pgx/v5"
)

// Transfer moves funds atomically between two wallets with row-level locking,
// idempotency keys, and balanced double-entry journal postings.
func (h *WalletHandler) Transfer(w http.ResponseWriter, r *http.Request) {
	idempotencyKey := r.Header.Get("Idempotency-Key")
	if idempotencyKey == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Idempotency-Key header is required"})
		return
	}

	var req models.TransferRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request payload"})
		return
	}

	if req.FromWalletID == "" || req.ToWalletID == "" || req.Amount <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "from_wallet_id, to_wallet_id, and positive amount (in Kobo) are required"})
		return
	}
	if req.FromWalletID == req.ToWalletID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cannot transfer to the same wallet"})
		return
	}

	ctx := r.Context()

	// 1. Idempotency check against journal_entries
	var existingJournalID, existingRef, existingStatus string
	err := h.DB.QueryRow(ctx,
		`SELECT id, reference, status FROM journal_entries WHERE idempotency_key = $1`,
		idempotencyKey,
	).Scan(&existingJournalID, &existingRef, &existingStatus)
	if err == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"message":          "duplicate request ignored (idempotent replay)",
			"journal_entry_id": existingJournalID,
			"reference":        existingRef,
			"status":           existingStatus,
		})
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to verify idempotency key"})
		return
	}

	// 2. Start ACID database transaction
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to begin transaction"})
		return
	}
	defer tx.Rollback(ctx)

	// 3. Lock wallets in deterministic UUID order to prevent deadlocks
	firstID, secondID := req.FromWalletID, req.ToWalletID
	if firstID > secondID {
		firstID, secondID = secondID, firstID
	}

	var firstBal, secondBal int64
	if err := tx.QueryRow(ctx, `SELECT balance FROM wallets WHERE id = $1 FOR UPDATE`, firstID).Scan(&firstBal); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "one or both wallets not found"})
		return
	}
	if err := tx.QueryRow(ctx, `SELECT balance FROM wallets WHERE id = $1 FOR UPDATE`, secondID).Scan(&secondBal); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "one or both wallets not found"})
		return
	}

	senderBalance := firstBal
	if req.FromWalletID != firstID {
		senderBalance = secondBal
	}

	// 4. Enforce sufficient funds
	if senderBalance < req.Amount {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "insufficient funds"})
		return
	}

	// 5. Debit sender and credit receiver, capturing exact post-transaction balances
	var senderBalanceAfter, receiverBalanceAfter int64
	err = tx.QueryRow(ctx,
		`UPDATE wallets SET balance = balance - $1, updated_at = NOW() WHERE id = $2 RETURNING balance`,
		req.Amount, req.FromWalletID,
	).Scan(&senderBalanceAfter)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to debit sender wallet"})
		return
	}

	err = tx.QueryRow(ctx,
		`UPDATE wallets SET balance = balance + $1, updated_at = NOW() WHERE id = $2 RETURNING balance`,
		req.Amount, req.ToWalletID,
	).Scan(&receiverBalanceAfter)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to credit receiver wallet"})
		return
	}

	// 6. Insert parent Journal Entry
	reference := fmt.Sprintf("TRF-%s", idempotencyKey)
	var journalID string
	err = tx.QueryRow(ctx,
		`INSERT INTO journal_entries (reference, idempotency_key, description, status)
		 VALUES ($1, $2, $3, 'SUCCESS') RETURNING id`,
		reference, idempotencyKey, fmt.Sprintf("P2P transfer from %s to %s", req.FromWalletID, req.ToWalletID),
	).Scan(&journalID)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "concurrent duplicate idempotency key"})
		return
	}

	// 7. Insert balanced Double-Entry Ledger Lines (DEBIT Sender + CREDIT Receiver)
	_, err = tx.Exec(ctx,
		`INSERT INTO ledger_entries (journal_entry_id, wallet_id, entry_type, amount, balance_after)
		 VALUES ($1, $2, 'DEBIT', $3, $4)`,
		journalID, req.FromWalletID, req.Amount, senderBalanceAfter,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to record sender debit entry"})
		return
	}

	_, err = tx.Exec(ctx,
		`INSERT INTO ledger_entries (journal_entry_id, wallet_id, entry_type, amount, balance_after)
		 VALUES ($1, $2, 'CREDIT', $3, $4)`,
		journalID, req.ToWalletID, req.Amount, receiverBalanceAfter,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to record receiver credit entry"})
		return
	}

	// 8. Commit all changes atomically
	if err := tx.Commit(ctx); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to commit transfer"})
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"message":          "transfer successful",
		"journal_entry_id": journalID,
		"reference":        reference,
		"amount":           req.Amount,
		"sender_balance":   senderBalanceAfter,
		"receiver_balance": receiverBalanceAfter,
	})
}
