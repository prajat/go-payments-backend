package wallet

import (
	"fmt"
	"time"

	"github.com/prajat/go-payments-backend/internal/fx"
	"github.com/prajat/go-payments-backend/internal/platform/apperr"
	"github.com/prajat/go-payments-backend/internal/wallet/walletdb"
)

const (
	FXAccount     = "fx"
	FXFeesAccount = "fx_fees"
)

var (
	ErrQuoteNotFound = fmt.Errorf("quote %w", apperr.ErrNotFound)
	ErrQuoteExpired  = apperr.NewRule("quote_expired", "quote expired: ask for a new one")
	ErrQuoteUsed     = apperr.NewRule("quote_used", "quote was already used")
	ErrNoWallet      = apperr.NewRule("wallet_required", "open a wallet in that currency first")
)

type (
	FXQuote = walletdb.FXQuote

	// FX is how a service converts: where rates come from, how long a qoute's
	// price holds, and our fee, in basis points of what the consumer sells.
	FX struct {
		Rates    fx.Provider
		QuoteTTL time.Duration
		FeeBps   int64
	}

	// A QuoteRequest asks the price of selling From for To: either how much of
	// From to sell, or how much of To to buy.
	QuoteRequest struct {
		From       string `json:"from"`
		To         string `json:"to"`
		SellAmount int64  `json:"sell_amount"`
		BuyAmount  int64  `json:"buy_amount"`
	}
)

// WithFX returns a Service that converts between currencies, as cfg says.
func (s *Service) WithFX(cfg FX) *Service {
	c := *s
	c.fx = cfg
	return &c
}
