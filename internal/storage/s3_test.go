package storage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNormalizeS3Endpoint(t *testing.T) {
	cases := []struct {
		endpoint string
		bucket   string
		want     string
	}{
		{"https://s3.dahono.com/bkt-abc", "bkt-abc", "https://s3.dahono.com"},
		{"https://s3.dahono.com/bkt-abc/", "bkt-abc", "https://s3.dahono.com"},
		{"  https://s3.dahono.com/  ", "/bkt-abc/", "https://s3.dahono.com"},
		{"https://s3.dahono.com", "bkt-abc", "https://s3.dahono.com"},
	}
	for _, tc := range cases {
		if got := normalizeS3Endpoint(tc.endpoint, tc.bucket); got != tc.want {
			t.Errorf("normalizeS3Endpoint(%q, %q) = %q, want %q", tc.endpoint, tc.bucket, got, tc.want)
		}
	}
}

func TestCleanObjectKey(t *testing.T) {
	valid := []string{"tenants/abc/img.webp", "/tenants/abc/img.png", "abc/receipts/1.jpg"}
	for _, k := range valid {
		got, ok := CleanObjectKey(k)
		if !ok || strings.HasPrefix(got, "/") {
			t.Errorf("CleanObjectKey(%q) = (%q, %v), want valid trimmed key", k, got, ok)
		}
	}
	invalid := []string{"", "   ", "/", "../secret.txt", "tenants/../secret.txt", "tenants/./a.png", "tenants\\a.png", "tenants/a\x00.png"}
	for _, k := range invalid {
		if got, ok := CleanObjectKey(k); ok {
			t.Errorf("CleanObjectKey(%q) = (%q, true), want false", k, got)
		}
	}
}

func TestS3Store_PublicURLAndPresignGet(t *testing.T) {
	store, err := NewS3Store(S3Config{
		Endpoint:        "https://s3.dahono.com/bkt-abc/",
		Bucket:          "bkt-abc",
		AccessKeyID:     "AKIA_TEST",
		SecretAccessKey: "SECRET_TEST",
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}

	if got := store.PublicURL(""); got != "" {
		t.Errorf("PublicURL empty = %q, want empty", got)
	}
	if got := store.PublicURL("/media/tenants/t1/a.webp"); got != "/media/tenants/t1/a.webp" {
		t.Errorf("PublicURL double /media/ = %q", got)
	}
	if got := store.PublicURL("tenants/t1/a.webp"); got != "/media/tenants/t1/a.webp" {
		t.Errorf("PublicURL key = %q, want /media/tenants/t1/a.webp", got)
	}

	signed, err := store.PresignGet(context.Background(), "tenants/t1/a.webp", 5*time.Minute)
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if !strings.Contains(signed, "X-Amz-Signature=") || !strings.Contains(signed, "X-Amz-Expires=300") {
		t.Errorf("unexpected presigned URL: %s", signed)
	}
}

func TestS3Store_Put(t *testing.T) {
	var gotMethod, gotPath, gotCT string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotCT = r.Header.Get("Content-Type")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	store, err := NewS3Store(S3Config{
		Endpoint:        srv.URL,
		Bucket:          "bkt-test",
		AccessKeyID:     "AKIA_TEST",
		SecretAccessKey: "SECRET_TEST",
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}

	pngHeader := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00}
	key, err := store.Put(context.Background(), "tenant-1", "photo.png", "application/octet-stream", pngHeader)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if gotMethod != http.MethodPut {
		t.Errorf("method = %s, want PUT", gotMethod)
	}
	if !strings.HasPrefix(gotPath, "/bkt-test/tenants/tenant-1/") || !strings.HasSuffix(key, ".png") {
		t.Errorf("unexpected path=%q key=%q", gotPath, key)
	}
	if gotCT != "image/png" {
		t.Errorf("Content-Type = %q, want image/png", gotCT)
	}
}
