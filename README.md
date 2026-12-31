## Payflow: Concurrent Fintech Wallet & Double-Entry Ledger API

Payflow is a fault-tolerant backend payment and core ledger API built in Go and PostgreSQL. Engineered around real-world fintech reliability and accounting standards, it guarantees financial data integrity under high concurrency using database row-level locking, deterministic lock ordering, idempotency keys, integer Kobo precision, and true double-entry bookkeeping.

### Key Architectural Decisions

• **True Double-Entry Bookkeeping (journal_entries & ledger_entries)**: Every financial movement creates a parent journal_entry header paired with two balanced ledger_entries (DEBIT and CREDIT legs) and an immutable balance_after audit snapshot. External wallet funding debits a dedicated System Settlement Account (00000000-0000-0000-0000-000000000001) and credits the user's wallet, ensuring total system debits always equal total credits (SUM(DEBIT) == SUM(CREDIT)).  
• **Integer Money Representation (int64 Kobo)**: All monetary amounts and wallet balances are stored strictly in Kobo as BIGINT (int64 in Go), completely eliminating floating-point rounding inaccuracies (float64).  
• **Pessimistic Row-Level Locking (SELECT ... FOR UPDATE)**: All wallet funding and Peer-to-Peer transfers execute inside ACID transactions that lock participating wallet rows before reading balances, preventing race conditions and double-spending.  
• **Deadlock Prevention**: When locking multiple wallets during a transfer or funding operation, locks are always acquired in deterministic lexicographical UUID order (firstID < secondID), eliminating circular wait deadlocks under simultaneous bidirectional requests.  
• **Idempotent API Design**: POST /transfers enforces a required Idempotency-Key header backed by a UNIQUE database constraint on journal_entries. Network retries return the original journal entry safely (200 OK) without duplicating ledger entries or deducting funds twice.

### Tech Stack

• **Language**: Go (net/http standard library router)
• Database: PostgreSQL (pgx/v5 connection pooling)
• Deployment: Docker (Multi-stage Alpine build) + Neon Serverless Postgres

### API Endpoints


1. **Create User & Wallet**

`POST /wallets`  
```
curl -X POST http://localhost:8080/wallets \
  -H "Content-Type: application/json" \
  -d '{"email":"timi@example.com","full_name":"Michael Osunkoya"}'
  ```

2. **Fund Wallet (Double-Entry Settlement Posting)**

`POST /wallets/fund`
```
curl -X POST http://localhost:8080/wallets/fund \
  -H "Content-Type: application/json" \
  -d '{"wallet_id":"<WALLET_UUID>","amount":500000,"reference":"FUND-001"}'
  ```

3. **Get Wallet Balance**

`GET /wallets/{id}`  
`curl http://localhost:8080/wallets/<WALLET_UUID>`

4. **Inspect Double-Entry Ledger Audit Trail**

`GET /wallets/{id}/ledger`  
`curl http://localhost:8080/wallets/<WALLET_UUID>/ledger`

5. **Atomic P2P Transfer (Idempotent)**

`POST /transfers`
```curl -X POST http://localhost:8080/transfers \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: txn-unique-001" \
  -d '{"from_wallet_id":"<SENDER_UUID>","to_wallet_id":"<RECEIVER_UUID>","amount":150000}'
```
### Live API Deployment
**Base URL:** `https://payflow-api-366r.onrender.com` *(Hosted on Render + Neon Serverless Postgres. Allow ~30s for cold-start wake-up on the first request)*

**Quick test:**
```bash
curl https://payflow-api-366r.onrender.com
```


**Concurrency & Accounting Invariant Verification**

The integration test suite (internal/handlers/transfer_test.go) verifies both concurrency safety and accounting accuracy:
1. **Race-Condition Stress Test**: Funds a wallet with ₦5,000 (500,000 Kobo) and launches 10 concurrent goroutines via sync.WaitGroup each attempting to transfer ₦1,000 (100,000 Kobo) simultaneously. Exactly 5 transfers succeed (201 Created), 5 fail (422 Unprocessable Entity), and the final balance equals strictly 0 Kobo.
2. **Zero-Sum Ledger Invariant**: Asserts across the entire ledger_entries table that `SUM(DEBIT) == SUM(CREDIT)`.
Run the test suite with Go's race detector enabled:
`go test -v -race ./...`

### Local Setup

1. **Clone the repository:**
```
git clone https://github.com/Oluwatimilehinm65/payflow.git
cd payflow
```
2. **Set up your PostgreSQL database and apply migrations in order:**
	•`migrations/001_init.sql` 
	• `migrations/002_double_entry.sql`

3. **Create a .env file in the root directory:env**
`DATABASE_URL="postgresql://user:password@host:5432/neondb?sslmode=require"
PORT=8080 `

4. **Start the server:**  
`go run ./cmd/api`
