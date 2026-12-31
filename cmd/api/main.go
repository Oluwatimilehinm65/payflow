package main

import (
	"context"
	"log"
	"net/http"
	"os"

	"github.com/joho/godotenv"
	"github.com/oluwatimilehinm65/payflow/internal/database"
	"github.com/oluwatimilehinm65/payflow/internal/handlers"
)

func main() {
	_ = godotenv.Load()

	ctx := context.Background()
	dbPool, err := database.Connect(ctx)
	if err != nil {
		log.Fatalf("Database startup failed: %v", err)
	}
	defer dbPool.Close()

	walletHandler := handlers.NewWalletHandler(dbPool)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("POST /wallets", walletHandler.CreateWallet)
	mux.HandleFunc("POST /wallets/fund", walletHandler.FundWallet)
	mux.HandleFunc("POST /transfers", walletHandler.Transfer)
	mux.HandleFunc("GET /wallets/{id}/ledger", walletHandler.GetWalletLedger)



	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("Payflow API running on http://localhost:%s", port)
	if err := http.ListenAndServe(":"+port, mux); err != nil {
		log.Fatalf("Server failed: %v", err)
	}
}
