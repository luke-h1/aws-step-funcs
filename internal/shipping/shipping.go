package shipping

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/order"
	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
)

var serviced = []string{"GB", "IE", "FR", "DE", "US"}

type Input struct {
	OrderID string         `json:"orderId"`
	Order   claimcheck.Ref `json:"order"`
}

type Output struct {
	Carrier        string `json:"carrier"`
	TrackingNumber string `json:"trackingNumber"`
}

type Handler struct {
	Orders claimcheck.Getter
}

func (h *Handler) Handle(ctx context.Context, in Input) (Output, error) {
	o, err := order.Load(ctx, h.Orders, in.Order)
	if err != nil {
		return Output{}, err
	}
	country := o.ShippingAddress.Country
	if !slices.Contains(serviced, country) {
		return Output{}, sfnerr.New(sfnerr.AddressUndeliverable, "no carrier serves %s", country)
	}
	sum := sha256.Sum256([]byte(in.OrderID))
	return Output{
		Carrier:        "fake-post-" + strings.ToLower(country),
		TrackingNumber: strings.ToUpper(hex.EncodeToString(sum[:8])),
	}, nil
}
