package cmd

import (
	"fmt"
	"log"
	"strings"

	"github.com/EbadiDev/anahix-server/internal/config"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/pkg/crypto"
	"github.com/EbadiDev/anahix-server/pkg/orm"
	"github.com/EbadiDev/anahix-server/pkg/secretstore"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

var (
	setAdminConfigPath string
	setAdminEmail      string
	setAdminPassword   string
	setAdminFullName   string
	setAdminPhone      string
)

var setAdminCmd = &cobra.Command{
	Use:   "set-admin",
	Short: "Create or update an email-based admin customer (unified login)",
	Run: func(cmd *cobra.Command, args []string) {
		email := strings.ToLower(strings.TrimSpace(setAdminEmail))
		password := strings.TrimSpace(setAdminPassword)
		if email == "" || !strings.Contains(email, "@") {
			log.Fatal("--email must be a valid email address")
		}
		if len(password) < 6 {
			log.Fatal("--password must be at least 6 characters")
		}

		cfg, err := config.LoadConfig(setAdminConfigPath)
		if err != nil {
			log.Fatalf("Failed to load config: %v", err)
		}
		if v, vErr := crypto.NewVault(cfg.Vault.MasterKey); vErr == nil {
			secretstore.SetVault(v)
		} else {
			log.Fatalf("Failed to initialize vault: %v", vErr)
		}

		db, err := orm.InitPostgres(cfg.Postgres, cfg.Server.Debug)
		if err != nil {
			log.Printf("⚠️ Postgres unavailable (%v); using local SQLite anahix.db", err)
			db, err = orm.InitLocalSQLite("anahix.db")
			if err != nil {
				log.Fatalf("Database initialization failed: %v", err)
			}
		}

		var cust model.Customer
		err = db.Where("LOWER(email) = ?", email).First(&cust).Error
		if err == nil {
			cust.IsAdmin = true
			cust.IsActive = true
			cust.EmailVerified = true
			if strings.TrimSpace(setAdminFullName) != "" {
				cust.FullName = strings.TrimSpace(setAdminFullName)
			}
			if strings.TrimSpace(setAdminPhone) != "" {
				cust.Phone = strings.TrimSpace(setAdminPhone)
			}
			if err := cust.SetPassword(password); err != nil {
				log.Fatalf("Failed to hash password: %v", err)
			}
			if err := db.Save(&cust).Error; err != nil {
				log.Fatalf("Failed to update admin customer: %v", err)
			}
			log.Printf("✅ Updated admin customer %s (id=%s)", email, cust.ID)
			return
		}

		phone := strings.TrimSpace(setAdminPhone)
		if phone == "" {
			phone = fmt.Sprintf("098%s", strings.ReplaceAll(uuid.New().String(), "-", "")[:8])
		}
		fullName := strings.TrimSpace(setAdminFullName)
		if fullName == "" {
			fullName = "مدیر کل آناهیکس"
		}
		cust = model.Customer{
			Phone:         phone,
			FullName:      fullName,
			Email:         email,
			EmailVerified: true,
			AuthProvider:  "manual",
			IsAdmin:       true,
			IsActive:      true,
		}
		if err := cust.SetPassword(password); err != nil {
			log.Fatalf("Failed to hash password: %v", err)
		}
		if err := db.Create(&cust).Error; err != nil {
			log.Fatalf("Failed to create admin customer: %v", err)
		}
		log.Printf("✅ Created admin customer %s (id=%s)", email, cust.ID)
	},
}

func init() {
	setAdminCmd.Flags().StringVarP(&setAdminConfigPath, "config", "c", "etc/config.yaml", "Path to config file")
	setAdminCmd.Flags().StringVar(&setAdminEmail, "email", "", "Admin email address")
	setAdminCmd.Flags().StringVar(&setAdminPassword, "password", "", "Admin password")
	setAdminCmd.Flags().StringVar(&setAdminFullName, "full-name", "", "Admin display name")
	setAdminCmd.Flags().StringVar(&setAdminPhone, "phone", "", "Optional phone (synthetic by default)")
	rootCmd.AddCommand(setAdminCmd)
}
