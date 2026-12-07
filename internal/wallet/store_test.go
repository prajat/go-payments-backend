package wallet_test

import (
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prajat/go-payments-backend/internal/platform/postgres"
	"github.com/prajat/go-payments-backend/internal/wallet"
)

// newPool connects to the database in WALLET_TEST_DATABASE_URL. without it the
// test is skipped, so go test ./... still passes on a machine without Docker.
func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("WALLET_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("WALLET_TEST_DATABASE_URL not set, skipping integration test")
	}

	pool, err := postgres.NewPool(t.Context(), dsn, 4)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	t.Cleanup(pool.Close)
	return pool
}

// newStore returns a Store on the test dsatabase.
func newStore(t *testing.T) *wallet.Store {
	t.Helper()
	return wallet.NewStore(newPool(t))
}

// newAccount opens a USD wallet for a new owner, so every test has its own data.
func newAccount(t *testing.T, s *wallet.Store, name string, side wallet.Direction) uuid.UUID {
	t.Helper()
	owner := uuid.New()
	acc, err := s.CreateAccount(t.Context(), wallet.NewAccount{
		Kind:          wallet.KindWallet,
		OwnerID:       &owner,
		Name:          name,
		Currency:      "USD",
		NormalBalance: side,
	})
	if err != nil {
		t.Fatalf("create account %s: %v", name, err)
	}

	return acc.ID
}

// balance returns an account's current balance in cents.
func balance(t *testing.T, s *wallet.Store, id uuid.UUID) int64 {
	t.Helper()
	b, err := s.Balance(t.Context(), id)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	return b.Balance
}
