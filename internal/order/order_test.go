package order_test

import (
	"testing"

	"github.com/luke-h1/aws-step-funcs/internal/order"
	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
)

func valid() order.Order {
	return order.Order{
		OrderID:      "ord_1",
		CustomerID:   "cus_1",
		Currency:     "GBP",
		PaymentToken: "tok_ok",
		Lines: []order.Line{
			{SKU: "SKU-A", Quantity: 2, UnitPriceMinor: 1500},
			{SKU: "SKU-B", Quantity: 1, UnitPriceMinor: 500},
		},
		ShippingAddress: order.Address{Line1: "1 Road", City: "London", Postcode: "E1 1AA", Country: "GB"},
	}
}

func TestTotalMinor(t *testing.T) {
	if got := valid().TotalMinor(); got != 3500 {
		t.Fatalf("TotalMinor = %d, want 3500", got)
	}
}

func TestValidate(t *testing.T) {
	tests := map[string]struct {
		mutate  func(*order.Order)
		wantErr bool
	}{
		"valid":         {mutate: func(*order.Order) {}},
		"bad id":        {mutate: func(o *order.Order) { o.OrderID = "a b" }, wantErr: true},
		"bad currency":  {mutate: func(o *order.Order) { o.Currency = "JPY" }, wantErr: true},
		"no lines":      {mutate: func(o *order.Order) { o.Lines = nil }, wantErr: true},
		"zero quantity": {mutate: func(o *order.Order) { o.Lines[0].Quantity = 0 }, wantErr: true},
		"no country":    {mutate: func(o *order.Order) { o.ShippingAddress.Country = "" }, wantErr: true},
		"over limit":    {mutate: func(o *order.Order) { o.Lines[0].UnitPriceMinor = 1_000_000 }, wantErr: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			o := valid()
			tt.mutate(&o)
			err := o.Validate(100_000)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && !sfnerr.Is(err, sfnerr.InvalidOrder) {
				t.Fatalf("err = %v, want InvalidOrder", err)
			}
		})
	}
}
