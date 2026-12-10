// Package outbox publishes the events a service writes to its outbox table,
// in the same database transaction as the change each event describes.
package outbox

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// A Relay publishes the events in the outbox table to JetStream, oldest
// first, and marks them published. that's two writes again, so a crash in
// between publishes an event twice: delivery is at least once. JetStream
// drops the second copy, because both carry the event's ID as Nats-Msg-Id.
type Relay struct {
	pool      *pgxpool.Pool
	js        jetstream.JetStream
	logger    *slog.Logger
	BatchSize int
	MaxWait   time.Duration // the longest we wait before looking again
}

// NewRelay returns a Relay for the outbox table in pool's database.
func NewRelay(pool *pgxpool.Pool, js jetstream.JetStream, logger *slog.Logger) *Relay {
	return &Relay{pool: pool, js: js, logger: logger, BatchSize: 100, MaxWait: 5 * time.Second}
}

// message is an outbox row, waiting to be published.
type message struct {
	Seq     int64
	EventID uuid.UUID
	Subject string
	Payload []byte
}

// PublishBatch publishes up to BatchSize events, and returns how many.
func (r *Relay) PublishBatch(ctx context.Context) (int, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("outbox: begin: %w", err)
	}
	defer tx.Rollback(ctx)

	// FOR UPDATE locks the rows until we commit. SKIP LOCKED passes over rows
	// another relay has locked, so several instances share the work, and
	// never publish the same rows at the same time.
	rows, _ := tx.Query(ctx, `
		SELECT seq, event_id, subject, payload, trace_context FROM outbox
		WHERE published_at IS NULL
		ORDER BY seq
		LIMIT $1
		FOR UPDATE SKIP LOCKED`, r.BatchSize)
	batch, err := pgx.CollectRows(rows, pgx.RowToStructByPos[message])
	if err != nil {
		return 0, fmt.Errorf("outbox: read: %w", err)
	}

	var published []int64
	var pubErr error
	for _, m := range batch {
		if pubErr = r.publish(ctx, m); pubErr != nil {
			break // stop here, so no event overtakes this one
		}
		published = append(published, m.Seq)
	}
	if len(published) == 0 {
		return 0, pubErr
	}
	// Mark what made it, even when a later event failed.
	_, err = tx.Exec(ctx, `UPDATE outbox SET published_at = now() WHERE seq = ANY($1)`, published)
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		return 0, fmt.Errorf("outbox: mark published: %w", err)
	}
	return len(published), pubErr
}

// publish sends m to JetStream.
func (r *Relay) publish(ctx context.Context, m message) error {
	msg := &nats.Msg{Subject: m.Subject, Data: m.Payload, Header: nats.Header{}}
	if _, err := r.js.PublishMsg(ctx, msg, jetstream.WithMsgID(m.EventID.String())); err != nil {
		return fmt.Errorf("outbox: publish %s: %w", m.EventID, err)
	}
	return nil
}
