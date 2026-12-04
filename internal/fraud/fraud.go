package fraud

import (
	"context"
	"strings"

	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/order"
	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
)

const UnavailableToken = "tok_fraud_down"

type Output struct {
	Score int `json:"score"`
}

type Handler struct {
	Orders claimcheck.Getter
}

func (h *Handler) Handle(ctx context.Context, in order.SagaInput) (Output, error) {
	o, err := order.Load(ctx, h.Orders, in.Order)
	if err != nil {
		return Output{}, err
	}
	if o.PaymentToken == UnavailableToken {
		return Output{}, sfnerr.New(sfnerr.FraudServiceUnavailable, "fraud provider timed out for %s", o.OrderID)
	}
	return Output{Score: Score(o)}, nil
}

func Score(o order.Order) int {
	score := 10
	if o.TotalMinor() > 50_000 {
		score += 30
	}
	if strings.HasPrefix(o.CustomerID, "fraud") {
		score += 60
	}
	if o.ShippingAddress.Country != "GB" {
		score += 10
	}
	return min(score, 100)
}
