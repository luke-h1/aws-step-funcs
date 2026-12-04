package api

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
	"github.com/luke-h1/aws-step-funcs/internal/approval"
	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/execname"
	"github.com/luke-h1/aws-step-funcs/internal/order"
)

type SFNAPI interface {
	StartExecution(ctx context.Context, in *sfn.StartExecutionInput, opts ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error)
	DescribeExecution(ctx context.Context, in *sfn.DescribeExecutionInput, opts ...func(*sfn.Options)) (*sfn.DescribeExecutionOutput, error)
}

type Decider interface {
	Decide(ctx context.Context, orderID, approver string, approved bool) error
}

type ImportInput struct {
	ImportID string `json:"importId"`
	Bucket   string `json:"bucket"`
	Key      string `json:"key"`
}

type approvalRequest struct {
	Approved bool   `json:"approved"`
	Approver string `json:"approver"`
}

type API struct {
	APIKey    string
	Orders    claimcheck.Putter
	Imports   claimcheck.RawPutter
	SFN       SFNAPI
	Approvals Decider
	SagaArn   string
	ImportArn string
}

type response = events.APIGatewayV2HTTPResponse

func (a *API) Handle(ctx context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
	if subtle.ConstantTimeCompare([]byte(req.Headers["x-api-key"]), []byte(a.APIKey)) != 1 {
		return reply(http.StatusUnauthorized, map[string]string{"error": "unauthorized"}), nil
	}
	body, ok := decodeBody(req)
	if !ok {
		return reply(http.StatusBadRequest, map[string]string{"error": "invalid base64 body"}), nil
	}
	parts := strings.Split(strings.Trim(req.RawPath, "/"), "/")
	return a.route(ctx, req.RequestContext.HTTP.Method, parts, body), nil
}

func (a *API) route(ctx context.Context, method string, parts []string, body []byte) response {
	id := ""
	if len(parts) > 1 {
		id = parts[1]
		parts[1] = "{id}"
	}
	switch method + " /" + strings.Join(parts, "/") {
	case "POST /orders":
		return a.startOrder(ctx, body)
	case "GET /orders/{id}":
		return a.orderStatus(ctx, id)
	case "POST /orders/{id}/approval":
		return a.decide(ctx, id, body)
	case "POST /imports":
		return a.startImport(ctx, body)
	}
	return reply(http.StatusNotFound, map[string]string{"error": "not found"})
}

func decodeBody(req events.APIGatewayV2HTTPRequest) ([]byte, bool) {
	if !req.IsBase64Encoded {
		return []byte(req.Body), true
	}
	decoded, err := base64.StdEncoding.DecodeString(req.Body)
	return decoded, err == nil
}

func (a *API) startOrder(ctx context.Context, body []byte) response {
	var o order.Order
	if err := json.Unmarshal(body, &o); err != nil {
		return reply(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	if _, err := execname.FromID(o.OrderID); err != nil {
		return reply(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	ref, err := a.Orders.PutJSON(ctx, order.Key(o.OrderID), o)
	if err != nil {
		return internal(ctx, err)
	}
	return a.start(ctx, a.SagaArn, o.OrderID, order.SagaInput{OrderID: o.OrderID, Order: ref})
}

func (a *API) startImport(ctx context.Context, csv []byte) response {
	if len(csv) == 0 {
		return reply(http.StatusBadRequest, map[string]string{"error": "empty body"})
	}
	id := execname.FromContent("import", csv)
	ref, err := a.Imports.Put(ctx, "imports/"+id+".csv", csv, "text/csv")
	if err != nil {
		return internal(ctx, err)
	}
	return a.start(ctx, a.ImportArn, id, ImportInput{ImportID: id, Bucket: ref.Bucket, Key: ref.Key})
}

func (a *API) start(ctx context.Context, machineArn, name string, input any) response {
	raw, err := json.Marshal(input)
	if err != nil {
		return internal(ctx, err)
	}
	out, err := a.SFN.StartExecution(ctx, &sfn.StartExecutionInput{
		StateMachineArn: aws.String(machineArn),
		Name:            aws.String(name),
		Input:           aws.String(string(raw)),
	})
	if _, exists := errors.AsType[*sfntypes.ExecutionAlreadyExists](err); exists {
		return reply(http.StatusConflict, map[string]string{"error": "already started", "executionArn": ExecutionArn(machineArn, name)})
	}
	if err != nil {
		return internal(ctx, err)
	}
	return reply(http.StatusAccepted, map[string]string{"id": name, "executionArn": aws.ToString(out.ExecutionArn)})
}

func (a *API) orderStatus(ctx context.Context, orderID string) response {
	if _, err := execname.FromID(orderID); err != nil {
		return reply(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	out, err := a.SFN.DescribeExecution(ctx, &sfn.DescribeExecutionInput{
		ExecutionArn: aws.String(ExecutionArn(a.SagaArn, orderID)),
	})
	if _, missing := errors.AsType[*sfntypes.ExecutionDoesNotExist](err); missing {
		return reply(http.StatusNotFound, map[string]string{"error": "no such order"})
	}
	if err != nil {
		return internal(ctx, err)
	}
	return reply(http.StatusOK, map[string]any{
		"orderId": orderID,
		"status":  out.Status,
		"output":  json.RawMessage(aws.ToString(out.Output)),
		"error":   aws.ToString(out.Error),
	})
}

func (a *API) decide(ctx context.Context, orderID string, body []byte) response {
	var req approvalRequest
	if err := json.Unmarshal(body, &req); err != nil || req.Approver == "" {
		return reply(http.StatusBadRequest, map[string]string{"error": "body must be {approved, approver}"})
	}
	err := a.Approvals.Decide(ctx, orderID, req.Approver, req.Approved)
	switch {
	case errors.Is(err, approval.ErrNotPending):
		return reply(http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, approval.ErrExpired):
		return reply(http.StatusGone, map[string]string{"error": err.Error()})
	case err != nil:
		return internal(ctx, err)
	}
	return reply(http.StatusOK, map[string]bool{"approved": req.Approved})
}

// ExecutionArn builds the ARN of a named execution. The API has no lookup by
// name, so this depends on the ARN format staying the same.
func ExecutionArn(machineArn, name string) string {
	return strings.Replace(machineArn, ":stateMachine:", ":execution:", 1) + ":" + name
}

func internal(ctx context.Context, err error) response {
	slog.ErrorContext(ctx, "request failed", "err", err)
	return reply(http.StatusInternalServerError, map[string]string{"error": "internal error"})
}

func reply(status int, body any) response {
	raw, err := json.Marshal(body)
	if err != nil {
		raw = fmt.Appendf(nil, `{"error":%q}`, err.Error())
		status = http.StatusInternalServerError
	}
	return response{
		StatusCode: status,
		Headers:    map[string]string{"content-type": "application/json"},
		Body:       string(raw),
	}
}
