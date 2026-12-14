package transfer

import (
	"net/http"
	"regexp"

	"github.com/google/uuid"
	"github.com/prajat/go-payments-backend/internal/platform/apperr"
	"github.com/prajat/go-payments-backend/internal/platform/httpx"
	"github.com/prajat/go-payments-backend/internal/platform/idempotency"
)

// Hanlder serves the transfer API. It's asynchronus: a new transfer gets a
// 202 Accepted at once, and a URL to follow it.
type Handler struct {
	store *Store
	wake  func()
}

// NewHandler returns a Handler for store.
func NewHandler(store *Store, wake func()) *Handler {
	return &Handler{store: store, wake: wake}
}

// Register adds the ytansfer routes to mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.Handle("POST /v1/transfers", httpx.HandlerFunc(h.create))
	mux.Handle("GET /v1/transfers/{id}", httpx.HandlerFunc(h.get))
}

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

func (h *Handler) create(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		From     string `json:"from"`
		To       string `json:"to"`
		Amount   int64  `json:"amount"`
		Currency string `json:"currency"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	key := r.Header.Get(idempotency.KeyHeader)
	if key == "" || len(key) > 255 {
		return idempotency.ErrKeyRequired
	}
	// Only what we can check alone: the rest is the wallet's call.
	var v apperr.ValidationError
	from, err := uuid.Parse(req.From)
	if err != nil {
		v.Add("from", "must be a wallet ID")
	}
	to, err := uuid.Parse(req.To)
	if err != nil {
		v.Add("to", "must be a wallet ID")
	} else if to == from {
		v.Add("to", "must be a diferent wallet")
	}
	if req.Amount <= 0 {
		v.Add("amount", "must be a positive number of minor units")
	}
	if !currencyCode.MatchString(req.Currency) {
		v.Add("currency", "must be three-letter ISO 4217 code, like USD")
	}
	if err := v.Err(); err != nil {
		return err
	}

	return nil
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) error {

	return nil
}
