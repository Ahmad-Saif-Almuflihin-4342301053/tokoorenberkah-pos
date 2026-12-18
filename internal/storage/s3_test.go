package storage

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestNewS3StoreValidation(t *testing.T) {
	if _, err := NewS3Store(S3Config{}); err == nil {
		t.Fatal("expected error when endpoint and bucket are empty")
	}
	store, err := NewS3Store(S3Config{
		Endpoint:        "https://s3.dahono.example.com",
		Bucket:          "orenberkah-media",
		AccessKeyID:     "test-key",
		SecretAccessKey: "test-secret",
		PresignTTL:      5 * time.Minute,
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}
	if url := store.PublicURL(""); url != "" {
		t.Fatalf("expected empty url for empty key, got %q", url)
	}
	presigned := store.PublicURL("tenants/t1/abc.webp")
	if !strings.Contains(presigned, "X-Amz-Signature=") || !strings.Contains(presigned, "orenberkah-media/tenants/t1/abc.webp") {
		t.Fatalf("unexpected presigned URL: %q", presigned)
	}
}

func TestS3StorePutValidation(t *testing.T) {
	store, err := NewS3Store(S3Config{
		Endpoint:        "https://s3.dahono.example.com",
		Bucket:          "orenberkah-media",
		AccessKeyID:     "test-key",
		SecretAccessKey: "test-secret",
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}
	if _, err := store.Put(context.Background(), "t1", "empty.webp", "image/webp", nil); err != ErrMediaTooLarge {
		t.Fatalf("expected ErrMediaTooLarge, got %v", err)
	}
	if _, err := store.Put(context.Background(), "t1", "doc.pdf", "application/pdf", []byte("hello")); err != ErrUnsupportedMedia {
		t.Fatalf("expected ErrUnsupportedMedia, got %v", err)
	}
}
