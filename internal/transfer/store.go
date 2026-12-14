package transfer

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prajat/go-payments-backend/internal/transfer/transferdb"
)

// Store keeps transfers, their history and their events.
type Store struct {
	pool *pgxpool.Pool
	q    *transferdb.Queries
}

// NewStore returns a Store on pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool, q: transferdb.New(pool)}
}

// Create stores a pending transfer, once per idempotency key. if the key was
// used before, it returns that transfer, and false.
func (s *Store) Create(ctx context.Context, nt NewTransfer) (Transfer, bool, error) {
	row, err := s.q.CreateTransfer(ctx, nt)
	if err == nil {
		return fromRow(row), true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Transfer{}, false, fmt.Errorf("create transfer: %w", err)
	}

	return Transfer{}, true, nil
}
