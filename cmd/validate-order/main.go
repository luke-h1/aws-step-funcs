package main

import (
	"context"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/config"
	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
	"github.com/luke-h1/aws-step-funcs/internal/validate"
)

func main() {
	config.InitLogger()
	cfg := config.AWS(context.Background())
	h := &validate.Handler{
		Orders:        &claimcheck.Store{Client: s3.NewFromConfig(cfg)},
		MaxTotalMinor: config.MustEnvInt64("MAX_ORDER_TOTAL_MINOR"),
	}
	lambda.Start(sfnerr.Handler(h.Handle))
}
