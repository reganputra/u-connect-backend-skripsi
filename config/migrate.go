package config

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/reganputra/skripsi-backend/constant"
	"github.com/reganputra/skripsi-backend/models"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// migrationLockID is a fixed Postgres transaction-scoped advisory lock key
// used to serialize concurrent startup migrations across replicas.
const migrationLockID int64 = 72839104

type schemaMigration struct {
	version int64
	name    string
	up      func(tx *gorm.DB) error
}

var versionedMigrations = []schemaMigration{
	{
		version: 1,
		name:    "follows_dedup_and_partial_unique_index",
		up: func(tx *gorm.DB) error {
			if err := cleanupDuplicateFollows(tx); err != nil {
				return fmt.Errorf("cleanup duplicate follows: %w", err)
			}
			// Drop legacy non-partial unique index if present from older GORM AutoMigrate runs.
			if err := tx.Exec(`DROP INDEX IF EXISTS idx_follow_pair`).Error; err != nil {
				return fmt.Errorf("drop legacy idx_follow_pair: %w", err)
			}
			// Partial unique index enforces uniqueness only for non-deleted rows.
			if err := tx.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS ux_follows_pair_active ON follows(follower_id, following_id) WHERE deleted_at IS NULL`).Error; err != nil {
				return fmt.Errorf("create ux_follows_pair_active: %w", err)
			}
			return nil
		},
	},
	{
		version: 2,
		name:    "backfill_missing_partner_profiles",
		up: func(tx *gorm.DB) error {
			return backfillMissingPartnerProfiles(tx)
		},
	},
	{
		version: 3,
		name:    "notifications_undelivered_partial_index",
		up: func(tx *gorm.DB) error {
			if err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_notifications_undelivered ON notifications(created_at) WHERE delivered_at IS NULL AND deleted_at IS NULL`).Error; err != nil {
				return fmt.Errorf("create idx_notifications_undelivered: %w", err)
			}
			return nil
		},
	},
	{
		version: 4,
		name:    "feed_and_group_fk_indexes",
		up: func(tx *gorm.DB) error {
			stmts := []string{
				`CREATE INDEX IF NOT EXISTS idx_posts_user_id ON posts(user_id) WHERE deleted_at IS NULL`,
				`CREATE INDEX IF NOT EXISTS idx_posts_category ON posts(category) WHERE deleted_at IS NULL`,
				`CREATE INDEX IF NOT EXISTS idx_comments_post_parent ON comments(post_id, parent_comment_id) WHERE deleted_at IS NULL`,
				`CREATE INDEX IF NOT EXISTS idx_comments_user_id ON comments(user_id) WHERE deleted_at IS NULL`,
				`CREATE INDEX IF NOT EXISTS idx_reactions_post_id ON reactions(post_id) WHERE deleted_at IS NULL`,
				`CREATE INDEX IF NOT EXISTS idx_reactions_comment_id ON reactions(comment_id) WHERE deleted_at IS NULL`,
				`CREATE INDEX IF NOT EXISTS idx_reactions_user_id ON reactions(user_id) WHERE deleted_at IS NULL`,
				`CREATE INDEX IF NOT EXISTS idx_votes_post_id ON votes(post_id) WHERE deleted_at IS NULL`,
				`CREATE INDEX IF NOT EXISTS idx_votes_comment_id ON votes(comment_id) WHERE deleted_at IS NULL`,
				`CREATE INDEX IF NOT EXISTS idx_votes_user_id ON votes(user_id) WHERE deleted_at IS NULL`,
				`CREATE INDEX IF NOT EXISTS idx_group_articles_group_id ON group_articles(group_id) WHERE deleted_at IS NULL`,
				`CREATE INDEX IF NOT EXISTS idx_group_comments_article_parent ON group_comments(article_id, parent_comment_id) WHERE deleted_at IS NULL`,
			}
			for _, stmt := range stmts {
				if err := tx.Exec(stmt).Error; err != nil {
					return fmt.Errorf("create fk index (%s): %w", stmt, err)
				}
			}
			return nil
		},
	},
}

// LatestSchemaVersion returns the highest defined migration version.
func LatestSchemaVersion() int64 {
	if len(versionedMigrations) == 0 {
		return 0
	}
	return versionedMigrations[len(versionedMigrations)-1].version
}

// CurrentSchemaVersion returns the highest applied migration version recorded
// in schema_migrations (or 0 if none have been applied yet).
func CurrentSchemaVersion(ctx context.Context, db *gorm.DB) (int64, error) {
	var version int64
	err := db.WithContext(ctx).
		Raw(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).
		Scan(&version).Error
	return version, err
}

// RunMigrations performs synchronous, multi-replica-safe schema migration and
// seeding before the HTTP server starts accepting traffic (C-1).
// All DDL and versioned migration steps run inside a transaction guarded by a
// transaction-scoped advisory lock (compatible with PgBouncer transaction pooling).
func RunMigrations(db *gorm.DB) error {
	if err := db.Transaction(func(tx *gorm.DB) error {
		// Serialize concurrent startup across replicas (transaction-scoped lock).
		if err := tx.Exec(`SELECT pg_advisory_xact_lock(?)`, migrationLockID).Error; err != nil {
			return fmt.Errorf("acquire migration lock: %w", err)
		}

		if err := tx.Exec(`
			CREATE TABLE IF NOT EXISTS schema_migrations (
				version BIGINT PRIMARY KEY,
				name TEXT NOT NULL,
				applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
			)
		`).Error; err != nil {
			return fmt.Errorf("create schema_migrations table: %w", err)
		}

		if err := tx.AutoMigrate(
			&models.User{},
			&models.UserProfile{},
			&models.UserExperience{},
			&models.CompanyProfile{},
			&models.PortfolioItem{},
			&models.Post{},
			&models.PostImage{},
			&models.Comment{},
			&models.Reaction{},
			&models.Vote{},
			&models.Group{},
			&models.GroupMember{},
			&models.GroupArticle{},
			&models.GroupArticleImage{},
			&models.GroupComment{},
			&models.GroupReaction{},
			&models.Event{},
			&models.EventAgenda{},
			&models.EventRegistration{},
			&models.Job{},
			&models.JobApplication{},
			&models.Report{},
			&models.Category{},
			&models.MentorRequest{},
			&models.MentoringSession{},
			&models.Follow{},
			&models.Message{},
			&models.Notification{},
			&models.PageView{},
			&models.DailyAnalyticsSnapshot{},
			&models.AdminActivityLog{},
			&models.Announcement{},
		); err != nil {
			return fmt.Errorf("auto-migrate schema: %w", err)
		}

		for _, m := range versionedMigrations {
			var applied int64
			if err := tx.Raw(`SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, m.version).Scan(&applied).Error; err != nil {
				return fmt.Errorf("check migration %d (%s): %w", m.version, m.name, err)
			}
			if applied > 0 {
				continue
			}
			if err := m.up(tx); err != nil {
				return fmt.Errorf("migration %d (%s): %w", m.version, m.name, err)
			}
			if err := tx.Exec(
				`INSERT INTO schema_migrations (version, name) VALUES (?, ?) ON CONFLICT (version) DO NOTHING`,
				m.version, m.name,
			).Error; err != nil {
				return fmt.Errorf("record migration %d (%s): %w", m.version, m.name, err)
			}
			log.Printf("✅ Applied migration %d: %s", m.version, m.name)
		}

		if err := seedGeneralCategory(tx); err != nil {
			return err
		}
		if err := seedAdmin(tx); err != nil {
			return err
		}

		return nil
	}); err != nil {
		return err
	}

	log.Printf("✅ Database migrated successfully (schema version %d)!", LatestSchemaVersion())
	return nil
}

func cleanupDuplicateFollows(tx *gorm.DB) error {
	return tx.Exec(`
		DELETE FROM follows f
		USING (
			SELECT id,
				ROW_NUMBER() OVER (
					PARTITION BY follower_id, following_id
					ORDER BY (deleted_at IS NOT NULL) ASC, created_at DESC, id DESC
				) AS rn
			FROM follows
		) ranked
		WHERE f.id = ranked.id
			AND ranked.rn > 1
	`).Error
}

func seedAdmin(tx *gorm.DB) error {
	email := os.Getenv("ADMIN_EMAIL")
	password := os.Getenv("ADMIN_PASSWORD")
	name := os.Getenv("ADMIN_NAME")

	if email == "" || password == "" {
		log.Println("⚠️  ADMIN_EMAIL or ADMIN_PASSWORD not set — skipping admin seeder")
		return nil
	}

	var count int64
	if err := tx.Model(&models.User{}).Where("role = ?", constant.RoleAdmin).Count(&count).Error; err != nil {
		return fmt.Errorf("check existing admin: %w", err)
	}
	if count > 0 {
		log.Println("ℹ️  Admin user already exists — skipping seeder")
		return nil
	}

	if name == "" {
		name = "Administrator"
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash admin password: %w", err)
	}
	admin := models.User{
		Name:     name,
		Email:    email,
		Password: string(hashed),
		Role:     constant.RoleAdmin,
		IsActive: true,
	}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&admin).Error; err != nil {
		return fmt.Errorf("seed admin user: %w", err)
	}
	log.Printf("✅ Admin user seeded: %s", email)
	return nil
}

func seedGeneralCategory(tx *gorm.DB) error {
	cat := models.Category{Name: "General"}
	res := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "name"}},
		DoNothing: true,
	}).Create(&cat)
	if res.Error != nil {
		return fmt.Errorf("seed General category: %w", res.Error)
	}
	if res.RowsAffected > 0 {
		log.Println("✅ General category seeded")
	}
	return nil
}

func backfillMissingPartnerProfiles(tx *gorm.DB) error {
	var missingUserIDs []uint
	if err := tx.
		Table("users as u").
		Select("u.id").
		Joins("LEFT JOIN user_profiles up ON up.user_id = u.id").
		Where("u.role = ? AND up.user_id IS NULL", constant.RolePartner).
		Scan(&missingUserIDs).Error; err != nil {
		return err
	}
	for _, userID := range missingUserIDs {
		profile := &models.UserProfile{UserID: userID}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}},
			DoNothing: true,
		}).Create(profile).Error; err != nil {
			return err
		}
	}
	if len(missingUserIDs) > 0 {
		log.Printf("✅ Backfilled %d missing partner profiles", len(missingUserIDs))
	}
	return nil
}
