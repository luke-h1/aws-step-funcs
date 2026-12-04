package main

import (
	"context"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/config"
	"github.com/luke-h1/aws-step-funcs/internal/imports"
	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
)

func main() {
	config.InitLogger()
	cfg := config.AWS(context.Background())
	b := &imports.Batch{
		Orders:        &claimcheck.Store{Client: s3.NewFromConfig(cfg), Bucket: config.MustEnv("ORDERS_BUCKET")},
		SFN:           sfn.NewFromConfig(cfg),
		SagaArn:       config.MustEnv("SAGA_ARN"),
		MaxTotalMinor: config.MustEnvInt64("MAX_ORDER_TOTAL_MINOR"),
	}
	lambda.Start(sfnerr.Handler(b.Handle))
}
