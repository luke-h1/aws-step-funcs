package order

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/execname"
	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
)

type Order struct {
	OrderID         string  `json:"orderId"`
	CustomerID      string  `json:"customerId"`
	Currency        string  `json:"currency"`
	PaymentToken    string  `json:"paymentToken"`
	Lines           []Line  `json:"lines"`
	ShippingAddress Address `json:"shippingAddress"`
}

type Line struct {
	SKU            string `json:"sku"`
	Quantity       int64  `json:"quantity"`
	UnitPriceMinor int64  `json:"unitPriceMinor"`
}

type Address struct {
	Line1    string `json:"line1"`
	City     string `json:"city"`
	Postcode string `json:"postcode"`
	Country  string `json:"country"`
}

// SagaInput is the input of the order-saga state machine. It must be a pure
// function of the order: StartExecution with an existing name is idempotent only
// when the input is byte-for-byte identical.
type SagaInput struct {
	OrderID string         `json:"orderId"`
	Order   claimcheck.Ref `json:"order"`
}

// MaxLines keeps a reservation inside one DynamoDB transaction: 100 writes, one
// of which is the reservation record.
const MaxLines = 99

var currencies = []string{"GBP", "EUR", "USD"}

func (o Order) TotalMinor() int64 {
	var total int64
	for _, l := range o.Lines {
		total += l.Quantity * l.UnitPriceMinor
	}
	return total
}

func (o Order) Validate(maxTotalMinor int64) error {
	errs := append(o.headerErrors(), o.lineErrors()...)
	if total := o.TotalMinor(); total > maxTotalMinor {
		errs = append(errs, fmt.Errorf("total %d exceeds limit %d", total, maxTotalMinor))
	}
	if err := errors.Join(errs...); err != nil {
		return sfnerr.New(sfnerr.InvalidOrder, "%s", err.Error())
	}
	return nil
}

func (o Order) headerErrors() []error {
	var errs []error
	if _, err := execname.FromID(o.OrderID); err != nil {
		errs = append(errs, err)
	}
	if o.CustomerID == "" {
		errs = append(errs, errors.New("customerId is required"))
	}
	if !slices.Contains(currencies, o.Currency) {
		errs = append(errs, fmt.Errorf("currency %q is not supported", o.Currency))
	}
	if o.PaymentToken == "" {
		errs = append(errs, errors.New("paymentToken is required"))
	}
	if o.ShippingAddress.Country == "" || o.ShippingAddress.Postcode == "" {
		errs = append(errs, errors.New("shippingAddress needs a country and postcode"))
	}
	return errs
}

func (o Order) lineErrors() []error {
	var errs []error
	if len(o.Lines) == 0 || len(o.Lines) > MaxLines {
		errs = append(errs, fmt.Errorf("order must have 1 to %d lines", MaxLines))
	}
	for i, l := range o.Lines {
		if l.SKU == "" || l.Quantity <= 0 || l.UnitPriceMinor <= 0 {
			errs = append(errs, fmt.Errorf("line %d is invalid", i))
		}
	}
	return errs
}

func Key(orderID string) string {
	return "orders/" + orderID + ".json"
}

func Load(ctx context.Context, store claimcheck.Getter, ref claimcheck.Ref) (Order, error) {
	var o Order
	if err := store.GetJSON(ctx, ref, &o); err != nil {
		return Order{}, fmt.Errorf("load order: %w", err)
	}
	return o, nil
}
