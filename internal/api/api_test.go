package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
	"github.com/luke-h1/aws-step-funcs/internal/api"
	"github.com/luke-h1/aws-step-funcs/internal/approval"
	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/order"
)

const sagaArn = "arn:aws:states:eu-west-2:123456789012:stateMachine:order-saga"

type fakeSFN struct {
	api.SFNAPI
	started map[string]string
}

func (f *fakeSFN) StartExecution(_ context.Context, in *sfn.StartExecutionInput, _ ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error) {
	if _, ok := f.started[*in.Name]; ok {
		return nil, &sfntypes.ExecutionAlreadyExists{}
	}
	f.started[*in.Name] = *in.Input
	return &sfn.StartExecutionOutput{ExecutionArn: aws.String(api.ExecutionArn(*in.StateMachineArn, *in.Name))}, nil
}

type fakeDecider struct{ err error }

func (f fakeDecider) Decide(context.Context, string, string, bool) error { return f.err }

func request(method, path, body string) events.APIGatewayV2HTTPRequest {
	req := events.APIGatewayV2HTTPRequest{RawPath: path, Body: body, Headers: map[string]string{"x-api-key": "secret"}}
	req.RequestContext.HTTP.Method = method
	return req
}

func newAPI(decider api.Decider) (*api.API, *fakeSFN) {
	sfnClient := &fakeSFN{started: map[string]string{}}
	return &api.API{
		APIKey:    "secret",
		Orders:    &claimcheck.Memory{Bucket: "orders"},
		SFN:       sfnClient,
		Approvals: decider,
		SagaArn:   sagaArn,
	}, sfnClient
}

func TestStartOrder(t *testing.T) {
	a, sfnClient := newAPI(fakeDecider{})
	body := `{"orderId":"ord_1","customerId":"c1","currency":"GBP","lines":[]}`

	first, err := a.Handle(t.Context(), request(http.MethodPost, "/orders", body))
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.Handle(t.Context(), request(http.MethodPost, "/orders", body))
	if err != nil {
		t.Fatal(err)
	}

	if first.StatusCode != http.StatusAccepted {
		t.Fatalf("first status = %d, body %s", first.StatusCode, first.Body)
	}
	if second.StatusCode != http.StatusConflict {
		t.Fatalf("second status = %d, want 409", second.StatusCode)
	}
	var input order.SagaInput
	if err := json.Unmarshal([]byte(sfnClient.started["ord_1"]), &input); err != nil {
		t.Fatal(err)
	}
	if input.Order.Key != "orders/ord_1.json" {
		t.Fatalf("saga input carries %+v, want a claim-check ref", input)
	}
}

func TestHandleRejects(t *testing.T) {
	tests := map[string]struct {
		req     events.APIGatewayV2HTTPRequest
		decider api.Decider
		want    int
	}{
		"no api key":         {req: events.APIGatewayV2HTTPRequest{RawPath: "/orders"}, want: http.StatusUnauthorized},
		"bad order id":       {req: request(http.MethodPost, "/orders", `{"orderId":"a b"}`), want: http.StatusBadRequest},
		"unknown route":      {req: request(http.MethodDelete, "/orders", ""), want: http.StatusNotFound},
		"no pending":         {req: request(http.MethodPost, "/orders/o1/approval", `{"approved":true,"approver":"me"}`), decider: fakeDecider{err: approval.ErrNotPending}, want: http.StatusNotFound},
		"approval expired":   {req: request(http.MethodPost, "/orders/o1/approval", `{"approved":true,"approver":"me"}`), decider: fakeDecider{err: approval.ErrExpired}, want: http.StatusGone},
		"approval no author": {req: request(http.MethodPost, "/orders/o1/approval", `{"approved":true}`), want: http.StatusBadRequest},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			a, _ := newAPI(tt.decider)
			resp, err := a.Handle(t.Context(), tt.req)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != tt.want {
				t.Fatalf("status = %d, want %d (body %s)", resp.StatusCode, tt.want, resp.Body)
			}
		})
	}
}

func TestExecutionArn(t *testing.T) {
	want := "arn:aws:states:eu-west-2:123456789012:execution:order-saga:ord_1"
	if got := api.ExecutionArn(sagaArn, "ord_1"); got != want {
		t.Fatalf("ExecutionArn = %q, want %q", got, want)
	}
}
