package payment

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const settlePageSize = 25

type SettleInput struct {
	Cursor string `json:"cursor"`
}

type SettleOutput struct {
	Settled    int    `json:"settled"`
	NextCursor string `json:"nextCursor"`
	HasMore    bool   `json:"hasMore"`
}

func (s *Service) Settle(ctx context.Context, in SettleInput) (SettleOutput, error) {
	start, err := DecodeCursor(in.Cursor)
	if err != nil {
		return SettleOutput{}, err
	}
	page, err := s.DB.Query(ctx, &dynamodb.QueryInput{
		TableName:                aws.String(s.Table),
		IndexName:                aws.String(StatusIndex),
		KeyConditionExpression:   aws.String("#s = :charged"),
		ExpressionAttributeNames: map[string]string{"#s": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":charged": &types.AttributeValueMemberS{Value: StatusCharged},
		},
		Limit:             aws.Int32(settlePageSize),
		ExclusiveStartKey: start,
	})
	if err != nil {
		return SettleOutput{}, fmt.Errorf("query charged payments: %w", err)
	}
	var recs []Record
	if err := attributevalue.UnmarshalListOfMaps(page.Items, &recs); err != nil {
		return SettleOutput{}, err
	}

	settled := 0
	for _, r := range recs {
		ok, err := s.Provider.Settled(ctx, r.ChargeID)
		if err != nil {
			return SettleOutput{}, fmt.Errorf("check settlement %s: %w", r.ChargeID, err)
		}
		if !ok {
			continue
		}
		if err := s.setStatus(ctx, r.IdempotencyKey, StatusCharged, StatusSettled); err != nil {
			return SettleOutput{}, err
		}
		settled++
	}

	next, err := EncodeCursor(page.LastEvaluatedKey)
	if err != nil {
		return SettleOutput{}, err
	}
	return SettleOutput{Settled: settled, NextCursor: next, HasMore: next != ""}, nil
}

// EncodeCursor turns a DynamoDB LastEvaluatedKey into a string. The key must
// pass through state machine JSON, which has no type for AttributeValue.
func EncodeCursor(key map[string]types.AttributeValue) (string, error) {
	if len(key) == 0 {
		return "", nil
	}
	plain := map[string]string{}
	if err := attributevalue.UnmarshalMap(key, &plain); err != nil {
		return "", fmt.Errorf("encode cursor: %w", err)
	}
	raw, err := json.Marshal(plain)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func DecodeCursor(cursor string) (map[string]types.AttributeValue, error) {
	if cursor == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return nil, fmt.Errorf("decode cursor: %w", err)
	}
	plain := map[string]string{}
	if err := json.Unmarshal(raw, &plain); err != nil {
		return nil, fmt.Errorf("decode cursor: %w", err)
	}
	return attributevalue.MarshalMap(plain)
}
