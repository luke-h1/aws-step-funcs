package main

import (
	"context"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/luke-h1/aws-step-funcs/internal/approval"
	"github.com/luke-h1/aws-step-funcs/internal/config"
	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
)

func main() {
	config.InitLogger()
	cfg := config.AWS(context.Background())
	svc := &approval.Service{
		DB:    dynamodb.NewFromConfig(cfg),
		Table: config.MustEnv("APPROVALS_TABLE"),
		TTL:   time.Duration(config.MustEnvInt64("APPROVAL_TIMEOUT_SECONDS")) * time.Second,
		Now:   time.Now,
	}
	lambda.Start(sfnerr.Handler(svc.Request))
}
