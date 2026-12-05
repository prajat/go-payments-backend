package wallet_test

import (
	"os"
	"testing"

	"github.com/prajat/go-payments-backend/internal/platform/postgres"
	"github.com/prajat/go-payments-backend/internal/wallet"
)

// newStore connects to the database in WALLET_TEST_DATABASE_URL. without it the
// test is skipped, so go test ./... still passes on a machine without Docker.
func newStore(t *testing.T) *wallet.Store {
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
	return wallet.NewStore(pool)
}
