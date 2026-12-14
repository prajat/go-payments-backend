package transfer

import (
	"context"
	"log/slog"
	"time"
)

// The saga, as data: in each state, the step to run, where success leads,
// and where a rejection leads. A release is retried until it works.
var saga = map[State]struct {
	name           string
	run            func(Wallet, context.Context, Transfer) error
	next, rejected State
}{
	Pending:      {"hold", Wallet.Hold, FundsHeld, Failed},
	FundsHeld:    {"capture", Wallet.Capture, Completed, Compensating},
	Compensating: {"release", Wallet.Release, Reversed, ""},
}

// An Orchestrator drives transfers through the saga, one step at a time.
// Any number can run: claims and versions keep them out of each other's way.
type Orchestrator struct {
	store     *Store
	wallet    Wallet
	logger    *slog.Logger
	wake      chan struct{}
	BatchSize int           // transfers per claim
	Lease     time.Duration // how long a claim lasts: longer than any step
	Poll      time.Duration
	Backoff   time.Duration // the first retry's delay
}

// NewOrchestrator returns an Orchestrator with sensible defaults.
func NewOrchestrator(store *Store, wallet Wallet, logger *slog.Logger) *Orchestrator {
	return &Orchestrator{
		store: store, wallet: wallet, logger: logger, wake: make(chan struct{}, 1),
		BatchSize: 10, Lease: 10 * time.Second, Poll: time.Second, Backoff: time.Second,
	}
}

// Wake tells Run there's a new transfer, without waiting for a poll.
func (o *Orchestrator) Wake() {
	select {
	case o.wake <- struct{}{}:
	default: // a wake-up is already waiting
	}
}
