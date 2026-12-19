package cmd

import (
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/config"
	"github.com/EbadiDev/anahix-server/internal/logic/provider/fulfillment"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/pkg/crypto"
	"github.com/EbadiDev/anahix-server/pkg/orm"
	"github.com/EbadiDev/anahix-server/pkg/secretstore"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"gorm.io/gorm"
)

var (
	providerCfgPath  string
	providerKey      string
	providerAPIKey   string
	providerBaseURL  string
	providerMargin   float64
	providerEnabled  bool
	providerCurrency string
	providerTest     bool
	providerPriority int
)

var setProviderCmd = &cobra.Command{
	Use:   "set-provider",
	Short: "Store supplier provider settings in the database (API key encrypted at rest)",
	Run: func(cmd *cobra.Command, args []string) {
		providerKey = strings.ToLower(strings.TrimSpace(providerKey))
		if providerKey == "" {
			log.Fatal("--provider is required (e.g. aisubs)")
		}
		cfg, err := config.LoadConfig(providerCfgPath)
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

		upsert := func(settingKey, value, typ string) error {
			var s model.SystemSetting
			err := db.Where("`key` = ?", settingKey).First(&s).Error
			if err == nil {
				s.Value = value
				s.Category = "bot_providers"
				s.UpdatedAt = time.Now()
				return db.Save(&s).Error
			}
			if err != gorm.ErrRecordNotFound {
				return err
			}
			return db.Create(&model.SystemSetting{
				Category: "bot_providers",
				Key:      settingKey,
				Value:    value,
				Type:     typ,
			}).Error
		}

		if providerAPIKey != "" {
			if err := upsert("provider_"+providerKey+"_api_key", providerAPIKey, "string"); err != nil {
				log.Fatalf("Failed to save API key: %v", err)
			}
		}
		if providerBaseURL != "" {
			if err := upsert("provider_"+providerKey+"_base_url", providerBaseURL, "string"); err != nil {
				log.Fatalf("Failed to save base URL: %v", err)
			}
		}
		if cmd.Flags().Changed("margin") {
			if err := upsert("provider_"+providerKey+"_margin", fmt.Sprintf("%.2f", providerMargin), "number"); err != nil {
				log.Fatalf("Failed to save margin: %v", err)
			}
		}
		if cmd.Flags().Changed("enabled") {
			val := "false"
			if providerEnabled {
				val = "true"
			}
			if err := upsert("provider_"+providerKey+"_enabled", val, "bool"); err != nil {
				log.Fatalf("Failed to save enabled flag: %v", err)
			}
		}
		if providerCurrency != "" {
			if err := upsert("provider_"+providerKey+"_currency", strings.ToUpper(providerCurrency), "string"); err != nil {
				log.Fatalf("Failed to save currency: %v", err)
			}
		}
		// Update the normalized supplier_sources table (primary source of truth).
		_ = fulfillment.EnsureDefaultSources(db)
		var src model.SupplierSource
		if err := db.Where("`key` = ?", providerKey).First(&src).Error; err != nil {
			if def, ok := fulfillment.ProviderDefinition(providerKey); ok {
				src = model.SupplierSource{
					Key: providerKey, Name: def.Name, NameFA: def.NameFA, Adapter: providerKey,
					BaseURL: def.DefaultURL, DocsURL: def.DocsURL, HelpText: def.HelpText,
					KeyPrefix: def.KeyPrefix, Priority: def.Priority, MarginPercent: 25,
					Currency: "USD", RateLimitPerMin: 60,
				}
			} else {
				src = model.SupplierSource{Key: providerKey, Adapter: providerKey, MarginPercent: 25, Currency: "USD", Priority: 100}
			}
		}
		if providerAPIKey != "" {
			src.APIKey = providerAPIKey
		}
		if providerBaseURL != "" {
			src.BaseURL = providerBaseURL
		}
		if cmd.Flags().Changed("margin") {
			src.MarginPercent = providerMargin
		}
		if cmd.Flags().Changed("enabled") {
			src.Enabled = providerEnabled
		}
		if providerCurrency != "" {
			src.Currency = strings.ToUpper(providerCurrency)
		}
		if cmd.Flags().Changed("priority") {
			src.Priority = providerPriority
		}
		if src.ID == uuid.Nil {
			if err := db.Create(&src).Error; err != nil {
				log.Fatalf("Failed to create supplier source: %v", err)
			}
		} else if err := db.Save(&src).Error; err != nil {
			log.Fatalf("Failed to update supplier source: %v", err)
		}
		log.Printf("✅ Provider '%s' settings saved in database (secrets encrypted).", providerKey)

		if providerTest {
			pcfg, _ := fulfillment.LoadProviderConfig(db, providerKey)
			mgr := fulfillment.NewManager()
			adapter, err := mgr.GetAdapter(providerKey)
			if err != nil {
				log.Printf("⚠️ provider adapter not found: %v", err)
				return
			}
			if pcfg.BaseURL == "" {
				pcfg.BaseURL = adapter.GetDefaultBaseURL()
			}
			bal, err := adapter.GetBalance(http.DefaultClient, pcfg)
			if err != nil {
				log.Printf("⚠️ connection test failed: %v", err)
				return
			}
			log.Printf("✅ Connection OK. Balance: $%.2f USD", bal.BalanceUSD)
		}
	},
}

func init() {
	setProviderCmd.Flags().StringVarP(&providerCfgPath, "config", "c", "etc/config.yaml", "Path to config file")
	setProviderCmd.Flags().StringVar(&providerKey, "provider", "", "Provider key (e.g. aisubs)")
	setProviderCmd.Flags().StringVar(&providerAPIKey, "api-key", "", "Provider API key (stored encrypted)")
	setProviderCmd.Flags().StringVar(&providerBaseURL, "base-url", "", "Provider base URL")
	setProviderCmd.Flags().Float64Var(&providerMargin, "margin", 25, "Margin percent")
	setProviderCmd.Flags().BoolVar(&providerEnabled, "enabled", true, "Enable provider")
	setProviderCmd.Flags().StringVar(&providerCurrency, "currency", "", "Settlement currency (USD/IDR for AISUBS)")
	setProviderCmd.Flags().BoolVar(&providerTest, "test", true, "Test connection after saving")
	setProviderCmd.Flags().IntVar(&providerPriority, "priority", 100, "Source priority (lower = preferred)")
	rootCmd.AddCommand(setProviderCmd)
}
