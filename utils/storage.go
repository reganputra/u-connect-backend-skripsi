package utils

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const (
	// MaxImageUploadBytes caps image uploads to 5 MB before uploading to R2 (L-4).
	MaxImageUploadBytes int64 = 5 << 20
	// MaxRawFileUploadBytes caps raw/document uploads (e.g. PDF resume) to 10 MB (L-4).
	MaxRawFileUploadBytes int64 = 10 << 20
)

var allowedImageMIMEs = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
}

var allowedRawFileMIMEs = map[string]string{
	"application/pdf":    ".pdf",
	"image/jpeg":         ".jpg",
	"image/png":          ".png",
	"image/webp":         ".webp",
	"application/zip":    ".zip", // docx/xlsx are ZIP containers when sniffed by DetectContentType
	"application/msword": ".doc",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document": ".docx",
}

// UploadValidationError is returned when a multipart upload fails size or MIME
// checks before touching object storage, so controllers map it to HTTP 400 (L-4).
type UploadValidationError struct {
	Message string
}

func (e *UploadValidationError) Error() string { return e.Message }

// R2Client wraps an S3-compatible Cloudflare R2 bucket client.
type R2Client struct {
	s3        *s3.Client
	presign   *s3.PresignClient
	Bucket    string
	PublicURL string // e.g. https://pub-xxxx.r2.dev or https://cdn.yourdomain.com (no trailing slash)
}

// NewR2Client initializes an S3-compatible client targeting Cloudflare R2.
func NewR2Client(accountID, accessKeyID, secretAccessKey, bucket, publicURL string) (*R2Client, error) {
	if accountID == "" || accessKeyID == "" || secretAccessKey == "" || bucket == "" || publicURL == "" {
		return nil, fmt.Errorf("missing required R2 configuration")
	}

	cfg, err := awsconfig.LoadDefaultConfig(
		context.Background(),
		awsconfig.WithRegion("auto"),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(accessKeyID, secretAccessKey, "")),
	)
	if err != nil {
		return nil, fmt.Errorf("load R2 aws config: %w", err)
	}

	endpoint := fmt.Sprintf("https://%s.r2.cloudflarestorage.com", strings.TrimSpace(accountID))
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
	})

	return &R2Client{
		s3:        client,
		presign:   s3.NewPresignClient(client),
		Bucket:    strings.TrimSpace(bucket),
		PublicURL: strings.TrimRight(strings.TrimSpace(publicURL), "/"),
	}, nil
}

// ValidateImageFile verifies size <= 5MB and sniffs the file's real MIME type
// against image/jpeg, image/png, or image/webp before uploading (L-4).
func ValidateImageFile(file *multipart.FileHeader) error {
	_, err := validateImageAndMIME(file)
	return err
}

func validateImageAndMIME(file *multipart.FileHeader) (string, error) {
	if file == nil {
		return "", &UploadValidationError{Message: "file gambar tidak valid"}
	}
	if file.Size <= 0 {
		return "", &UploadValidationError{Message: "file gambar kosong"}
	}
	if file.Size > MaxImageUploadBytes {
		return "", &UploadValidationError{Message: "ukuran gambar maksimal 5MB"}
	}
	detected, err := sniffMultipartMIME(file)
	if err != nil {
		return "", &UploadValidationError{Message: "gagal membaca file gambar"}
	}
	if _, ok := allowedImageMIMEs[detected]; !ok {
		return "", &UploadValidationError{Message: "format gambar tidak didukung: hanya jpg, png, atau webp"}
	}
	return detected, nil
}

// ValidateRawFile verifies size <= 10MB and sniffs allowed document/image MIME types (L-4).
func ValidateRawFile(file *multipart.FileHeader) error {
	_, err := validateRawAndMIME(file)
	return err
}

func validateRawAndMIME(file *multipart.FileHeader) (string, error) {
	if file == nil {
		return "", &UploadValidationError{Message: "file tidak valid"}
	}
	if file.Size <= 0 {
		return "", &UploadValidationError{Message: "file kosong"}
	}
	if file.Size > MaxRawFileUploadBytes {
		return "", &UploadValidationError{Message: "ukuran file maksimal 10MB"}
	}
	detected, err := sniffMultipartMIME(file)
	if err != nil {
		return "", &UploadValidationError{Message: "gagal membaca file"}
	}
	if _, ok := allowedRawFileMIMEs[detected]; !ok {
		return "", &UploadValidationError{Message: "format file tidak didukung"}
	}
	return detected, nil
}

func sniffMultipartMIME(file *multipart.FileHeader) (string, error) {
	src, err := file.Open()
	if err != nil {
		return "", err
	}
	defer src.Close()

	buf := make([]byte, 512)
	n, readErr := src.Read(buf)
	if readErr != nil && readErr != io.EOF {
		return "", readErr
	}
	return http.DetectContentType(buf[:n]), nil
}

func randomObjectKey(folder, ext string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate object key: %w", err)
	}
	prefix := strings.Trim(folder, "/")
	name := hex.EncodeToString(b[:]) + ext
	if prefix == "" {
		return name, nil
	}
	return prefix + "/" + name, nil
}

// UploadImage validates size & MIME (jpg/png/webp, <=5MB) and uploads to Cloudflare R2.
func UploadImage(r2 *R2Client, file *multipart.FileHeader, folder string) (string, error) {
	detectedMIME, err := validateImageAndMIME(file)
	if err != nil {
		return "", err
	}
	if r2 == nil || r2.s3 == nil {
		return "", fmt.Errorf("R2 storage client is not initialized")
	}

	ext := allowedImageMIMEs[detectedMIME]
	key, err := randomObjectKey(folder, ext)
	if err != nil {
		return "", err
	}

	src, err := file.Open()
	if err != nil {
		return "", fmt.Errorf("gagal membuka file: %w", err)
	}
	defer src.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	_, err = r2.s3.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(r2.Bucket),
		Key:           aws.String(key),
		Body:          src,
		ContentLength: aws.Int64(file.Size),
		ContentType:   aws.String(detectedMIME),
		CacheControl:  aws.String("public, max-age=31536000, immutable"),
	})
	if err != nil {
		return "", fmt.Errorf("R2 image upload failed: %w", err)
	}

	return r2.PublicURL + "/" + key, nil
}

// UploadFile validates size & MIME (PDF/DOC/DOCX/ZIP/images, <=10MB) and uploads to Cloudflare R2.
func UploadFile(r2 *R2Client, file *multipart.FileHeader, folder string) (string, error) {
	detectedMIME, err := validateRawAndMIME(file)
	if err != nil {
		return "", err
	}
	if r2 == nil || r2.s3 == nil {
		return "", fmt.Errorf("R2 storage client is not initialized")
	}

	// Preserve .docx/.xlsx extension if sniffed as application/zip.
	ext := allowedRawFileMIMEs[detectedMIME]
	if detectedMIME == "application/zip" {
		if origExt := strings.ToLower(path.Ext(file.Filename)); origExt == ".docx" || origExt == ".xlsx" {
			ext = origExt
		}
	}

	key, err := randomObjectKey(folder, ext)
	if err != nil {
		return "", err
	}

	src, err := file.Open()
	if err != nil {
		return "", fmt.Errorf("gagal membuka file: %w", err)
	}
	defer src.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	_, err = r2.s3.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(r2.Bucket),
		Key:           aws.String(key),
		Body:          src,
		ContentLength: aws.Int64(file.Size),
		ContentType:   aws.String(detectedMIME),
	})
	if err != nil {
		return "", fmt.Errorf("R2 file upload failed: %w", err)
	}

	return r2.PublicURL + "/" + key, nil
}

// ExtractR2ObjectKey extracts the bucket object key from a public R2 URL.
// Returns ("", false) if assetURL does not belong to publicBaseURL.
func ExtractR2ObjectKey(publicBaseURL, assetURL string) (string, bool) {
	base := strings.TrimRight(strings.TrimSpace(publicBaseURL), "/")
	raw := strings.TrimSpace(assetURL)
	if base == "" || raw == "" {
		return "", false
	}

	baseParsed, err := url.Parse(base)
	if err != nil || baseParsed.Host == "" {
		return "", false
	}
	assetParsed, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(assetParsed.Host, baseParsed.Host) {
		return "", false
	}

	basePath := strings.TrimRight(baseParsed.Path, "/")
	if basePath != "" && !strings.HasPrefix(assetParsed.Path, basePath+"/") {
		return "", false
	}
	key := strings.TrimPrefix(strings.TrimPrefix(assetParsed.Path, basePath), "/")
	if key == "" {
		return "", false
	}
	return key, true
}

// DeleteAssetByURL deletes a previously uploaded R2 object by its public URL.
// It is a no-op if r2 is nil or assetURL does not belong to this bucket.
func DeleteAssetByURL(r2 *R2Client, assetURL string) error {
	if r2 == nil || r2.s3 == nil || strings.TrimSpace(assetURL) == "" {
		return nil
	}
	key, ok := ExtractR2ObjectKey(r2.PublicURL, assetURL)
	if !ok {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := r2.s3.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(r2.Bucket),
		Key:    aws.String(key),
	}); err != nil {
		return fmt.Errorf("R2 delete %q failed: %w", key, err)
	}
	return nil
}

// DeleteAssetsByURLs performs best-effort cleanup of uploaded R2 objects
// (e.g. compensating after a partial multi-file upload or rolled-back DB transaction).
func DeleteAssetsByURLs(r2 *R2Client, urls []string) {
	if r2 == nil || len(urls) == 0 {
		return
	}
	for _, u := range urls {
		if strings.TrimSpace(u) == "" {
			continue
		}
		if err := DeleteAssetByURL(r2, u); err != nil {
			log.Printf("⚠️  Failed to cleanup R2 object %s: %v", u, err)
		}
	}
}

// BuildTemporaryDownloadURL generates a time-limited presigned GET URL for an R2 object.
func BuildTemporaryDownloadURL(r2 *R2Client, assetURL string, ttl time.Duration) (string, error) {
	if r2 == nil || r2.presign == nil {
		return "", fmt.Errorf("R2 storage client is not initialized")
	}
	key, ok := ExtractR2ObjectKey(r2.PublicURL, assetURL)
	if !ok {
		return "", fmt.Errorf("asset URL does not belong to configured R2 bucket")
	}
	if ttl <= 0 {
		ttl = time.Hour
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	req, err := r2.presign.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(r2.Bucket),
		Key:    aws.String(key),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("R2 presign %q failed: %w", key, err)
	}
	return req.URL, nil
}
