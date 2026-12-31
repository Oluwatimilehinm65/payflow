package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"	
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"github.com/oluwatimilehinm65/payflow/internal/database"
)

func TestConcurrentTransfers_NoDoubleSpend(t *testing.T) {
	// Load .env from project root (two directories up from internal/handlers)
	_ = godotenv.Load("../../.env")

	ctx := context.Background()
	dbPool, err := database.Connect(ctx)
	if err != nil {
		t.Fatalf("failed to connect to test database: %v", err)
	}
	defer dbPool.Close()

	h := NewWalletHandler(dbPool)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /wallets", h.CreateWallet)
	mux.HandleFunc("POST /wallets/fund", h.FundWallet)
	mux.HandleFunc("POST /transfers", h.Transfer)

	// 1. Create unique sender and receiver wallets for this test run
	ts := time.Now().UnixNano()
	senderID := createTestWallet(t, mux, fmt.Sprintf("sender_%d@payflow.test", ts), "Test Sender")
	receiverID := createTestWallet(t, mux, fmt.Sprintf("receiver_%d@payflow.test", ts), "Test Receiver")

	// 2. Fund sender with 500,000 Kobo (₦5,000)
	fundBody := fmt.Sprintf(`{"wallet_id":%q,"amount":500000,"reference":"FUND-%d"}`, senderID, ts)
	fundReq := httptest.NewRequest(http.MethodPost, "/wallets/fund", bytes.NewBufferString(fundBody))
	fundRec := httptest.NewRecorder()
	mux.ServeHTTP(fundRec, fundReq)
	if fundRec.Code != http.StatusOK {
		t.Fatalf("expected 200 funding wallet, got %d: %s", fundRec.Code, fundRec.Body.String())
	}

	// 3. Fire 10 simultaneous ₦1,000 (100,000 Kobo) transfers using sync.WaitGroup
	const totalRequests = 10
	const transferAmount int64 = 100000

	var wg sync.WaitGroup
	var successCount int32
	var insufficientCount int32

	// Start gate so all 10 goroutines hit the database at the exact same instant
	startGate := make(chan struct{})

	for i := 0; i < totalRequests; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startGate

			payload := fmt.Sprintf(`{"from_wallet_id":%q,"to_wallet_id":%q,"amount":%d}`, senderID, receiverID, transferAmount)
			req := httptest.NewRequest(http.MethodPost, "/transfers", bytes.NewBufferString(payload))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", fmt.Sprintf("race-%d-%d", ts, idx))

			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			switch rec.Code {
			case http.StatusCreated:
				atomic.AddInt32(&successCount, 1)
			case http.StatusUnprocessableEntity:
				atomic.AddInt32(&insufficientCount, 1)
			default:
				t.Errorf("unexpected HTTP status %d: %s", rec.Code, rec.Body.String())
			}
		}(i)
	}

	// Release all 10 goroutines simultaneously
	close(startGate)
	wg.Wait()

	// 4. Assert exact financial integrity
	if successCount != 5 {
		t.Errorf("expected exactly 5 successful transfers, got %d", successCount)
	}
	if insufficientCount != 5 {
		t.Errorf("expected exactly 5 rejected transfers (insufficient funds), got %d", insufficientCount)
	}

	var finalSenderBal, finalReceiverBal int64
	_ = dbPool.QueryRow(ctx, `SELECT balance FROM wallets WHERE id = $1`, senderID).Scan(&finalSenderBal)
	_ = dbPool.QueryRow(ctx, `SELECT balance FROM wallets WHERE id = $1`, receiverID).Scan(&finalReceiverBal)

	if finalSenderBal != 0 {
		t.Errorf("expected sender final balance to be 0 Kobo, got %d", finalSenderBal)
	}
	if finalReceiverBal != 500000 {
		t.Errorf("expected receiver final balance to be 500000 Kobo, got %d", finalReceiverBal)
	}

	t.Logf("SUCCESS: 5/10 transfers approved, 5/10 blocked | Sender Balance: %d | Receiver Balance: %d", finalSenderBal, finalReceiverBal)
}

func createTestWallet(t *testing.T, handler http.Handler, email, name string) string {
	t.Helper()
	body := fmt.Sprintf(`{"email":%q,"full_name":%q}`, email, name)
	req := httptest.NewRequest(http.MethodPost, "/wallets", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("failed to create test wallet: %d %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Wallet struct {
			ID string `json:"id"`
		} `json:"wallet"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode wallet response: %v", err)
	}
	return resp.Wallet.ID
}