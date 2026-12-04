package inventory

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/order"
	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
)

const (
	statusReserved = "RESERVED"
	statusReleased = "RELEASED"

	reservationWrite = 0
)

type DynamoAPI interface {
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	TransactWriteItems(ctx context.Context, in *dynamodb.TransactWriteItemsInput, opts ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error)
}

type ReserveInput struct {
	OrderID       string         `json:"orderId"`
	Order         claimcheck.Ref `json:"order"`
	ReservationID string         `json:"reservationId"`
}

type ReserveOutput struct {
	ReservationID string `json:"reservationId"`
	SKUCount      int    `json:"skuCount"`
}

type ReleaseInput struct {
	OrderID       string `json:"orderId"`
	ReservationID string `json:"reservationId"`
}

type ReleaseOutput struct {
	Released bool `json:"released"`
}

type Item struct {
	SKU      string `dynamodbav:"sku"`
	Quantity int64  `dynamodbav:"quantity"`
}

type reservation struct {
	ReservationID string `dynamodbav:"reservationId"`
	OrderID       string `dynamodbav:"orderId"`
	Status        string `dynamodbav:"status"`
	Items         []Item `dynamodbav:"items"`
}

type Service struct {
	DB                DynamoAPI
	Orders            claimcheck.Getter
	InventoryTable    string
	ReservationsTable string
}

func (s *Service) Reserve(ctx context.Context, in ReserveInput) (ReserveOutput, error) {
	o, err := order.Load(ctx, s.Orders, in.Order)
	if err != nil {
		return ReserveOutput{}, err
	}
	items := Aggregate(o.Lines)
	res, err := attributevalue.MarshalMap(reservation{
		ReservationID: in.ReservationID,
		OrderID:       in.OrderID,
		Status:        statusReserved,
		Items:         items,
	})
	if err != nil {
		return ReserveOutput{}, err
	}

	writes := []types.TransactWriteItem{{Put: &types.Put{
		TableName:           aws.String(s.ReservationsTable),
		Item:                res,
		ConditionExpression: aws.String("attribute_not_exists(reservationId)"),
	}}}
	for _, it := range items {
		writes = append(writes, types.TransactWriteItem{Update: &types.Update{
			TableName:           aws.String(s.InventoryTable),
			Key:                 skuKey(it.SKU),
			UpdateExpression:    aws.String("SET available = available - :q"),
			ConditionExpression: aws.String("available >= :q"),
			ExpressionAttributeValues: map[string]types.AttributeValue{
				":q": number(it.Quantity),
			},
		}})
	}

	_, err = s.DB.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: writes})
	switch failed := cancelledConditions(err); {
	case err == nil:
	case len(failed) > 0 && failed[0] == reservationWrite:
	case len(failed) > 0:
		return ReserveOutput{}, sfnerr.New(sfnerr.OutOfStock, "sku %s", items[failed[0]-1].SKU)
	default:
		return ReserveOutput{}, fmt.Errorf("reserve %s: %w", in.ReservationID, err)
	}
	return ReserveOutput{ReservationID: in.ReservationID, SKUCount: len(items)}, nil
}

func (s *Service) Release(ctx context.Context, in ReleaseInput) (ReleaseOutput, error) {
	got, err := s.DB.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(s.ReservationsTable),
		Key:            map[string]types.AttributeValue{"reservationId": &types.AttributeValueMemberS{Value: in.ReservationID}},
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return ReleaseOutput{}, fmt.Errorf("get reservation %s: %w", in.ReservationID, err)
	}
	if got.Item == nil {
		return ReleaseOutput{}, nil
	}
	var res reservation
	if err := attributevalue.UnmarshalMap(got.Item, &res); err != nil {
		return ReleaseOutput{}, err
	}
	if res.Status != statusReserved {
		return ReleaseOutput{}, nil
	}

	writes := []types.TransactWriteItem{{Update: &types.Update{
		TableName:                aws.String(s.ReservationsTable),
		Key:                      map[string]types.AttributeValue{"reservationId": &types.AttributeValueMemberS{Value: in.ReservationID}},
		UpdateExpression:         aws.String("SET #s = :released"),
		ConditionExpression:      aws.String("#s = :reserved"),
		ExpressionAttributeNames: map[string]string{"#s": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":released": &types.AttributeValueMemberS{Value: statusReleased},
			":reserved": &types.AttributeValueMemberS{Value: statusReserved},
		},
	}}}
	for _, it := range res.Items {
		writes = append(writes, types.TransactWriteItem{Update: &types.Update{
			TableName:                 aws.String(s.InventoryTable),
			Key:                       skuKey(it.SKU),
			UpdateExpression:          aws.String("ADD available :q"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":q": number(it.Quantity)},
		}})
	}

	_, err = s.DB.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: writes})
	if failed := cancelledConditions(err); len(failed) > 0 && failed[0] == reservationWrite {
		return ReleaseOutput{}, nil
	}
	if err != nil {
		return ReleaseOutput{}, fmt.Errorf("release %s: %w", in.ReservationID, err)
	}
	return ReleaseOutput{Released: true}, nil
}

// Aggregate merges lines per SKU. A DynamoDB transaction rejects two writes to
// the same item, so two lines for one SKU must become one update.
func Aggregate(lines []order.Line) []Item {
	qty := map[string]int64{}
	for _, l := range lines {
		qty[l.SKU] += l.Quantity
	}
	items := make([]Item, 0, len(qty))
	for _, sku := range slices.Sorted(maps.Keys(qty)) {
		items = append(items, Item{SKU: sku, Quantity: qty[sku]})
	}
	return items
}

func cancelledConditions(err error) []int {
	cancelled, ok := errors.AsType[*types.TransactionCanceledException](err)
	if !ok {
		return nil
	}
	var failed []int
	for i, r := range cancelled.CancellationReasons {
		if aws.ToString(r.Code) == "ConditionalCheckFailed" {
			failed = append(failed, i)
		}
	}
	return failed
}

func skuKey(sku string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"sku": &types.AttributeValueMemberS{Value: sku}}
}

func number(n int64) types.AttributeValue {
	return &types.AttributeValueMemberN{Value: strconv.FormatInt(n, 10)}
}
