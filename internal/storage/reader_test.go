package storage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalStore_Get(t *testing.T) {
	dir := t.TempDir()
	st, err := NewLocalStore(dir)
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	minJPEG := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xFF, 0xD9}
	key, err := st.Put(context.Background(), "tenant1", "nota.jpg", "image/jpeg", minJPEG)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	data, ct, err := st.Get(context.Background(), key)
	if err != nil {
		t.Fatalf("Get valid: %v", err)
	}
	if !bytes.Equal(data, minJPEG) || ct != "image/jpeg" {
		t.Fatalf("unexpected Get result: len=%d ct=%s", len(data), ct)
	}

	// Path traversal must be rejected.
	if _, _, err := st.Get(context.Background(), "../etc/passwd"); err == nil {
		t.Fatalf("expected error on path traversal")
	}

	// Oversized file (> MaxMediaBytes) must be rejected.
	bigPath := filepath.Join(dir, "tenant1", "big.bin")
	if err := os.WriteFile(bigPath, make([]byte, MaxMediaBytes+10), 0o644); err != nil {
		t.Fatalf("write big file: %v", err)
	}
	if _, _, err := st.Get(context.Background(), "tenant1/big.bin"); !errors.Is(err, ErrMediaTooLarge) {
		t.Fatalf("expected ErrMediaTooLarge, got %v", err)
	}
}

func TestS3Store_GetKeyValidation(t *testing.T) {
	st := &S3Store{bucket: "test-bucket"}
	if _, _, err := st.Get(context.Background(), "../secret"); err == nil {
		t.Fatalf("expected error for invalid S3 key")
	}
}
