package config

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
)

func InitLogger() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
}

func AWS(ctx context.Context) aws.Config {
	return Must(awsconfig.LoadDefaultConfig(ctx))
}

func MustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		return Must("", fmt.Errorf("%s is required", key))
	}
	return v
}

func MustEnvInt64(key string) int64 {
	v, err := strconv.ParseInt(MustEnv(key), 10, 64)
	if err != nil {
		return Must(int64(0), fmt.Errorf("%s: %w", key, err))
	}
	return v
}

func Must[T any](v T, err error) T {
	if err != nil {
		slog.Error("cold start failed", "err", err)
		os.Exit(1)
	}
	return v
}
