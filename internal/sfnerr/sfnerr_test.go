package sfnerr_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/aws/aws-lambda-go/lambda/messages"
	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
)

func runtimeErrorType(err error) string {
	t := reflect.TypeOf(err)
	if t.Kind() == reflect.Pointer {
		return t.Elem().Name()
	}
	return t.Name()
}

func TestWrappedErrorLosesItsNameWithoutBoundary(t *testing.T) {
	err := fmt.Errorf("charge: %w", sfnerr.New(sfnerr.PaymentDeclined, "card declined"))

	if got := runtimeErrorType(err); got != "wrapError" {
		t.Fatalf("runtime error type = %q, want wrapError", got)
	}
}

func TestBoundaryKeepsTheStepFunctionsName(t *testing.T) {
	err := sfnerr.Boundary(fmt.Errorf("charge: %w", sfnerr.New(sfnerr.PaymentDeclined, "card declined")))

	var resp messages.InvokeResponse_Error
	if !errors.As(err, &resp) {
		t.Fatalf("Boundary returned %T, want messages.InvokeResponse_Error", err)
	}
	if resp.Type != string(sfnerr.PaymentDeclined) {
		t.Fatalf("Type = %q, want %q", resp.Type, sfnerr.PaymentDeclined)
	}
}

func TestBoundaryPassesUntypedErrorsThrough(t *testing.T) {
	plain := errors.New("boom")
	if got := sfnerr.Boundary(plain); !errors.Is(got, plain) {
		t.Fatalf("Boundary(plain) = %v, want plain", got)
	}
	if sfnerr.Boundary(nil) != nil {
		t.Fatal("Boundary(nil) must be nil")
	}
}

func TestHandlerAppliesBoundary(t *testing.T) {
	h := sfnerr.Handler(func(context.Context, string) (int, error) {
		return 0, fmt.Errorf("ctx: %w", sfnerr.New(sfnerr.OutOfStock, "sku %s", "A"))
	})

	_, err := h(t.Context(), "x")

	var resp messages.InvokeResponse_Error
	if !errors.As(err, &resp) || resp.Type != string(sfnerr.OutOfStock) {
		t.Fatalf("err = %#v, want OutOfStock InvokeResponse_Error", err)
	}
}
