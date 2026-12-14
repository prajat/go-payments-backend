package wallet

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/prajat/go-payments-backend/internal/platform/apperr"
	"github.com/prajat/go-payments-backend/internal/wallet/walletdb"
)

// HoldsAccount is the system account where held money waits.
const HoldsAccount = "holds"

type (
	Hold       = walletdb.Hold
	HoldStatus = walletdb.HoldStatus
)

const (
	HoldHeld     = walletdb.HoldStatusHeld
	HoldCaptured = walletdb.HoldStatusCaptured
	HoldReleased = walletdb.HoldStatusReleased
)

var (
	ErrWalletFrozen     = apperr.NewRule("wallet_frozen", "wallet is frozen")
	ErrCurrencyMismatch = apperr.NewRule("currency_mismatch", "wallets have different currencies")
	ErrHoldSettled      = apperr.NewRule("hold_settled", "hold was already captured or released")
	ErrHoldNotFound     = fmt.Errorf("hold %w", apperr.ErrNotFound)
)

// Holds sets money aside from a wallet, as hold id. calling it again is safe.
func (s *Service) Hold(ctx context.Context, id, walletID uuid.UUID, amount Money) (Hold, error) {
	var v apperr.ValidationError
	checkAmount(&v, amount.Amount)
	w, err := s.Wallet(ctx, walletID)
	if err != nil {
		return Hold{}, err
	}
	if amount.Currency != w.Currency {
		v.Add("currency", "must match the wallet's currency, "+w.Currency)
	}
	if err := v.Err(); err != nil {
		return Hold{}, err
	}
	if w.Frozen {
		return Hold{}, fmt.Errorf("wallet %s: %w", w.ID, ErrWalletFrozen)
	}
	return s.store.PlaceHold(ctx, id, w, amount.Amount)
}
