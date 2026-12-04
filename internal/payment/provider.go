package payment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math/rand/v2"

	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
)

const (
	DeclineToken = "tok_decline"
	FlakyToken   = "tok_flaky"
)

type ChargeRequest struct {
	IdempotencyKey string
	PaymentToken   string
	AmountMinor    int64
	Currency       string
}

type Provider interface {
	Charge(ctx context.Context, req ChargeRequest) (string, error)
	Refund(ctx context.Context, chargeID string, amountMinor int64) error
	Settled(ctx context.Context, chargeID string) (bool, error)
}

type FakeProvider struct {
	FailureRate float64
}

func (p FakeProvider) Charge(_ context.Context, req ChargeRequest) (string, error) {
	switch {
	case req.PaymentToken == DeclineToken:
		return "", sfnerr.New(sfnerr.PaymentDeclined, "card declined for %s", req.IdempotencyKey)
	case req.PaymentToken == FlakyToken && rand.Float64() < p.FailureRate: //nolint:gosec // simulated outage, not security sensitive
		return "", sfnerr.New(sfnerr.PaymentProviderUnavailable, "processor returned 503")
	}
	sum := sha256.Sum256([]byte(req.IdempotencyKey))
	return "ch_" + hex.EncodeToString(sum[:12]), nil
}

func (FakeProvider) Refund(context.Context, string, int64) error {
	return nil
}

func (FakeProvider) Settled(context.Context, string) (bool, error) {
	return true, nil
}
