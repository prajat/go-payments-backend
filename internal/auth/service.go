// Package auth is the auth service: users, passwords, and the tokens that
// prove who a request comes from.
package auth

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prajat/go-payments-backend/internal/auth/authdb"
	"github.com/prajat/go-payments-backend/internal/platform/apperr"
)

// Errors clients see. Login and refresh failures say as little as possible.
var (
	ErrEmailTaken          = fmt.Errorf("%w: email already registered", apperr.ErrConflict)
	ErrInvalidCredentials  = fmt.Errorf("%w: invalid email or password", apperr.ErrUnauthenticated)
	ErrInvalidRefreshToken = fmt.Errorf("%w: invalid refresh token", apperr.ErrUnauthenticated)
	ErrUserNotFound        = fmt.Errorf("user %w", apperr.ErrNotFound)
)

// User is a registered user. it has no password hash on purpose: nothing
// outside this package ever needs it.
type User struct {
	ID        uuid.UUID
	Email     string
	CreatedAt time.Time
}

func toUser(u authdb.User) User {
	return User{ID: u.ID, Email: u.Email, CreatedAt: u.CreatedAt}
}

// Tokens are what a login or a refresh returns.
type Tokens struct {
	Access    string        // a JWT, for every request
	ExpiresIn time.Duration // how long Access lasts
	Refresh   string        // opaque, used once, to get the next Tokens
}

// Service is the auth service's business logic. Its queries are simple, so it
// uses the generated code directly, without  a store in between.
type Service struct {
	pool       *pgxpool.Pool
	q          *authdb.Queries
	signer     *Signer
	refreshTTL time.Duration
	dummyHash  string
}
