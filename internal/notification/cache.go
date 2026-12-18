package notification

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
)

// maxCached caps the cache's size: once its full, it starts over.
const maxCached = 10_000

// CachedUsers remembers addresses for a while. A transfer sends two emails,
// and an active user gets many, so most lookups never reach auth. A changed
// address is picked up within ttl.
type CachedUsers struct {
	users Users
	ttl   time.Duration

	mu      sync.Mutex // guard entries: Email is called from many goroutines
	entries map[uuid.UUID]cachedEmail
}

type cachedEmail struct {
	email   string
	expires time.Time
}

func NewCachedUsers(users Users, ttl time.Duration) *CachedUsers {
	return &CachedUsers{users: users, ttl: ttl, entries: make(map[uuid.UUID]cachedEmail)}
}

func (c *CachedUsers) Email(ctx context.Context, id uuid.UUID) (string, error) {
	c.mu.Lock()
	e, ok := c.entries[id]
	c.mu.Unlock()
	if ok && time.Now().Before(e.expires) {
		return e.email, nil
	}
	email, err := c.users.Email(ctx, id)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= maxCached {
		clear(c.entries)
	}
	c.entries[id] = cachedEmail{email: email, expires: time.Now().Add(c.ttl)}
	return email, nil
}
