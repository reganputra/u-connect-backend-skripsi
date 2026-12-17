package config

import (
	"log"
	"os"
	"strings"

	"github.com/reganputra/skripsi-backend/utils"
)

var R2 *utils.R2Client

func ConnectR2() {
	accountID := strings.TrimSpace(os.Getenv("R2_ACCOUNT_ID"))
	accessKeyID := strings.TrimSpace(os.Getenv("R2_ACCESS_KEY_ID"))
	secretAccessKey := strings.TrimSpace(os.Getenv("R2_SECRET_ACCESS_KEY"))
	bucket := strings.TrimSpace(os.Getenv("R2_BUCKET_NAME"))
	publicURL := strings.TrimSpace(os.Getenv("R2_PUBLIC_URL"))

	if accountID == "" || accessKeyID == "" || secretAccessKey == "" || bucket == "" || publicURL == "" {
		log.Fatal("❌ Missing required R2 environment variables (R2_ACCOUNT_ID, R2_ACCESS_KEY_ID, R2_SECRET_ACCESS_KEY, R2_BUCKET_NAME, R2_PUBLIC_URL)")
	}

	client, err := utils.NewR2Client(accountID, accessKeyID, secretAccessKey, bucket, publicURL)
	if err != nil {
		log.Fatalf("❌ Failed to initialize Cloudflare R2: %v", err)
	}

	R2 = client
	log.Println("✅ Cloudflare R2 initialized successfully!")
}
