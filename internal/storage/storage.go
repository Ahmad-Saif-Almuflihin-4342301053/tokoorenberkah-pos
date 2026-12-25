package storage

import (
	"context"
	"time"
)

// Store persists tenant media files (WebP/PNG/JPG) outside PostgreSQL.
type Store interface {
	Put(ctx context.Context, tenantID, filename, contentType string, data []byte) (key string, err error)
	PublicURL(key string) string
}

// Presigner generates short-lived signed GET URLs for private object storage.
type Presigner interface {
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
}

// Reader reads raw object bytes and content-type from storage.
type Reader interface {
	Get(ctx context.Context, key string) ([]byte, string, error)
}
