package main

import (
	"log"
	"os"

	"github.com/reganputra/skripsi-backend/config"
	"github.com/reganputra/skripsi-backend/utils"
)

func main() {
	log.SetOutput(os.Stdout)
	log.SetFlags(log.Ltime | log.Lmsgprefix)

	utils.LoadEnvFile(".env")
	config.ConnectDB()

	if err := config.RunMigrations(config.DB); err != nil {
		log.Fatalf("❌ Migration failed: %v", err)
	}

	if sqlDB, err := config.DB.DB(); err == nil {
		_ = sqlDB.Close()
	}
}
