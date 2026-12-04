package payment

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/order"
)

const (
	StatusCharged  = "CHARGED"
	StatusRefunded = "REFUNDED"
	StatusSettled  = "SETTLED"

	StatusIndex = "status-index"
)

type DynamoAPI interface {
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	UpdateItem(ctx context.Context, in *dynamodb.UpdateItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error)
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
}

type ChargeInput struct {
	OrderID        string         `json:"orderId"`
	Order          claimcheck.Ref `json:"order"`
	IdempotencyKey string         `json:"idempotencyKey"`
}

type ChargeOutput struct {
	ChargeID    string `json:"chargeId"`
	AmountMinor int64  `json:"amountMinor"`
}

type RefundInput struct {
	OrderID        string `json:"orderId"`
	IdempotencyKey string `json:"idempotencyKey"`
}

type RefundOutput struct {
	Refunded bool `json:"refunded"`
}

type Record struct {
	IdempotencyKey string `dynamodbav:"idempotencyKey"`
	OrderID        string `dynamodbav:"orderId"`
	ChargeID       string `dynamodbav:"chargeId"`
	AmountMinor    int64  `dynamodbav:"amountMinor"`
	Currency       string `dynamodbav:"currency"`
	Status         string `dynamodbav:"status"`
}

type Service struct {
	DB       DynamoAPI
	Orders   claimcheck.Getter
	Provider Provider
	Table    string
}

func (s *Service) Charge(ctx context.Context, in ChargeInput) (ChargeOutput, error) {
	existing, err := s.get(ctx, in.IdempotencyKey)
	if err != nil {
		return ChargeOutput{}, err
	}
	if existing != nil && existing.Status != StatusRefunded {
		return ChargeOutput{ChargeID: existing.ChargeID, AmountMinor: existing.AmountMinor}, nil
	}

	o, err := order.Load(ctx, s.Orders, in.Order)
	if err != nil {
		return ChargeOutput{}, err
	}
	amount := o.TotalMinor()
	chargeID, err := s.Provider.Charge(ctx, ChargeRequest{
		IdempotencyKey: in.IdempotencyKey,
		PaymentToken:   o.PaymentToken,
		AmountMinor:    amount,
		Currency:       o.Currency,
	})
	if err != nil {
		return ChargeOutput{}, fmt.Errorf("charge %s: %w", in.IdempotencyKey, err)
	}

	item, err := attributevalue.MarshalMap(Record{
		IdempotencyKey: in.IdempotencyKey,
		OrderID:        in.OrderID,
		ChargeID:       chargeID,
		AmountMinor:    amount,
		Currency:       o.Currency,
		Status:         StatusCharged,
	})
	if err != nil {
		return ChargeOutput{}, err
	}
	if _, err := s.DB.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.Table), Item: item}); err != nil {
		return ChargeOutput{}, fmt.Errorf("record charge %s: %w", in.IdempotencyKey, err)
	}
	return ChargeOutput{ChargeID: chargeID, AmountMinor: amount}, nil
}

func (s *Service) Refund(ctx context.Context, in RefundInput) (RefundOutput, error) {
	rec, err := s.get(ctx, in.IdempotencyKey)
	if err != nil {
		return RefundOutput{}, err
	}
	if rec == nil || rec.Status == StatusRefunded {
		return RefundOutput{}, nil
	}
	if err := s.Provider.Refund(ctx, rec.ChargeID, rec.AmountMinor); err != nil {
		return RefundOutput{}, fmt.Errorf("refund %s: %w", rec.ChargeID, err)
	}
	if err := s.setStatus(ctx, in.IdempotencyKey, rec.Status, StatusRefunded); err != nil {
		return RefundOutput{}, err
	}
	return RefundOutput{Refunded: true}, nil
}

func (s *Service) get(ctx context.Context, key string) (*Record, error) {
	out, err := s.DB.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(s.Table),
		Key:            recordKey(key),
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return nil, fmt.Errorf("get payment %s: %w", key, err)
	}
	if out.Item == nil {
		return nil, nil
	}
	var rec Record
	if err := attributevalue.UnmarshalMap(out.Item, &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

func (s *Service) setStatus(ctx context.Context, key, from, to string) error {
	_, err := s.DB.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                aws.String(s.Table),
		Key:                      recordKey(key),
		UpdateExpression:         aws.String("SET #s = :to"),
		ConditionExpression:      aws.String("#s = :from"),
		ExpressionAttributeNames: map[string]string{"#s": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":from": &types.AttributeValueMemberS{Value: from},
			":to":   &types.AttributeValueMemberS{Value: to},
		},
	})
	if _, raced := errors.AsType[*types.ConditionalCheckFailedException](err); raced {
		return nil
	}
	if err != nil {
		return fmt.Errorf("set payment %s to %s: %w", key, to, err)
	}
	return nil
}

func recordKey(key string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"idempotencyKey": &types.AttributeValueMemberS{Value: key}}
}
