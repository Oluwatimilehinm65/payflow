package models

import "time"

type User struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	FullName  string    `json:"full_name"`
	CreatedAt time.Time `json:"created_at"`
}

type Wallet struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	Currency  string    `json:"currency"`
	Balance   int64     `json:"balance"` // Stored strictly in Kobo
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Transaction struct {
	ID             string    `json:"id"`
	WalletID       string    `json:"wallet_id"`
	Type           string    `json:"type"` // CREDIT or DEBIT
	Amount         int64     `json:"amount"`
	Reference      string    `json:"reference"`
	IdempotencyKey *string   `json:"idempotency_key,omitempty"`
	Status         string    `json:"status"`
	CreatedAt      time.Time `json:"created_at"`
}

type CreateWalletRequest struct {
	Email    string `json:"email"`
	FullName string `json:"full_name"`
	Currency string `json:"currency"`
}

type FundWalletRequest struct {
	WalletID  string `json:"wallet_id"`
	Amount    int64  `json:"amount"` // In Kobo (e.g., 500000 = ₦5,000)
	Reference string `json:"reference"`
}

type TransferRequest struct {
	FromWalletID string `json:"from_wallet_id"`
	ToWalletID   string `json:"to_wallet_id"`
	Amount       int64  `json:"amount"` // In Kobo
}
