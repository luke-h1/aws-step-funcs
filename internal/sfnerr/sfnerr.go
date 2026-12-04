package sfnerr

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-lambda-go/lambda/messages"
)

type Name string

const (
	InvalidOrder               Name = "InvalidOrder"
	OutOfStock                 Name = "OutOfStock"
	PaymentDeclined            Name = "PaymentDeclined"
	PaymentProviderUnavailable Name = "PaymentProviderUnavailable"
	FraudServiceUnavailable    Name = "FraudServiceUnavailable"
	AddressUndeliverable       Name = "AddressUndeliverable"
	ApprovalRejected           Name = "ApprovalRejected"
)

var All = []Name{
	InvalidOrder,
	OutOfStock,
	PaymentDeclined,
	PaymentProviderUnavailable,
	FraudServiceUnavailable,
	AddressUndeliverable,
	ApprovalRejected,
}

type Error struct {
	Name    Name
	Message string
}

func (e *Error) Error() string {
	return string(e.Name) + ": " + e.Message
}

func New(name Name, format string, args ...any) *Error {
	return &Error{Name: name, Message: fmt.Sprintf(format, args...)}
}

func Is(err error, name Name) bool {
	typed, ok := errors.AsType[*Error](err)
	return ok && typed.Name == name
}

// Boundary exists because aws-lambda-go names an error after its Go type with
// reflection. An error wrapped with fmt.Errorf("%w") reaches Step Functions as
// "wrapError", and no Catch on "PaymentDeclined" matches it.
func Boundary(err error) error {
	if err == nil {
		return nil
	}
	if typed, ok := errors.AsType[*Error](err); ok {
		return messages.InvokeResponse_Error{Type: string(typed.Name), Message: err.Error()}
	}
	return err
}

func Handler[In, Out any](fn func(context.Context, In) (Out, error)) func(context.Context, In) (Out, error) {
	return func(ctx context.Context, in In) (Out, error) {
		out, err := fn(ctx, in)
		return out, Boundary(err)
	}
}
