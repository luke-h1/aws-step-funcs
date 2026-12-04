package inventory_test

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/inventory"
	"github.com/luke-h1/aws-step-funcs/internal/order"
	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
)

func TestAggregateMergesDuplicateSKUs(t *testing.T) {
	got := inventory.Aggregate([]order.Line{
		{SKU: "B", Quantity: 1},
		{SKU: "A", Quantity: 2},
		{SKU: "B", Quantity: 3},
	})
	want := []inventory.Item{{SKU: "A", Quantity: 2}, {SKU: "B", Quantity: 4}}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

type cancellingDB struct {
	inventory.DynamoAPI
	reasons []types.CancellationReason
}

func (c cancellingDB) TransactWriteItems(context.Context, *dynamodb.TransactWriteItemsInput, ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error) {
	return nil, &types.TransactionCanceledException{CancellationReasons: c.reasons}
}

func TestReserveMapsCancellationReasons(t *testing.T) {
	ok := types.CancellationReason{Code: aws.String("None")}
	failed := types.CancellationReason{Code: aws.String("ConditionalCheckFailed")}

	tests := map[string]struct {
		reasons []types.CancellationReason
		wantErr sfnerr.Name
	}{
		"already reserved": {reasons: []types.CancellationReason{failed, ok, ok}},
		"second sku short": {reasons: []types.CancellationReason{ok, ok, failed}, wantErr: sfnerr.OutOfStock},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			store := &claimcheck.Memory{Bucket: "b"}
			ref, err := store.PutJSON(t.Context(), "o", order.Order{Lines: []order.Line{{SKU: "A", Quantity: 1}, {SKU: "B", Quantity: 1}}})
			if err != nil {
				t.Fatal(err)
			}
			svc := &inventory.Service{DB: cancellingDB{reasons: tt.reasons}, Orders: store}

			_, err = svc.Reserve(t.Context(), inventory.ReserveInput{OrderID: "o", Order: ref, ReservationID: "r"})

			if tt.wantErr == "" && err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			if tt.wantErr != "" && !sfnerr.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %s", err, tt.wantErr)
			}
		})
	}
}
