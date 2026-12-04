package approval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
)

var (
	ErrNotPending = errors.New("no approval is pending for this order")
	ErrExpired    = errors.New("approval window has closed")
)

type DynamoAPI interface {
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	DeleteItem(ctx context.Context, in *dynamodb.DeleteItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error)
}

type TaskAPI interface {
	SendTaskSuccess(ctx context.Context, in *sfn.SendTaskSuccessInput, opts ...func(*sfn.Options)) (*sfn.SendTaskSuccessOutput, error)
	SendTaskFailure(ctx context.Context, in *sfn.SendTaskFailureInput, opts ...func(*sfn.Options)) (*sfn.SendTaskFailureOutput, error)
}

type RequestInput struct {
	TaskToken   string `json:"taskToken"`
	OrderID     string `json:"orderId"`
	AmountMinor int64  `json:"amountMinor"`
	Currency    string `json:"currency"`
}

type RequestOutput struct {
	Notified bool `json:"notified"`
}

type Decision struct {
	ApprovedBy string    `json:"approvedBy"`
	DecidedAt  time.Time `json:"decidedAt"`
}

type pending struct {
	OrderID     string `dynamodbav:"orderId"`
	TaskToken   string `dynamodbav:"taskToken"`
	AmountMinor int64  `dynamodbav:"amountMinor"`
	Currency    string `dynamodbav:"currency"`
	ExpiresAt   int64  `dynamodbav:"expiresAt"`
}

type Service struct {
	DB    DynamoAPI
	Tasks TaskAPI
	Table string
	TTL   time.Duration
	Now   func() time.Time
}

func (s *Service) Request(ctx context.Context, in RequestInput) (RequestOutput, error) {
	item, err := attributevalue.MarshalMap(pending{
		OrderID:     in.OrderID,
		TaskToken:   in.TaskToken,
		AmountMinor: in.AmountMinor,
		Currency:    in.Currency,
		ExpiresAt:   s.Now().Add(s.TTL).Unix(),
	})
	if err != nil {
		return RequestOutput{}, err
	}
	if _, err := s.DB.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.Table), Item: item}); err != nil {
		return RequestOutput{}, fmt.Errorf("store approval token for %s: %w", in.OrderID, err)
	}
	slog.InfoContext(ctx, "approval requested",
		"orderId", in.OrderID,
		"amountMinor", in.AmountMinor,
		"currency", in.Currency,
		"approve", "POST /orders/"+in.OrderID+"/approval",
	)
	return RequestOutput{Notified: true}, nil
}

func (s *Service) Decide(ctx context.Context, orderID, approver string, approved bool) error {
	p, err := s.get(ctx, orderID)
	if err != nil {
		return err
	}
	if approved {
		err = s.approve(ctx, p.TaskToken, approver)
	} else {
		err = s.reject(ctx, p.TaskToken, approver)
	}
	if err := classify(err); err != nil {
		return err
	}
	_, err = s.DB.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(s.Table), Key: orderKey(orderID)})
	if err != nil {
		return fmt.Errorf("delete approval for %s: %w", orderID, err)
	}
	return nil
}

func (s *Service) approve(ctx context.Context, token, approver string) error {
	output, err := json.Marshal(Decision{ApprovedBy: approver, DecidedAt: s.Now().UTC()})
	if err != nil {
		return err
	}
	_, err = s.Tasks.SendTaskSuccess(ctx, &sfn.SendTaskSuccessInput{
		TaskToken: aws.String(token),
		Output:    aws.String(string(output)),
	})
	return err
}

func (s *Service) reject(ctx context.Context, token, approver string) error {
	_, err := s.Tasks.SendTaskFailure(ctx, &sfn.SendTaskFailureInput{
		TaskToken: aws.String(token),
		Error:     aws.String(string(sfnerr.ApprovalRejected)),
		Cause:     aws.String("rejected by " + approver),
	})
	return err
}

func (s *Service) get(ctx context.Context, orderID string) (pending, error) {
	out, err := s.DB.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(s.Table),
		Key:            orderKey(orderID),
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return pending{}, fmt.Errorf("get approval for %s: %w", orderID, err)
	}
	if out.Item == nil {
		return pending{}, ErrNotPending
	}
	var p pending
	if err := attributevalue.UnmarshalMap(out.Item, &p); err != nil {
		return pending{}, err
	}
	if p.ExpiresAt < s.Now().Unix() {
		return pending{}, ErrExpired
	}
	return p, nil
}

func classify(err error) error {
	if err == nil {
		return nil
	}
	_, timedOut := errors.AsType[*sfntypes.TaskTimedOut](err)
	_, gone := errors.AsType[*sfntypes.TaskDoesNotExist](err)
	_, invalid := errors.AsType[*sfntypes.InvalidToken](err)
	if timedOut || gone || invalid {
		return fmt.Errorf("%w: %w", ErrExpired, err)
	}
	return fmt.Errorf("send task result: %w", err)
}

func orderKey(orderID string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"orderId": &types.AttributeValueMemberS{Value: orderID}}
}
