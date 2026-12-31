package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/oluwatimilehinm65/payflow/internal/models"
	"github.com/jackc/pgx/v5/pgxpool"
)

const SystemSettlementWalletID = "00000000-0000-0000-0000-000000000001"

type WalletHandler struct {
	DB *pgxpool.Pool
}

func NewWalletHandler(db *pgxpool.Pool) *WalletHandler {
	return &WalletHandler{DB: db}
}

// CreateWallet creates a new user and provisions an NGN wallet atomically.
func (h *WalletHandler) CreateWallet(w http.ResponseWriter, r *http.Request) {
	var req models.CreateWalletRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request payload"})
		return
	}

	if req.Email == "" || req.FullName == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "email and full_name are required"})
		return
	}
	if req.Currency == "" {
		req.Currency = "NGN"
	}

	ctx := r.Context()
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to start transaction"})
		return
	}
	defer tx.Rollback(ctx)

	var user models.User
	err = tx.QueryRow(ctx,
		`INSERT INTO users (email, full_name) VALUES ($1, $2) RETURNING id, email, full_name, created_at`,
		req.Email, req.FullName,
	).Scan(&user.ID, &user.Email, &user.FullName, &user.CreatedAt)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "user with this email already exists"})
		return
	}

	var wallet models.Wallet
	err = tx.QueryRow(ctx,
		`INSERT INTO wallets (user_id, currency, balance) VALUES ($1, $2, 0) RETURNING id, user_id, currency, balance, created_at, updated_at`,
		user.ID, req.Currency,
	).Scan(&wallet.ID, &wallet.UserID, &wallet.Currency, &wallet.Balance, &wallet.CreatedAt, &wallet.UpdatedAt)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create wallet"})
		return
	}

	if err := tx.Commit(ctx); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to commit transaction"})
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"user":   user,
		"wallet": wallet,
	})
}

// FundWallet credits a user wallet by debiting the System Settlement Wallet,
// recording a balanced journal_entry and two ledger_entries (DEBIT + CREDIT).
func (h *WalletHandler) FundWallet(w http.ResponseWriter, r *http.Request) {
	var req models.FundWalletRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request payload"})
		return
	}

	if req.WalletID == "" || req.Amount <= 0 || req.Reference == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "wallet_id, positive amount (in Kobo), and unique reference are required"})
		return
	}

	ctx := r.Context()
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to start transaction"})
		return
	}
	defer tx.Rollback(ctx)

	// 1. Lock System Settlement Wallet and User Wallet in deterministic order
	firstID, secondID := SystemSettlementWalletID, req.WalletID
	if firstID > secondID {
		firstID, secondID = secondID, firstID
	}

	var dummyBal int64
	if err := tx.QueryRow(ctx, `SELECT balance FROM wallets WHERE id = $1 FOR UPDATE`, firstID).Scan(&dummyBal); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "wallet or system settlement account not found"})
		return
	}
	if err := tx.QueryRow(ctx, `SELECT balance FROM wallets WHERE id = $1 FOR UPDATE`, secondID).Scan(&dummyBal); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "wallet not found"})
		return
	}

	// 2. Debit System Settlement Wallet (external inflow clearing account)
	var sysBalanceAfter int64
	err = tx.QueryRow(ctx,
		`UPDATE wallets SET balance = balance - $1, updated_at = NOW() WHERE id = $2 RETURNING balance`,
		req.Amount, SystemSettlementWalletID,
	).Scan(&sysBalanceAfter)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to debit settlement account"})
		return
	}

	// 3. Credit User Wallet
	var wallet models.Wallet
	err = tx.QueryRow(ctx,
		`UPDATE wallets SET balance = balance + $1, updated_at = NOW() WHERE id = $2 RETURNING id, user_id, currency, balance, created_at, updated_at`,
		req.Amount, req.WalletID,
	).Scan(&wallet.ID, &wallet.UserID, &wallet.Currency, &wallet.Balance, &wallet.CreatedAt, &wallet.UpdatedAt)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "wallet not found"})
		return
	}

	// 4. Create parent Journal Entry
	var journalID string
	err = tx.QueryRow(ctx,
		`INSERT INTO journal_entries (reference, description, status)
		 VALUES ($1, $2, 'SUCCESS') RETURNING id`,
		req.Reference, fmt.Sprintf("External funding for wallet %s", wallet.ID),
	).Scan(&journalID)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": fmt.Sprintf("duplicate or invalid reference: %v", err)})
		return
	}

	// 5. Insert balanced Double-Entry Ledger Lines (DEBIT Settlement + CREDIT User)
	_, err = tx.Exec(ctx,
		`INSERT INTO ledger_entries (journal_entry_id, wallet_id, entry_type, amount, balance_after)
		 VALUES ($1, $2, 'DEBIT', $3, $4)`,
		journalID, SystemSettlementWalletID, req.Amount, sysBalanceAfter,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to record settlement debit entry"})
		return
	}

	_, err = tx.Exec(ctx,
		`INSERT INTO ledger_entries (journal_entry_id, wallet_id, entry_type, amount, balance_after)
		 VALUES ($1, $2, 'CREDIT', $3, $4)`,
		journalID, wallet.ID, req.Amount, wallet.Balance,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to record wallet credit entry"})
		return
	}

	if err := tx.Commit(ctx); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to commit funding"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"journal_entry_id": journalID,
		"wallet":           wallet,
	})
}

// GetWallet fetches a wallet's balance by ID.
func (h *WalletHandler) GetWallet(w http.ResponseWriter, r *http.Request) {
	walletID := r.PathValue("id")
	if walletID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "wallet id is required"})
		return
	}

	var wallet models.Wallet
	err := h.DB.QueryRow(r.Context(),
		`SELECT id, user_id, currency, balance, created_at, updated_at FROM wallets WHERE id = $1`,
		walletID,
	).Scan(&wallet.ID, &wallet.UserID, &wallet.Currency, &wallet.Balance, &wallet.CreatedAt, &wallet.UpdatedAt)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "wallet not found"})
		return
	}

	writeJSON(w, http.StatusOK, wallet)
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

// GetWalletLedger returns all double-entry debit/credit lines and balance snapshots for a wallet.
func (h *WalletHandler) GetWalletLedger(w http.ResponseWriter, r *http.Request) {
	walletID := r.PathValue("id")
	rows, err := h.DB.Query(r.Context(),
		`SELECT le.id, le.journal_entry_id, je.reference, je.description, le.entry_type, le.amount, le.balance_after, le.created_at
		 FROM ledger_entries le
		 JOIN journal_entries je ON je.id = le.journal_entry_id
		 WHERE le.wallet_id = $1
		 ORDER BY le.created_at DESC`,
		walletID,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to query ledger"})
		return
	}
	defer rows.Close()

	var entries []map[string]any
	for rows.Next() {
		var id, journalID, ref, desc, entryType string
		var amount, balanceAfter int64
		var createdAt any
		if err := rows.Scan(&id, &journalID, &ref, &desc, &entryType, &amount, &balanceAfter, &createdAt); err == nil {
			entries = append(entries, map[string]any{
				"id":               id,
				"journal_entry_id": journalID,
				"reference":        ref,
				"description":      desc,
				"entry_type":       entryType,
				"amount":           amount,
				"balance_after":    balanceAfter,
				"created_at":       createdAt,
			})
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"wallet_id": walletID,
		"entries":   entries,
	})
}
