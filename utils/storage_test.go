package utils

import (
	"strings"
	"testing"
	"time"
)

func TestExtractR2ObjectKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		baseURL string
		asset   string
		wantKey string
		wantOK  bool
	}{
		{
			name:    "valid r2.dev public URL",
			baseURL: "https://pub-abc123.r2.dev",
			asset:   "https://pub-abc123.r2.dev/alumni-platform/feed/deadbeef.webp",
			wantKey: "alumni-platform/feed/deadbeef.webp",
			wantOK:  true,
		},
		{
			name:    "valid custom domain with trailing slash on base",
			baseURL: "https://cdn.example.com/",
			asset:   "https://cdn.example.com/alumni-platform/resumes/cv123.pdf",
			wantKey: "alumni-platform/resumes/cv123.pdf",
			wantOK:  true,
		},
		{
			name:    "foreign host rejected",
			baseURL: "https://cdn.example.com",
			asset:   "https://evil.com/alumni-platform/feed/abc.jpg",
			wantKey: "",
			wantOK:  false,
		},
		{
			name:    "empty asset rejected",
			baseURL: "https://cdn.example.com",
			asset:   "",
			wantKey: "",
			wantOK:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := ExtractR2ObjectKey(tt.baseURL, tt.asset)
			if ok != tt.wantOK || got != tt.wantKey {
				t.Fatalf("ExtractR2ObjectKey(%q, %q) = (%q, %v), want (%q, %v)",
					tt.baseURL, tt.asset, got, ok, tt.wantKey, tt.wantOK)
			}
		})
	}
}

func TestNewR2ClientAndPresign(t *testing.T) {
	t.Parallel()

	if _, err := NewR2Client("", "ak", "sk", "bucket", "https://cdn.example.com"); err == nil {
		t.Fatal("expected error for missing accountID")
	}

	client, err := NewR2Client("acct123", "access", "secret", "my-bucket", "https://cdn.example.com/")
	if err != nil {
		t.Fatalf("NewR2Client: %v", err)
	}
	if client.PublicURL != "https://cdn.example.com" {
		t.Fatalf("PublicURL=%q, want trimmed URL", client.PublicURL)
	}

	signed, err := BuildTemporaryDownloadURL(client, "https://cdn.example.com/alumni-platform/resumes/cv.pdf", time.Hour)
	if err != nil {
		t.Fatalf("BuildTemporaryDownloadURL: %v", err)
	}
	if !strings.Contains(signed, "acct123.r2.cloudflarestorage.com") || !strings.Contains(signed, "X-Amz-Signature=") {
		t.Fatalf("unexpected presigned URL: %s", signed)
	}

	// Nil client delete is a safe no-op.
	if err := DeleteAssetByURL(nil, "https://cdn.example.com/a.jpg"); err != nil {
		t.Fatalf("nil DeleteAssetByURL error: %v", err)
	}
}
