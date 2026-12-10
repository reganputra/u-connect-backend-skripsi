package utils

import "testing"

func TestExtractCloudinaryPublicID(t *testing.T) {
	tests := []struct {
		name         string
		url          string
		wantID       string
		wantResource string
		wantOK       bool
	}{
		{
			name:         "versioned image with nested folder",
			url:          "https://res.cloudinary.com/demo/image/upload/v1712345678/alumni-platform/feed/abc123.jpg",
			wantID:       "alumni-platform/feed/abc123",
			wantResource: "image",
			wantOK:       true,
		},
		{
			name:         "unversioned image",
			url:          "https://res.cloudinary.com/demo/image/upload/alumni-platform/events/banner.webp",
			wantID:       "alumni-platform/events/banner",
			wantResource: "image",
			wantOK:       true,
		},
		{
			name:         "raw file keeps extension",
			url:          "https://res.cloudinary.com/demo/raw/upload/v1700000000/alumni-platform/cv/resume.pdf",
			wantID:       "alumni-platform/cv/resume.pdf",
			wantResource: "raw",
			wantOK:       true,
		},
		{
			name:         "folder starting with v non-numeric is preserved",
			url:          "https://res.cloudinary.com/demo/image/upload/videos/clip.png",
			wantID:       "videos/clip",
			wantResource: "image",
			wantOK:       true,
		},
		{
			name:   "non-cloudinary url",
			url:    "https://example.com/images/photo.jpg",
			wantOK: false,
		},
		{
			name:   "empty url",
			url:    "",
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotID, gotRes, gotOK := ExtractCloudinaryPublicID(tc.url)
			if gotOK != tc.wantOK {
				t.Fatalf("ok = %v, want %v", gotOK, tc.wantOK)
			}
			if !tc.wantOK {
				return
			}
			if gotID != tc.wantID {
				t.Errorf("publicID = %q, want %q", gotID, tc.wantID)
			}
			if gotRes != tc.wantResource {
				t.Errorf("resourceType = %q, want %q", gotRes, tc.wantResource)
			}
		})
	}
}

func TestDeleteAssetsNilClientNoOp(t *testing.T) {
	if err := DeleteAssetByURL(nil, "https://res.cloudinary.com/demo/image/upload/v1/feed/a.jpg"); err != nil {
		t.Fatalf("expected nil error for nil client, got %v", err)
	}
	// Must not panic.
	DeleteAssetsByURLs(nil, []string{"https://res.cloudinary.com/demo/image/upload/v1/feed/a.jpg"})
}
