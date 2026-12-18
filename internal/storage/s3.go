package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const defaultPresignTTL = 15 * time.Minute

// S3Config holds connection settings for an S3-compatible object store (e.g. Dahono).
type S3Config struct {
	Endpoint        string
	Bucket          string
	Region          string
	AccessKeyID     string
	SecretAccessKey string
	PresignTTL      time.Duration
}

// S3Store persists media objects in a private S3-compatible bucket and serves presigned GET URLs.
type S3Store struct {
	client     *s3.Client
	presigner  *s3.PresignClient
	bucket     string
	presignTTL time.Duration
}

// NewS3Store initializes an S3Store configured for path-style S3-compatible endpoints.
func NewS3Store(cfg S3Config) (*S3Store, error) {
	endpoint := strings.TrimSpace(cfg.Endpoint)
	bucket := strings.TrimSpace(cfg.Bucket)
	if endpoint == "" || bucket == "" {
		return nil, errors.New("s3 endpoint and bucket are required")
	}
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = "us-east-1"
	}
	ttl := cfg.PresignTTL
	if ttl <= 0 {
		ttl = defaultPresignTTL
	}

	awsCfg := aws.Config{
		Region:      region,
		Credentials: credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
	}
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
		o.UsePathStyle = true
	})

	return &S3Store{
		client:     client,
		presigner:  s3.NewPresignClient(client),
		bucket:     bucket,
		presignTTL: ttl,
	}, nil
}

// Put validates size and MIME type, then uploads the object under tenants/<tenantID>/<random>.<ext>.
func (s *S3Store) Put(ctx context.Context, tenantID, filename, contentType string, data []byte) (string, error) {
	if len(data) == 0 || len(data) > MaxMediaBytes {
		return "", ErrMediaTooLarge
	}
	ext, ok := resolveImageExt(contentType, filename, data)
	if !ok {
		return "", ErrUnsupportedMedia
	}
	safeTenant := sanitizeSegment(tenantID)
	if safeTenant == "" {
		return "", errors.New("tenant id tidak valid")
	}

	randBytes := make([]byte, 12)
	if _, err := rand.Read(randBytes); err != nil {
		return "", fmt.Errorf("generate filename: %w", err)
	}
	key := fmt.Sprintf("tenants/%s/%s%s", safeTenant, hex.EncodeToString(randBytes), ext)

	ct := strings.TrimSpace(contentType)
	if ct == "" {
		ct = "application/octet-stream"
	}

	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(s.bucket),
		Key:         aws.String(key),
		Body:        bytes.NewReader(data),
		ContentType: aws.String(ct),
	})
	if err != nil {
		return "", fmt.Errorf("s3 put object: %w", err)
	}
	return key, nil
}

// PublicURL returns a short-lived presigned GET URL for a private bucket object key.
func (s *S3Store) PublicURL(key string) string {
	k := strings.TrimLeft(strings.TrimSpace(key), "/")
	if k == "" {
		return ""
	}
	if strings.HasPrefix(k, "http://") || strings.HasPrefix(k, "https://") || strings.HasPrefix(k, "data:") {
		return k
	}
	req, err := s.presigner.PresignGetObject(context.Background(), &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(k),
	}, s3.WithPresignExpires(s.presignTTL))
	if err != nil {
		return ""
	}
	return req.URL
}
