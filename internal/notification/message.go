// Package notification tells users what happened to their money. It reacts
// to the events other services publish: nobody calls it.
package notification

import "github.com/google/uuid"

// A Message is an email to one user, about one event.
type Message struct {
	EventID uuid.UUID
	UserID  uuid.UUID
	To      string // the user's address, from Users
	Subject string
	Body    string
}

type PermanentError struct {
	Err error
}

func (e *PermanentError) Error() string { return e.Err.Error() }
func (e *PermanentError) Unwrap() error { return e.Err }

// Permanent marks err as one that retries can't fix.
func Permanent(err error) error {
	return &PermanentError{Err: err}
}
