package validate

import (
	"context"

	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/order"
)

type Output struct {
	TotalMinor int64  `json:"totalMinor"`
	Currency   string `json:"currency"`
	LineCount  int    `json:"lineCount"`
}

type Handler struct {
	Orders        claimcheck.Getter
	MaxTotalMinor int64
}

func (h *Handler) Handle(ctx context.Context, in order.SagaInput) (Output, error) {
	o, err := order.Load(ctx, h.Orders, in.Order)
	if err != nil {
		return Output{}, err
	}
	if err := o.Validate(h.MaxTotalMinor); err != nil {
		return Output{}, err
	}
	return Output{TotalMinor: o.TotalMinor(), Currency: o.Currency, LineCount: len(o.Lines)}, nil
}
