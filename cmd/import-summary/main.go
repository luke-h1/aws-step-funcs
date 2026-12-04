package main

import (
	"context"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/luke-h1/aws-step-funcs/internal/claimcheck"
	"github.com/luke-h1/aws-step-funcs/internal/config"
	"github.com/luke-h1/aws-step-funcs/internal/imports"
	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
)

func main() {
	config.InitLogger()
	cfg := config.AWS(context.Background())
	r := &imports.Results{Store: &claimcheck.Store{Client: s3.NewFromConfig(cfg), Bucket: config.MustEnv("RESULTS_BUCKET")}}
	lambda.Start(sfnerr.Handler(r.Handle))
}
