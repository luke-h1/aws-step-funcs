package payment_test

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/order"
	"github.com/luke-h1/aws-step-funcs/internal/payment"
	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
)

type fakeDB struct {
	payment.DynamoAPI
	items map[string]map[string]types.AttributeValue
	puts  int
}

func (f *fakeDB) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	key, _ := in.Key["idempotencyKey"].(*types.AttributeValueMemberS)
	return &dynamodb.GetItemOutput{Item: f.items[key.Value]}, nil
}

func (f *fakeDB) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	key, _ := in.Item["idempotencyKey"].(*types.AttributeValueMemberS)
	f.items[key.Value] = in.Item
	f.puts++
	return &dynamodb.PutItemOutput{}, nil
}

func newService(t *testing.T, token string) (*payment.Service, *fakeDB, claimcheck.Ref) {
	t.Helper()
	store := &claimcheck.Memory{Bucket: "b"}
	ref, err := store.PutJSON(t.Context(), "orders/o1.json", order.Order{
		OrderID:      "o1",
		Currency:     "GBP",
		PaymentToken: token,
		Lines:        []order.Line{{SKU: "A", Quantity: 2, UnitPriceMinor: 250}},
	})
	if err != nil {
		t.Fatal(err)
	}
	db := &fakeDB{items: map[string]map[string]types.AttributeValue{}}
	return &payment.Service{DB: db, Orders: store, Provider: payment.FakeProvider{FailureRate: 1}, Table: "payments"}, db, ref
}

func TestChargeIsIdempotent(t *testing.T) {
	svc, db, ref := newService(t, "tok_ok")
	in := payment.ChargeInput{OrderID: "o1", Order: ref, IdempotencyKey: "exec-1:charge"}

	first, err := svc.Charge(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.Charge(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}

	if first != second {
		t.Fatalf("retry returned %+v, want %+v", second, first)
	}
	if first.AmountMinor != 500 {
		t.Fatalf("amount = %d, want 500", first.AmountMinor)
	}
	if db.puts != 1 {
		t.Fatalf("puts = %d, want 1", db.puts)
	}
}

func TestChargeErrorsKeepTheirStepFunctionsName(t *testing.T) {
	tests := map[string]sfnerr.Name{
		payment.DeclineToken: sfnerr.PaymentDeclined,
		payment.FlakyToken:   sfnerr.PaymentProviderUnavailable,
	}
	for token, want := range tests {
		t.Run(token, func(t *testing.T) {
			svc, _, ref := newService(t, token)

			_, err := svc.Charge(t.Context(), payment.ChargeInput{OrderID: "o1", Order: ref, IdempotencyKey: "k"})

			if !sfnerr.Is(err, want) {
				t.Fatalf("err = %v, want %s", err, want)
			}
		})
	}
}

func TestRefundWithoutChargeIsANoop(t *testing.T) {
	svc, _, _ := newService(t, "tok_ok")

	out, err := svc.Refund(t.Context(), payment.RefundInput{OrderID: "o1", IdempotencyKey: "never-charged"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Refunded {
		t.Fatal("refunded a charge that never happened")
	}
}

func TestCursorRoundTrip(t *testing.T) {
	key, err := attributevalue.MarshalMap(map[string]string{"idempotencyKey": "k1", "status": "CHARGED"})
	if err != nil {
		t.Fatal(err)
	}

	cursor, err := payment.EncodeCursor(key)
	if err != nil {
		t.Fatal(err)
	}
	back, err := payment.DecodeCursor(cursor)
	if err != nil {
		t.Fatal(err)
	}

	got, _ := back["idempotencyKey"].(*types.AttributeValueMemberS)
	if got == nil || got.Value != "k1" {
		t.Fatalf("round trip lost the key: %#v", back)
	}
	if empty, _ := payment.EncodeCursor(nil); empty != "" {
		t.Fatalf("empty key encoded to %q", empty)
	}
}
