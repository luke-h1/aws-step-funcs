package imports_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/imports"
)

func row(id, qty string) imports.Row {
	return imports.Row{
		"orderId": id, "customerId": "c1", "currency": "GBP", "paymentToken": "tok",
		"sku": "SKU-A", "quantity": qty, "unitPriceMinor": "1000",
		"line1": "1 Road", "city": "London", "postcode": "E1", "country": "GB",
	}
}

type fakeSFN struct {
	names map[string]bool
}

func (f *fakeSFN) StartExecution(_ context.Context, in *sfn.StartExecutionInput, _ ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error) {
	if f.names[*in.Name] {
		return nil, &sfntypes.ExecutionAlreadyExists{}
	}
	f.names[*in.Name] = true
	return &sfn.StartExecutionOutput{}, nil
}

func TestBatchHandle(t *testing.T) {
	b := &imports.Batch{
		Orders:        &claimcheck.Memory{Bucket: "b"},
		SFN:           &fakeSFN{names: map[string]bool{"dup": true}},
		SagaArn:       "arn",
		MaxTotalMinor: 1_000_000,
	}

	out, err := b.Handle(t.Context(), imports.BatchInput{Items: []imports.Row{
		row("ok-1", "1"),
		row("dup", "1"),
		row("bad-qty", "two"),
		row("ok-2", "3"),
	}})
	if err != nil {
		t.Fatal(err)
	}

	if out.Started != 2 || out.Duplicates != 1 || len(out.Rejected) != 1 {
		t.Fatalf("out = %+v, want 2 started, 1 duplicate, 1 rejected", out)
	}
	if out.Rejected[0].OrderID != "bad-qty" {
		t.Fatalf("rejected %q, want bad-qty", out.Rejected[0].OrderID)
	}
}

func TestDecodeChildOutputHandlesDoubleEncodedJSON(t *testing.T) {
	inner, err := json.Marshal(imports.BatchOutput{Started: 3, Rejected: []imports.RowReject{{OrderID: "x"}}})
	if err != nil {
		t.Fatal(err)
	}
	file, err := json.Marshal([]map[string]string{{"Status": "SUCCEEDED", "Output": string(inner)}})
	if err != nil {
		t.Fatal(err)
	}

	var children []struct {
		Output string `json:"Output"`
	}
	if err := json.Unmarshal(file, &children); err != nil {
		t.Fatal(err)
	}
	out, err := imports.DecodeChildOutput(children[0].Output)
	if err != nil {
		t.Fatal(err)
	}
	if out.Started != 3 || len(out.Rejected) != 1 {
		t.Fatalf("out = %+v", out)
	}
}
