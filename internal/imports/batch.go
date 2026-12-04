package imports

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/order"
)

// Row is one CSV line from the Distributed Map ItemReader. The reader gives every
// column as a string, keyed by the header names, so numbers arrive as text.
type Row map[string]string

type BatchInput struct {
	BatchInput BatchContext `json:"BatchInput"`
	Items      []Row        `json:"Items"`
}

type BatchContext struct {
	ImportID string `json:"importId"`
}

type BatchOutput struct {
	Started    int         `json:"started"`
	Duplicates int         `json:"duplicates"`
	Rejected   []RowReject `json:"rejected"`
}

type RowReject struct {
	OrderID string `json:"orderId"`
	Reason  string `json:"reason"`
}

type StarterAPI interface {
	StartExecution(ctx context.Context, in *sfn.StartExecutionInput, opts ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error)
}

type Batch struct {
	Orders        claimcheck.Putter
	SFN           StarterAPI
	SagaArn       string
	MaxTotalMinor int64
}

func (b *Batch) Handle(ctx context.Context, in BatchInput) (BatchOutput, error) {
	out := BatchOutput{Rejected: []RowReject{}}
	for _, row := range in.Items {
		o, err := ParseRow(row)
		if err == nil {
			err = o.Validate(b.MaxTotalMinor)
		}
		if err != nil {
			out.Rejected = append(out.Rejected, RowReject{OrderID: row["orderId"], Reason: err.Error()})
			continue
		}
		err = b.start(ctx, o)
		switch {
		case errors.Is(err, errAlreadyExists):
			out.Duplicates++
		case err != nil:
			return BatchOutput{}, err
		default:
			out.Started++
		}
	}
	return out, nil
}

// StartExecution succeeds for a repeat of a running execution with equal input,
// but returns ExecutionAlreadyExists when that execution has closed or the input
// differs. The caller cannot tell a harmless repeat from a real conflict.
var errAlreadyExists = errors.New("execution already exists")

func (b *Batch) start(ctx context.Context, o order.Order) error {
	ref, err := b.Orders.PutJSON(ctx, order.Key(o.OrderID), o)
	if err != nil {
		return err
	}
	input, err := json.Marshal(order.SagaInput{OrderID: o.OrderID, Order: ref})
	if err != nil {
		return err
	}
	_, err = b.SFN.StartExecution(ctx, &sfn.StartExecutionInput{
		StateMachineArn: aws.String(b.SagaArn),
		Name:            aws.String(o.OrderID),
		Input:           aws.String(string(input)),
	})
	if _, exists := errors.AsType[*sfntypes.ExecutionAlreadyExists](err); exists {
		return errAlreadyExists
	}
	if err != nil {
		return fmt.Errorf("start saga %s: %w", o.OrderID, err)
	}
	return nil
}

func ParseRow(row Row) (order.Order, error) {
	qty, err := strconv.ParseInt(row["quantity"], 10, 64)
	if err != nil {
		return order.Order{}, fmt.Errorf("quantity: %w", err)
	}
	price, err := strconv.ParseInt(row["unitPriceMinor"], 10, 64)
	if err != nil {
		return order.Order{}, fmt.Errorf("unitPriceMinor: %w", err)
	}
	return order.Order{
		OrderID:      row["orderId"],
		CustomerID:   row["customerId"],
		Currency:     row["currency"],
		PaymentToken: row["paymentToken"],
		Lines:        []order.Line{{SKU: row["sku"], Quantity: qty, UnitPriceMinor: price}},
		ShippingAddress: order.Address{
			Line1:    row["line1"],
			City:     row["city"],
			Postcode: row["postcode"],
			Country:  row["country"],
		},
	}, nil
}
