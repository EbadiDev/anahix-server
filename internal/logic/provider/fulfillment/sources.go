package fulfillment

import (
	"errors"
	"strconv"
	"strings"

	"github.com/EbadiDev/anahix-server/internal/model"
	"gorm.io/gorm"
)

type ProviderMetadata struct {
	Key        string
	Name       string
	NameFA     string
	DefaultURL string
	DocsURL    string
	KeyPrefix  string
	HelpText   string
	Priority   int
}

func ProviderDefinitions() []ProviderMetadata {
	return []ProviderMetadata{
		{Key: ProviderPixVerify, Name: "PixVerify", NameFA: "PixVerify", DefaultURL: "https://pixverify.shop/api/v1", DocsURL: "https://pixverify.shop/apidocs", HelpText: "قیمت با اعتبار فروشگاه است. تبدیل به دلار و خرید خودکار غیرفعال است.", Priority: 70},
		{Key: ProviderGeminiProSub, Name: "GeminiProSub", NameFA: "GeminiProSub", DefaultURL: "https://api.renqis.online/api/reseller/v1", DocsURL: "https://api.renqis.online/api/reseller/docs", HelpText: "کلید فروشندگی از ربات GeminiProSub دریافت شود.", Priority: 80},
		{Key: ProviderLynsocial, Name: "Lynsocial Global", NameFA: "Lynsocial Global", DefaultURL: "https://canboso.com/api/v2/telegram-buyer", DocsURL: "https://canboso.com/api/swagger/", HelpText: "کلید خریدار ربات و کیف پول دلاری نیاز است.", Priority: 100},
		{Key: ProviderNexora, Name: "Nexora Digital", NameFA: "Nexora Digital", DefaultURL: "https://nexorashop.duckdns.org", DocsURL: "", HelpText: "پس از تأیید فروشندگی مقدار کامل Authorization را در فیلد کلید وارد کنید. خرید خودکار غیرفعال است.", Priority: 110},
		{Key: ProviderGeminiAiSub, Name: "GeminiAiSub", NameFA: "GeminiAiSub", DefaultURL: "https://api-geminiai-shop.cv/api/v1", DocsURL: "https://api-geminiai-shop.cv/docs", HelpText: "آدرس HTTPS تاییدشده با پسوند /api/v1 و کلید فروشندگی لازم است.", Priority: 120},
		{Key: ProviderAISUBS, Name: "AISUBS Reseller", NameFA: "آی‌سابس (AISUBS)", DefaultURL: aisuBSDefaultBaseURL, DocsURL: "https://aisubs.id", KeyPrefix: "aisk_...", HelpText: "از aisubs.id/akun کلید API بسازید و موجودی USD/IDR را شارژ کنید.", Priority: 10},
		{Key: ProviderInsightX, Name: "InsightX Store", NameFA: "اینسایت استور (InsightX)", DefaultURL: "https://api.insightxpro.store", DocsURL: "https://api.insightxpro.store/docs", KeyPrefix: "ix_live_...", HelpText: "در ربات @insightXpro_bot دستور /api را ارسال و کلید را دریافت کنید.", Priority: 20},
		{Key: ProviderStackVault, Name: "StackVault Digital", NameFA: "استک‌ولت (StackVault)", DefaultURL: "https://decohomz.com/reseller-api/v1", DocsURL: "https://stackvault.shop/docs", KeyPrefix: "svr_...", HelpText: "در ربات @stackvault_bot وارد بخش Reseller API شوید.", Priority: 30},
		{Key: ProviderLootPaglu, Name: "Loot Paglu", NameFA: "لوت پاگلو (Loot Paglu)", DefaultURL: "https://lootpaglu.in", DocsURL: "https://lootpaglu.in", KeyPrefix: "LootPaglu_...", HelpText: "کلید ریسلر از پنل lootpaglu.in.", Priority: 40},
		{Key: ProviderJeroAccounts, Name: "Jero Accounts", NameFA: "جرو اکانتس (Jero Accounts)", DefaultURL: "https://api.jeroaccounts.com/api/reseller", DocsURL: "https://api.jeroaccounts.com/api/reseller", KeyPrefix: "Bearer...", HelpText: "از ربات @JeroAccountsBot دسترسی ریسلر دریافت کنید.", Priority: 50},
		{Key: ProviderSupremeLeader, Name: "Supreme Leader Shop", NameFA: "سوپریم لیدر (Supreme Leader)", DefaultURL: "https://telegram-shop-bot-production-48fa.up.railway.app", DocsURL: "https://telegram-shop-bot-production-48fa.up.railway.app", KeyPrefix: "hash:...", HelpText: "در ربات @SupremeLeaderShopBot گزینه YOUR API KEY را بزنید.", Priority: 60},
	}
}

func ProviderDefinition(key string) (ProviderMetadata, bool) {
	for _, def := range ProviderDefinitions() {
		if def.Key == key {
			return def, true
		}
	}
	return ProviderMetadata{}, false
}

// EnsureDefaultSources creates missing supplier_sources rows from defaults and
// migrates any legacy system settings (bot_providers / instant_delivery keys).
func EnsureDefaultSources(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	if !db.Migrator().HasTable(&model.SupplierSource{}) {
		return nil
	}

	// Retire the integration without deleting historical orders or their references.
	if err := db.Where(map[string]any{"key": "zentivo"}).Delete(&model.SupplierSource{}).Error; err != nil {
		return err
	}
	var settings []model.SystemSetting
	_ = db.Where("category IN ?", []string{"bot_providers", "instant_delivery", "insightx"}).Find(&settings).Error
	settingMap := make(map[string]string)
	for _, s := range settings {
		settingMap[s.Key] = s.Value
	}

	for _, def := range ProviderDefinitions() {
		var existing model.SupplierSource
		err := db.Where("`key` = ?", def.Key).First(&existing).Error
		if err == nil {
			// A second paste into the middle of the original URL left two schemes.
			// Only restore an exact known default duplicated in this way.
			raw := existing.BaseURL
			base := def.DefaultURL
			if base != "" && ((strings.Count(raw, "https://") == 2 && strings.Replace(raw, base, "", 1) == base) || (def.Key == ProviderGeminiAiSub && raw == "" && existing.APIKey == "")) {
				if err := db.Model(&model.SupplierSource{}).Where("id = ? AND base_url = ?", existing.ID, raw).Update("base_url", base).Error; err != nil {
					return err
				}
			}
			continue
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		src := model.SupplierSource{
			Key:             def.Key,
			Name:            def.Name,
			NameFA:          def.NameFA,
			Adapter:         def.Key,
			BaseURL:         settingMap["provider_"+def.Key+"_base_url"],
			APIKey:          settingMap["provider_"+def.Key+"_api_key"],
			Currency:        strings.ToUpper(settingMap["provider_"+def.Key+"_currency"]),
			MarginPercent:   25,
			Priority:        def.Priority,
			Enabled:         settingMap["provider_"+def.Key+"_enabled"] == "true",
			DocsURL:         def.DocsURL,
			HelpText:        def.HelpText,
			KeyPrefix:       def.KeyPrefix,
			RateLimitPerMin: 60,
			Status:          "new",
		}
		if src.BaseURL == "" {
			src.BaseURL = def.DefaultURL
		}
		if src.Currency == "" {
			src.Currency = "USD"
		}
		if marginStr := settingMap["provider_"+def.Key+"_margin"]; marginStr != "" {
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(marginStr), 64); err == nil {
				src.MarginPercent = parsed
			}
		}
		if def.Key == ProviderInsightX {
			// Legacy instant_delivery / insightx settings
			if src.APIKey == "" {
				if k := settingMap["provider_api_key"]; k != "" {
					src.APIKey = k
				} else if k := settingMap["insightx_api_key"]; k != "" {
					src.APIKey = k
				}
			}
			if settingMap["provider_enabled"] == "true" || settingMap["insightx_enabled"] == "true" {
				src.Enabled = true
			}
			if m := settingMap["provider_margin_percent"]; m != "" {
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(m), 64); err == nil {
					src.MarginPercent = parsed
				}
			} else if m := settingMap["insightx_margin_percent"]; m != "" {
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(m), 64); err == nil {
					src.MarginPercent = parsed
				}
			}
		}
		if err := db.Create(&src).Error; err != nil {
			return err
		}
	}
	return nil
}

// LoadProviderConfig loads provider settings from supplier_sources, falling
// back to legacy system settings when the new table/row is unavailable.
func LoadProviderConfig(db *gorm.DB, providerKey string) (ProviderConfig, error) {
	if providerKey == "" {
		providerKey = ProviderInsightX
	}
	if db != nil && db.Migrator().HasTable(&model.SupplierSource{}) {
		var src model.SupplierSource
		if err := db.Where("`key` = ?", providerKey).First(&src).Error; err == nil {
			baseURL := src.BaseURL
			if baseURL == "" {
				if def, ok := ProviderDefinition(providerKey); ok {
					baseURL = def.DefaultURL
				}
			}
			return ProviderConfig{
				Key:           src.Adapter,
				NameFA:        src.NameFA,
				Enabled:       src.Enabled,
				APIKey:        src.APIKey,
				BaseURL:       baseURL,
				MarginPercent: src.MarginPercent,
				Currency:      src.Currency,
			}, nil
		}
	}

	if db == nil {
		return ProviderConfig{Key: providerKey}, nil
	}

	var settings []model.SystemSetting
	_ = db.Where("category IN ?", []string{"bot_providers", "instant_delivery", "insightx"}).Find(&settings).Error
	cfgMap := make(map[string]string)
	for _, s := range settings {
		cfgMap[s.Key] = s.Value
	}
	apiKey := cfgMap["provider_"+providerKey+"_api_key"]
	baseURL := cfgMap["provider_"+providerKey+"_base_url"]
	currency := cfgMap["provider_"+providerKey+"_currency"]
	if providerKey == ProviderInsightX && apiKey == "" {
		apiKey = cfgMap["provider_api_key"]
		if apiKey == "" {
			apiKey = cfgMap["insightx_api_key"]
		}
	}
	margin := 25.0
	if m := cfgMap["provider_"+providerKey+"_margin"]; m != "" {
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(m), 64); err == nil {
			margin = parsed
		}
	}
	enabled := cfgMap["provider_"+providerKey+"_enabled"] == "true"
	if providerKey == ProviderInsightX && (cfgMap["provider_enabled"] == "true" || cfgMap["insightx_enabled"] == "true") {
		enabled = true
	}
	if baseURL == "" {
		if def, ok := ProviderDefinition(providerKey); ok {
			baseURL = def.DefaultURL
		}
	}
	return ProviderConfig{
		Key:           providerKey,
		Enabled:       enabled,
		APIKey:        apiKey,
		BaseURL:       baseURL,
		MarginPercent: margin,
		Currency:      currency,
	}, nil
}
