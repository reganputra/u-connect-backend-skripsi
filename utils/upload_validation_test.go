package utils

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

func buildMultipartFileHeader(t *testing.T, field, filename string, payload []byte) *multipart.FileHeader {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile(field, filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if err := req.ParseMultipartForm(16 << 20); err != nil {
		t.Fatal(err)
	}
	return req.MultipartForm.File[field][0]
}

func TestUploadImageValidationRejectsPDFAndOversizedWithoutCloudinaryCall(t *testing.T) {
	// 1. application/pdf to images field → UploadValidationError (400) before Cloudinary
	pdfHeader := buildMultipartFileHeader(t, "images", "fake.jpg", []byte("%PDF-1.7\n1 0 obj\n<<>>\nendobj\n"))
	_, err := UploadImage(nil, pdfHeader, "alumni-platform/feed")
	var valErr *UploadValidationError
	if !errors.As(err, &valErr) {
		t.Fatalf("expected UploadValidationError for PDF, got %v", err)
	}

	// 2. >5MB valid PNG → UploadValidationError (400) before Cloudinary
	pngMagic := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	bigPNG := append(pngMagic, make([]byte, MaxImageUploadBytes+10)...)
	bigHeader := buildMultipartFileHeader(t, "images", "huge.png", bigPNG)
	_, err = UploadImage(nil, bigHeader, "alumni-platform/feed")
	if !errors.As(err, &valErr) {
		t.Fatalf("expected UploadValidationError for >5MB PNG, got %v", err)
	}

	// 3. Valid small PNG passes ValidateImageFile
	smallPNG := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, make([]byte, 32)...)
	validHeader := buildMultipartFileHeader(t, "images", "ok.png", smallPNG)
	if err := ValidateImageFile(validHeader); err != nil {
		t.Fatalf("expected valid PNG to pass ValidateImageFile, got %v", err)
	}
}

func TestTruncateText(t *testing.T) {
	if got := TruncateText("hello", 10); got != "hello" {
		t.Fatalf("got %q", got)
	}
	if got := TruncateText("hello world", 8); got != "hello..." {
		t.Fatalf("got %q", got)
	}
}
