package main

import (
	"context"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/config"
	"github.com/luke-h1/aws-step-funcs/internal/inventory"
	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
)

func main() {
	config.InitLogger()
	cfg := config.AWS(context.Background())
	svc := &inventory.Service{
		DB:                dynamodb.NewFromConfig(cfg),
		Orders:            &claimcheck.Store{Client: s3.NewFromConfig(cfg)},
		InventoryTable:    config.MustEnv("INVENTORY_TABLE"),
		ReservationsTable: config.MustEnv("RESERVATIONS_TABLE"),
	}
	lambda.Start(sfnerr.Handler(svc.Reserve))
}
