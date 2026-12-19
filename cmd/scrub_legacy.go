package cmd

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"strings"

	"github.com/EbadiDev/anahix-server/internal/config"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/pkg/crypto"
	"github.com/EbadiDev/anahix-server/pkg/orm"
	"github.com/EbadiDev/anahix-server/pkg/secretstore"
	"github.com/spf13/cobra"
	"gorm.io/gorm"
)

var (
	scrubApply      bool
	scrubConfigPath string
)

var scrubLegacyCmd = &cobra.Command{
	Use:   "scrub-legacy",
	Short: "Disable legacy seeded credentials and scrub payloads embedded in instructions",
	Run: func(cmd *cobra.Command, args []string) {
		cfg, err := config.LoadConfig(scrubConfigPath)
		if err != nil {
			log.Fatalf("Failed to load config: %v", err)
		}
		db, err := orm.InitPostgres(cfg.Postgres, false)
		if err != nil {
			log.Printf("⚠️ Postgres unavailable (%v); using local SQLite anahix.db", err)
			db, err = orm.InitLocalSQLite("anahix.db")
			if err != nil {
				log.Fatalf("Database initialization failed: %v", err)
			}
		}
		if v, vErr := crypto.NewVault(cfg.Vault.MasterKey); vErr == nil {
			secretstore.SetVault(v)
			encryptExistingSecrets(db)
		}
		runScrubLegacy(db, scrubApply)
	},
}

func init() {
	scrubLegacyCmd.Flags().BoolVar(&scrubApply, "apply", false, "Apply changes (default is dry-run)")
	scrubLegacyCmd.Flags().StringVarP(&scrubConfigPath, "config", "c", "etc/config.yaml", "Path to config file")
	rootCmd.AddCommand(scrubLegacyCmd)
}

func randomPasswordHash() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	u := model.AdminUser{}
	if err := u.SetPassword(hex.EncodeToString(buf)); err != nil {
		return "", err
	}
	return u.PasswordHash, nil
}

func runScrubLegacy(db *gorm.DB, apply bool) {
	mode := "DRY-RUN"
	if apply {
		mode = "APPLY"
	}
	log.Printf("🧹 [ScrubLegacy] mode=%s", mode)

	// 1. Disable legacy seeded AdminUser accounts with known passwords.
	var adminUsers []model.AdminUser
	_ = db.Find(&adminUsers).Error
	for i := range adminUsers {
		u := &adminUsers[i]
		legacy := strings.EqualFold(u.Username, "admin") ||
			strings.EqualFold(u.Username, "yasinnasiry18@gmail.com")
		if !legacy {
			continue
		}
		log.Printf("  - legacy admin account found: %s (id=%s)", u.Username, u.ID)
		if apply {
			hash, err := randomPasswordHash()
			if err != nil {
				log.Printf("    failed to generate replacement hash: %v", err)
				continue
			}
			if err := db.Model(&model.AdminUser{}).Where("id = ?", u.ID).Updates(map[string]interface{}{
				"is_active":     false,
				"block_reason":  "legacy seeded account disabled by scrub-legacy",
				"password_hash": hash,
			}).Error; err != nil {
				log.Printf("    failed to disable: %v", err)
			}
		}
	}

	// 2. Clear known passwords / admin flags on legacy seeded customer accounts.
	var customers []model.Customer
	_ = db.Where("LOWER(email) IN ? OR phone IN ?", []string{"yasinnasiry18@gmail.com"}, []string{"09187456325", "09928376377"}).Find(&customers).Error
	for i := range customers {
		c := &customers[i]
		legacyPhone := c.Phone == "09187456325" || c.Phone == "09928376377"
		legacyEmail := strings.EqualFold(c.Email, "yasinnasiry18@gmail.com")
		if !legacyPhone && !legacyEmail && !c.IsAdmin {
			continue
		}
		log.Printf("  - legacy customer account found: %s / %s (is_admin=%v, legacy_identity=%v)", c.Phone, c.Email, c.IsAdmin, legacyPhone || legacyEmail)
		if apply {
			updates := map[string]interface{}{}
			if legacyPhone || legacyEmail {
				updates["password_hash"] = ""
			}
			if c.IsAdmin && (legacyPhone || legacyEmail) {
				updates["is_admin"] = false
			}
			if len(updates) > 0 {
				if err := db.Model(&model.Customer{}).Where("id = ?", c.ID).Updates(updates).Error; err != nil {
					log.Printf("    failed to update customer: %v", err)
				}
			}
		}
	}

	// 3. Clear delivered payloads accidentally embedded in order item instructions.
	payloadMarkers := []string{"کد لایسنس اختصاصی شما:", "لینک فعال‌سازی اختصاصی شما:"}
	var affectedItems int64
	query := db.Model(&model.OrderItem{})
	for _, marker := range payloadMarkers {
		query = query.Or("instructions LIKE ?", "%"+marker+"%")
	}
	_ = query.Count(&affectedItems).Error
	log.Printf("  - order items with payload in instructions: %d", affectedItems)
	if apply && affectedItems > 0 {
		for _, marker := range payloadMarkers {
			if err := db.Model(&model.OrderItem{}).
				Where("instructions LIKE ?", "%"+marker+"%").
				Update("instructions", "").Error; err != nil {
				log.Printf("    failed to scrub marker %q: %v", marker, err)
			}
		}
	}

	// 4. Warn about legacy short order numbers (cannot be renamed safely).
	var weakOrders int64
	_ = db.Model(&model.Order{}).
		Where("order_number LIKE ? AND LENGTH(order_number) <= 19", "ANX-%-____").
		Count(&weakOrders).Error
	log.Printf("  - legacy short/weak order numbers detected: %d (consider expiring unpaid ones)", weakOrders)

	log.Printf("🧹 [ScrubLegacy] done (apply=%v)", apply)
}
