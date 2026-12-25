package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const MaxMediaBytes = 2 * 1024 * 1024 // 2 MB

var (
	ErrMediaTooLarge    = errors.New("ukuran file melebihi batas 2 MB")
	ErrUnsupportedMedia = errors.New("format gambar harus WebP, PNG, atau JPEG")
)

// LocalStore persists validated media files on the local filesystem.
type LocalStore struct {
	baseDir string
}

// NewLocalStore creates a LocalStore rooted at baseDir.
func NewLocalStore(baseDir string) (*LocalStore, error) {
	clean := filepath.Clean(baseDir)
	if clean == "." || clean == "" {
		clean = "storage/public"
	}
	if err := os.MkdirAll(clean, 0o755); err != nil {
		return nil, fmt.Errorf("create storage dir: %w", err)
	}
	return &LocalStore{baseDir: clean}, nil
}

// Put validates size and MIME type, then writes bytes under <baseDir>/<tenantID>/<random>.<ext>.
func (s *LocalStore) Put(_ context.Context, tenantID, filename, contentType string, data []byte) (string, error) {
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
	name := hex.EncodeToString(randBytes) + ext

	relKey := filepath.ToSlash(filepath.Join(safeTenant, name))
	targetDir := filepath.Join(s.baseDir, safeTenant)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return "", fmt.Errorf("mkdir tenant media: %w", err)
	}
	targetPath := filepath.Join(targetDir, name)
	if err := os.WriteFile(targetPath, data, 0o644); err != nil {
		return "", fmt.Errorf("write media file: %w", err)
	}
	return relKey, nil
}

// PublicURL maps an opaque storage key to its HTTP path.
func (s *LocalStore) PublicURL(key string) string {
	k := strings.TrimLeft(strings.TrimSpace(key), "/")
	if k == "" {
		return ""
	}
	if strings.HasPrefix(k, "http://") || strings.HasPrefix(k, "https://") || strings.HasPrefix(k, "data:") || strings.HasPrefix(k, "media/") {
		return "/" + strings.TrimPrefix(k, "/")
	}
	return "/media/" + k
}

// FileServer returns an HTTP handler serving files rooted at baseDir under "/media/".
func (s *LocalStore) FileServer() http.Handler {
	return http.StripPrefix("/media/", http.FileServer(http.Dir(s.baseDir)))
}

// Get reads a validated object key from baseDir with path-traversal and size guards.
func (s *LocalStore) Get(_ context.Context, key string) ([]byte, string, error) {
	clean, ok := CleanObjectKey(key)
	if !ok {
		return nil, "", errors.New("invalid object key")
	}
	baseAbs, err := filepath.Abs(s.baseDir)
	if err != nil {
		return nil, "", fmt.Errorf("resolve base dir: %w", err)
	}
	targetAbs, err := filepath.Abs(filepath.Join(baseAbs, filepath.FromSlash(clean)))
	if err != nil {
		return nil, "", fmt.Errorf("resolve object path: %w", err)
	}
	rel, err := filepath.Rel(baseAbs, targetAbs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, "", errors.New("invalid object path")
	}
	f, err := os.Open(targetAbs)
	if err != nil {
		return nil, "", fmt.Errorf("open media file: %w", err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, MaxMediaBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("read media file: %w", err)
	}
	if len(data) > MaxMediaBytes {
		return nil, "", ErrMediaTooLarge
	}
	ct := http.DetectContentType(data)
	return data, ct, nil
}

func resolveImageExt(contentType, filename string, data []byte) (string, bool) {
	detected := http.DetectContentType(data)
	ct := strings.ToLower(strings.TrimSpace(contentType))
	switch {
	case detected == "image/webp" || ct == "image/webp":
		return ".webp", true
	case detected == "image/png" || ct == "image/png":
		return ".png", true
	case detected == "image/jpeg" || ct == "image/jpeg":
		return ".jpg", true
	}
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".webp":
		return ".webp", true
	case ".png":
		return ".png", true
	case ".jpg", ".jpeg":
		return ".jpg", true
	default:
		return "", false
	}
}

func sanitizeSegment(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
