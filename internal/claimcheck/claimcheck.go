package claimcheck

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// Ref points at a payload in S3. Step Functions caps state input and output at
// 256 KiB, so large payloads travel through the state machine as a Ref.
type Ref struct {
	Bucket string `json:"bucket"`
	Key    string `json:"key"`
}

type S3API interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

type Getter interface {
	GetJSON(ctx context.Context, ref Ref, v any) error
}

type Putter interface {
	PutJSON(ctx context.Context, key string, v any) (Ref, error)
}

type RawPutter interface {
	Put(ctx context.Context, key string, body []byte, contentType string) (Ref, error)
}

type Store struct {
	Client S3API
	Bucket string
}

func (s *Store) PutJSON(ctx context.Context, key string, v any) (Ref, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return Ref{}, fmt.Errorf("marshal %s: %w", key, err)
	}
	return s.Put(ctx, key, body, "application/json")
}

func (s *Store) Put(ctx context.Context, key string, body []byte, contentType string) (Ref, error) {
	_, err := s.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(s.Bucket),
		Key:         aws.String(key),
		Body:        bytes.NewReader(body),
		ContentType: aws.String(contentType),
	})
	if err != nil {
		return Ref{}, fmt.Errorf("put s3://%s/%s: %w", s.Bucket, key, err)
	}
	return Ref{Bucket: s.Bucket, Key: key}, nil
}

func (s *Store) GetJSON(ctx context.Context, ref Ref, v any) error {
	body, err := s.Get(ctx, ref)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("decode s3://%s/%s: %w", ref.Bucket, ref.Key, err)
	}
	return nil
}

func (s *Store) Get(ctx context.Context, ref Ref) ([]byte, error) {
	out, err := s.Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(ref.Bucket),
		Key:    aws.String(ref.Key),
	})
	if err != nil {
		return nil, fmt.Errorf("get s3://%s/%s: %w", ref.Bucket, ref.Key, err)
	}
	defer func() { _ = out.Body.Close() }()
	body, err := io.ReadAll(out.Body)
	if err != nil {
		return nil, fmt.Errorf("read s3://%s/%s: %w", ref.Bucket, ref.Key, err)
	}
	return body, nil
}
