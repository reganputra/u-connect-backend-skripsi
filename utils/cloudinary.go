package utils

import (
	"context"
	"fmt"
	"log"
	"mime/multipart"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/cloudinary/cloudinary-go/v2"
	"github.com/cloudinary/cloudinary-go/v2/api"
	"github.com/cloudinary/cloudinary-go/v2/api/uploader"
)

// UploadImage mengunggah file gambar ke Cloudinary (hanya jpg/jpeg/png/webp).
func UploadImage(cld *cloudinary.Cloudinary, file *multipart.FileHeader, folder string) (string, error) {
	src, err := file.Open()
	if err != nil {
		return "", fmt.Errorf("gagal membuka file: %w", err)
	}
	defer src.Close()

	ctx := context.Background()
	uploadResult, err := cld.Upload.Upload(ctx, src, uploader.UploadParams{
		Folder:         folder,
		AllowedFormats: []string{"jpg", "jpeg", "png", "webp"},
	})
	if err != nil {
		return "", fmt.Errorf("cloudinary upload failed: %w", err)
	}
	if uploadResult.Error.Message != "" {
		return "", fmt.Errorf("cloudinary upload failed: %s", uploadResult.Error.Message)
	}

	return uploadResult.SecureURL, nil
}

// UploadFile mengunggah file jenis apa pun ke Cloudinary (tanpa batasan format).
func UploadFile(cld *cloudinary.Cloudinary, file *multipart.FileHeader, folder string) (string, error) {
	src, err := file.Open()
	if err != nil {
		return "", fmt.Errorf("gagal membuka file: %w", err)
	}
	defer src.Close()

	ctx := context.Background()
	uploadResult, err := cld.Upload.Upload(ctx, src, uploader.UploadParams{
		Folder:       folder,
		ResourceType: "raw",
		Type:         api.Upload,
	})
	if err != nil {
		// Beberapa akun Cloudinary mengklasifikasikan PDF sebagai aset berbasis gambar.
		// Coba lagi dengan resource_type auto untuk menghindari false negatives pada file yang valid.
		_, seekErr := src.Seek(0, 0)
		if seekErr != nil {
			return "", fmt.Errorf("cloudinary upload failed: %w", err)
		}

		uploadResult, err = cld.Upload.Upload(ctx, src, uploader.UploadParams{
			Folder:       folder,
			ResourceType: "auto",
			Type:         api.Upload,
		})
	}
	if err != nil {
		return "", fmt.Errorf("cloudinary upload failed: %w", err)
	}
	if uploadResult.Error.Message != "" {
		return "", fmt.Errorf("cloudinary upload failed: %s", uploadResult.Error.Message)
	}
	if uploadResult.Type != api.Upload.String() {
		return "", fmt.Errorf("cloudinary upload invalid delivery (type=%s): expected upload", uploadResult.Type)
	}

	return uploadResult.SecureURL, nil
}

// ExtractCloudinaryPublicID extracts the public_id and resource_type from a
// Cloudinary delivery URL (e.g. https://res.cloudinary.com/<cloud>/image/upload/v123/folder/id.jpg).
func ExtractCloudinaryPublicID(assetURL string) (publicID string, resourceType string, ok bool) {
	parsed, err := url.Parse(strings.TrimSpace(assetURL))
	if err != nil || parsed.Host == "" {
		return "", "", false
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "res.cloudinary.com" && !strings.HasSuffix(host, ".cloudinary.com") {
		return "", "", false
	}

	rawSegments := strings.Split(strings.TrimPrefix(parsed.Path, "/"), "/")
	if len(rawSegments) < 4 {
		return "", "", false
	}

	// Layout: /<cloud_name>/<resource_type>/<delivery_type>/[v<version>/]<folder...>/<file>
	resourceType = rawSegments[1]
	deliveryIdx := -1
	for i := 2; i < len(rawSegments); i++ {
		switch rawSegments[i] {
		case "upload", "authenticated", "private":
			deliveryIdx = i
		}
		if deliveryIdx != -1 {
			break
		}
	}
	if deliveryIdx == -1 || deliveryIdx+1 >= len(rawSegments) {
		return "", "", false
	}

	rest := rawSegments[deliveryIdx+1:]
	// Skip optional version segment (e.g. "v1700000000").
	if len(rest) > 1 && isCloudinaryVersionSegment(rest[0]) {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return "", "", false
	}

	joined := strings.Join(rest, "/")
	if resourceType != "raw" {
		if ext := path.Ext(joined); ext != "" {
			joined = strings.TrimSuffix(joined, ext)
		}
	}
	if joined == "" {
		return "", "", false
	}
	return joined, resourceType, true
}

func isCloudinaryVersionSegment(seg string) bool {
	if len(seg) < 2 || seg[0] != 'v' {
		return false
	}
	for i := 1; i < len(seg); i++ {
		if seg[i] < '0' || seg[i] > '9' {
			return false
		}
	}
	return true
}

// DeleteAssetByURL deletes a previously uploaded Cloudinary asset by its SecureURL.
// It is a no-op if cld is nil or assetURL is empty/non-Cloudinary.
func DeleteAssetByURL(cld *cloudinary.Cloudinary, assetURL string) error {
	if cld == nil || strings.TrimSpace(assetURL) == "" {
		return nil
	}
	publicID, resourceType, ok := ExtractCloudinaryPublicID(assetURL)
	if !ok {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	res, err := cld.Upload.Destroy(ctx, uploader.DestroyParams{
		PublicID:     publicID,
		ResourceType: resourceType,
	})
	if err != nil {
		return fmt.Errorf("cloudinary destroy %q failed: %w", publicID, err)
	}
	if res != nil && res.Error.Message != "" {
		return fmt.Errorf("cloudinary destroy %q failed: %s", publicID, res.Error.Message)
	}
	return nil
}

// DeleteAssetsByURLs performs best-effort cleanup of uploaded Cloudinary assets
// (e.g. compensating after a partial multi-file upload or rolled-back DB transaction).
func DeleteAssetsByURLs(cld *cloudinary.Cloudinary, urls []string) {
	if cld == nil || len(urls) == 0 {
		return
	}
	for _, u := range urls {
		if strings.TrimSpace(u) == "" {
			continue
		}
		if err := DeleteAssetByURL(cld, u); err != nil {
			log.Printf("⚠️  Failed to cleanup Cloudinary asset %s: %v", u, err)
		}
	}
}
