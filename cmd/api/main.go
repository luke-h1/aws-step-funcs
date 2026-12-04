package main

import (
	"context"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/luke-h1/aws-step-funcs/internal/api"
	"github.com/luke-h1/aws-step-funcs/internal/approval"
	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/config"
)

func main() {
	config.InitLogger()
	cfg := config.AWS(context.Background())
	s3Client := s3.NewFromConfig(cfg)
	sfnClient := sfn.NewFromConfig(cfg)
	a := &api.API{
		APIKey:  config.MustEnv("API_KEY"),
		Orders:  &claimcheck.Store{Client: s3Client, Bucket: config.MustEnv("ORDERS_BUCKET")},
		Imports: &claimcheck.Store{Client: s3Client, Bucket: config.MustEnv("IMPORTS_BUCKET")},
		SFN:     sfnClient,
		Approvals: &approval.Service{
			DB:    dynamodb.NewFromConfig(cfg),
			Tasks: sfnClient,
			Table: config.MustEnv("APPROVALS_TABLE"),
			Now:   time.Now,
		},
		SagaArn:   config.MustEnv("SAGA_ARN"),
		ImportArn: config.MustEnv("IMPORT_ARN"),
	}
	lambda.Start(a.Handle)
}
