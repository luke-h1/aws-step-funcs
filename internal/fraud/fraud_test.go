package fraud_test

import (
	"testing"

	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/fraud"
	"github.com/luke-h1/aws-step-funcs/internal/order"
	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
)

func TestHandle(t *testing.T) {
	tests := map[string]struct {
		order     order.Order
		wantScore int
		wantErr   sfnerr.Name
	}{
		"low risk": {
			order:     order.Order{OrderID: "o1", CustomerID: "c1", PaymentToken: "tok", ShippingAddress: order.Address{Country: "GB"}},
			wantScore: 10,
		},
		"fraudster abroad": {
			order:     order.Order{OrderID: "o2", CustomerID: "fraud-1", PaymentToken: "tok", ShippingAddress: order.Address{Country: "FR"}},
			wantScore: 80,
		},
		"provider down": {
			order:   order.Order{OrderID: "o3", CustomerID: "c1", PaymentToken: fraud.UnavailableToken},
			wantErr: sfnerr.FraudServiceUnavailable,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			store := &claimcheck.Memory{Bucket: "b"}
			ref, err := store.PutJSON(t.Context(), order.Key(tt.order.OrderID), tt.order)
			if err != nil {
				t.Fatal(err)
			}
			h := &fraud.Handler{Orders: store}

			out, err := h.Handle(t.Context(), order.SagaInput{OrderID: tt.order.OrderID, Order: ref})

			if tt.wantErr != "" {
				if !sfnerr.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %s", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if out.Score != tt.wantScore {
				t.Fatalf("score = %d, want %d", out.Score, tt.wantScore)
			}
		})
	}
}
