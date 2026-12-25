package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const defaultPresignTTL = 15 * time.Minute

// S3Config holds connection settings for an S3-compatible object store (e.g. Dahono).
type S3Config struct {
	Endpoint         string
	Bucket           string
	Region           string
	AccessKeyID      string
	SecretAccessKey  string
	DisablePathStyle bool
	PresignTTL       time.Duration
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
	bucket := strings.Trim(strings.TrimSpace(cfg.Bucket), "/")
	endpoint := normalizeS3Endpoint(cfg.Endpoint, bucket)
	accessKey := strings.TrimSpace(cfg.AccessKeyID)
	secretKey := strings.TrimSpace(cfg.SecretAccessKey)
	if endpoint == "" || bucket == "" || accessKey == "" || secretKey == "" {
		return nil, errors.New("s3 endpoint, bucket, access key, and secret key are required")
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
		Credentials: credentials.NewStaticCredentialsProvider(accessKey, secretKey, ""),
	}
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
		o.UsePathStyle = !cfg.DisablePathStyle
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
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

	ct := resolveContentType(contentType, ext)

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

// PublicURL returns a stable "/media/<key>" path matching LocalStore.PublicURL.
func (s *S3Store) PublicURL(key string) string {
	k := strings.TrimLeft(strings.TrimSpace(key), "/")
	if k == "" {
		return ""
	}
	if strings.HasPrefix(k, "http://") || strings.HasPrefix(k, "https://") || strings.HasPrefix(k, "data:") {
		return k
	}
	if strings.HasPrefix(k, "media/") {
		return "/" + k
	}
	return "/media/" + k
}

// PresignGet generates a short-lived presigned GET URL for a validated object key.
func (s *S3Store) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	clean, ok := CleanObjectKey(key)
	if !ok {
		return "", errors.New("invalid object key")
	}
	if ttl <= 0 {
		ttl = s.presignTTL
	}
	req, err := s.presigner.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(clean),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("s3 presign get: %w", err)
	}
	return req.URL, nil
}

// Get reads a validated object key from the S3 bucket with a size guard.
func (s *S3Store) Get(ctx context.Context, key string) ([]byte, string, error) {
	clean, ok := CleanObjectKey(key)
	if !ok {
		return nil, "", errors.New("invalid object key")
	}
	resp, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(clean),
	})
	if err != nil {
		return nil, "", fmt.Errorf("s3 get object: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxMediaBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("s3 read object: %w", err)
	}
	if len(data) > MaxMediaBytes {
		return nil, "", ErrMediaTooLarge
	}
	ct := ""
	if resp.ContentType != nil {
		ct = strings.TrimSpace(*resp.ContentType)
	}
	if ct == "" || ct == "application/octet-stream" {
		ct = http.DetectContentType(data)
	}
	return data, ct, nil
}

func resolveContentType(contentType, ext string) string {
	ct := strings.TrimSpace(contentType)
	if ct != "" && ct != "application/octet-stream" {
		return ct
	}
	switch ext {
	case ".webp":
		return "image/webp"
	case ".png":
		return "image/png"
	case ".jpg":
		return "image/jpeg"
	default:
		return "application/octet-stream"
	}
}

func normalizeS3Endpoint(endpoint, bucket string) string {
	ep := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	b := strings.Trim(strings.TrimSpace(bucket), "/")
	if ep != "" && b != "" && strings.HasSuffix(ep, "/"+b) {
		ep = strings.TrimSuffix(ep, "/"+b)
	}
	return ep
}

// CleanObjectKey normalizes and validates an S3 object key against path traversal.
func CleanObjectKey(raw string) (string, bool) {
	k := strings.TrimLeft(strings.TrimSpace(raw), "/")
	if k == "" || strings.ContainsRune(k, '\\') || strings.ContainsRune(k, '\x00') {
		return "", false
	}
	for _, seg := range strings.Split(k, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	return k, true
}
