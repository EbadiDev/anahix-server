package cmd

import (
	"log"

	"github.com/EbadiDev/anahix-server/initialize"
	"github.com/EbadiDev/anahix-server/initialize/migrate"
	"github.com/EbadiDev/anahix-server/internal/config"
	"github.com/EbadiDev/anahix-server/pkg/crypto"
	"github.com/EbadiDev/anahix-server/pkg/orm"
	"github.com/EbadiDev/anahix-server/pkg/secretstore"
	"github.com/spf13/cobra"
)

var migrateConfigPath string

var migrateCmd = &cobra.Command{
	Use:   "migrate",
	Short: "Run database schema migrations explicitly (for production deploys)",
	Run: func(cmd *cobra.Command, args []string) {
		cfg, err := config.LoadConfig(migrateConfigPath)
		if err != nil {
			log.Fatalf("Failed to load config: %v", err)
		}
		if err := cfg.ValidateForProduction(); err != nil {
			log.Fatalf("Invalid production configuration: %v", err)
		}
		if v, vErr := crypto.NewVault(cfg.Vault.MasterKey); vErr == nil {
			secretstore.SetVault(v)
		} else {
			log.Fatalf("Failed to initialize vault: %v", vErr)
		}

		db, err := orm.InitPostgres(cfg.Postgres, cfg.Server.Debug)
		if err != nil {
			if !cfg.Server.Debug {
				log.Fatalf("Postgres connection failed: %v", err)
			}
			log.Printf("⚠️ Postgres unavailable (%v); using local SQLite anahix.db", err)
			db, err = orm.InitLocalSQLite("anahix.db")
			if err != nil {
				log.Fatalf("Database initialization failed: %v", err)
			}
		} else {
			if err := migrate.RunSchemaMigrations(db); err != nil {
				log.Fatalf("Schema migration failed: %v", err)
			}
		}

		encryptExistingSecrets(db)
		initialize.StartInitDatabase(db)
		log.Println("✅ Database migrations completed.")
	},
}

func init() {
	migrateCmd.Flags().StringVarP(&migrateConfigPath, "config", "c", "etc/config.yaml", "Path to config file")
	rootCmd.AddCommand(migrateCmd)
}
