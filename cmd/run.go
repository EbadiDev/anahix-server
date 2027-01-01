package cmd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/EbadiDev/anahix-server/initialize"
	"github.com/EbadiDev/anahix-server/initialize/migrate"
	"github.com/EbadiDev/anahix-server/internal/bootstrap"
	"github.com/EbadiDev/anahix-server/internal/config"
	"github.com/EbadiDev/anahix-server/internal/handler"
	adminlogic "github.com/EbadiDev/anahix-server/internal/logic/admin"
	"github.com/EbadiDev/anahix-server/internal/logic/provider/fulfillment"
	"github.com/EbadiDev/anahix-server/internal/logic/public"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/pkg/crypto"
	"github.com/EbadiDev/anahix-server/pkg/orm"
	"github.com/EbadiDev/anahix-server/pkg/secretstore"
	"github.com/EbadiDev/anahix-server/pkg/workerlock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"gorm.io/gorm"
)

var configPath string
var skipSeed bool

var runCmd = &cobra.Command{
	Use:   "run",
	Short: "Start the Anahix API server",
	Run: func(cmd *cobra.Command, args []string) {
		runServer()
	},
}

func init() {
	runCmd.Flags().BoolVar(&skipSeed, "skip-seed", false, "Skip demo seed writes on existing databases")
	runCmd.Flags().StringVarP(&configPath, "config", "c", "etc/config.yaml", "Path to config file")
}

func runServer() {
	fmt.Println("🚀 Starting Anahix Server (آناهیکس)...")

	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		log.Fatalf("Failed to load config from %s: %v", configPath, err)
	}
	if err := cfg.ValidateForProduction(); err != nil {
		log.Fatalf("Invalid production configuration: %v", err)
	}
	if v, vErr := crypto.NewVault(cfg.Vault.MasterKey); vErr == nil {
		secretstore.SetVault(v)
	} else {
		log.Fatalf("Failed to initialize vault: %v", vErr)
	}

	// Initialize DB (Postgres connection with fallback to SQLite for local development if Postgres not reachable)
	db, err := orm.InitMySQL(cfg.Postgres, cfg.Server.Debug)
	if err != nil {
		if !cfg.Server.Debug {
			log.Fatalf("Database connection failed: %v", err)
		}
		log.Printf("⚠️ MySQL connection failed (%v). Falling back to persistent local SQLite 'anahix.db' for development...", err)
		localDB, localErr := orm.InitLocalSQLite("anahix.db")
		if localErr != nil {
			log.Fatalf("Fatal: Database initialization failed: %v", localErr)
		}
		db = localDB
	} else {
		// Run auto migrations on Postgres unless deployment runs `migrate` separately.
		if os.Getenv("DISABLE_AUTO_MIGRATE") != "true" {
			if err := migrate.RunSchemaMigrations(db); err != nil {
				log.Fatalf("Database migration failed: %v", err)
			}
		} else {
			log.Println("ℹ️ AutoMigrate skipped (DISABLE_AUTO_MIGRATE=true)")
		}
	}

	// Database connection pool limits for production stability
	if sqlDB, poolErr := db.DB(); poolErr == nil {
		sqlDB.SetMaxOpenConns(50)
		sqlDB.SetMaxIdleConns(10)
		sqlDB.SetConnMaxLifetime(30 * time.Minute)
		sqlDB.SetConnMaxIdleTime(5 * time.Minute)
	}

	// Encrypt legacy plaintext gateway/system secrets at rest
	encryptExistingSecrets(db)

	if !skipSeed {
		// Run ArchNet-style migrations and initial database seeders
		initialize.StartInitDatabase(db)

		// Seed default admin and sample products if table is empty
		seedInitialData(db, cfg.Server.Debug || strings.EqualFold(os.Getenv("SEED_DEMO_DATA"), "true"))
	}

	svcCtx, err := svc.NewServiceContext(cfg, db)
	if err != nil {
		log.Fatalf("Failed to initialize ServiceContext: %v", err)
	}

	bootstrap.EnsureInitToken(db)

	reaperCtx, stopReaper := context.WithCancel(context.Background())
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("RUN_BACKGROUND_WORKERS")), "false") {
		instanceID := fmt.Sprintf("%s-%d-%d", hostnameOrLocal(), os.Getpid(), time.Now().UnixNano())
		go runExpiryReaper(reaperCtx, svcCtx, instanceID)
		go runCatalogSync(reaperCtx, svcCtx, instanceID)
	}

	if !cfg.Server.Debug {
		gin.SetMode(gin.ReleaseMode)
	}

	router := gin.New()
	router.Use(gin.LoggerWithConfig(gin.LoggerConfig{SkipQueryString: true}), gin.Recovery())
	_ = router.SetTrustedProxies(nil)
	handler.RegisterRoutes(router, svcCtx)

	addr := fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)
	srv := &http.Server{
		Addr:              addr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       120 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		log.Printf("✅ Anahix API server listening on http://%s\n", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP server error: %v", err)
		}
	}()

	// Graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("🛑 Shutting down Anahix server...")
	stopReaper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("Server forced to shutdown: %v", err)
	}
	log.Println("👋 Anahix server exited cleanly.")
}

// seedBootstrapAdmin creates the initial admin Customer (email + password)
// only when no active admin customer exists. Admin accounts live in the same
// customers table as regular users so there is a single unified login.
func seedBootstrapAdmin(db *gorm.DB) {
	var activeAdmins int64
	if err := db.Model(&model.Customer{}).Where("is_admin = ? AND is_active = ?", true, true).Count(&activeAdmins).Error; err != nil {
		log.Printf("⚠️ [Bootstrap] Failed to count admin customers: %v", err)
		return
	}
	if activeAdmins > 0 {
		return
	}

	email := strings.ToLower(strings.TrimSpace(os.Getenv("ADMIN_BOOTSTRAP_EMAIL")))
	if email == "" {
		email = "admin@anahix.ir"
	}
	if !strings.Contains(email, "@") {
		log.Printf("❌ [Bootstrap] ADMIN_BOOTSTRAP_EMAIL must be a valid email address")
		return
	}
	fullName := strings.TrimSpace(os.Getenv("ADMIN_BOOTSTRAP_FULLNAME"))
	if fullName == "" {
		fullName = "مدیر کل آناهیکس"
	}

	password := strings.TrimSpace(os.Getenv("ADMIN_BOOTSTRAP_PASSWORD"))
	generated := false
	if password == "" {
		buf := make([]byte, 16)
		if _, err := rand.Read(buf); err != nil {
			log.Printf("❌ [Bootstrap] Failed to generate bootstrap admin password: %v", err)
			return
		}
		password = hex.EncodeToString(buf)
		generated = true
	}

	var cust model.Customer
	err := db.Where("LOWER(email) = ?", email).First(&cust).Error
	if err == nil {
		updates := map[string]interface{}{
			"is_admin":       true,
			"is_active":      true,
			"email_verified": true,
			"full_name":      fullName,
		}
		if os.Getenv("ADMIN_BOOTSTRAP_PASSWORD") != "" {
			if err := cust.SetPassword(password); err != nil {
				log.Printf("❌ [Bootstrap] Failed to hash bootstrap admin password: %v", err)
				return
			}
			updates["password_hash"] = cust.PasswordHash
		}
		if err := db.Model(&model.Customer{}).Where("id = ?", cust.ID).Updates(updates).Error; err != nil {
			log.Printf("❌ [Bootstrap] Failed to promote admin customer: %v", err)
			return
		}
		log.Printf("🌱 Promoted existing customer %q to admin.", email)
		return
	}

	cust = model.Customer{
		Phone:         "098" + strings.ReplaceAll(uuid.New().String(), "-", "")[:8],
		FullName:      fullName,
		Email:         email,
		EmailVerified: true,
		AuthProvider:  "manual",
		IsAdmin:       true,
		IsActive:      true,
	}
	if err := cust.SetPassword(password); err != nil {
		log.Printf("❌ [Bootstrap] Failed to hash bootstrap admin password: %v", err)
		return
	}
	if err := db.Create(&cust).Error; err != nil {
		log.Printf("❌ [Bootstrap] Failed to create bootstrap admin customer: %v", err)
		return
	}
	if generated {
		log.Printf("🌱 Created bootstrap admin customer %q with one-time generated password: %s (set ADMIN_BOOTSTRAP_EMAIL/ADMIN_BOOTSTRAP_PASSWORD to control it)", email, password)
	} else {
		log.Printf("🌱 Created bootstrap admin customer %q from ADMIN_BOOTSTRAP_EMAIL", email)
	}
}

func seedInitialData(db *gorm.DB, seedDemo bool) {
	if err := fulfillment.EnsureDefaultSources(db); err != nil {
		log.Printf("⚠️ [Sources] failed to seed default supplier sources: %v", err)
	}

	seedBootstrapAdmin(db)
	sanitizeLegacyClaims(db)

	// Ensure default auth methods are enabled
	db.Model(&model.SystemSetting{}).Where("`key` IN ?", []string{
		"auth_google_enabled",
		"auth_github_enabled",
		"auth_password_enabled",
	}).Update("value", "true")

	// Normalize legacy out_of_stock_text from "در حال تهیه و تامین مجدد" to "ناموجود"
	db.Model(&model.Product{}).Where("out_of_stock_text = ? OR out_of_stock_text IS NULL OR out_of_stock_text = ''", "در حال تهیه و تامین مجدد").
		Update("out_of_stock_text", "ناموجود")

	// Delete obsolete checkout channel settings from system settings table
	db.Where("category = ? OR `key` LIKE ?", "checkout", "checkout_channel_%").Delete(&model.SystemSetting{})

	// Seed Payment Methods (ArchNet pattern: Balance as default ID = -1)
	var paymentCount int64
	db.Model(&model.Payment{}).Count(&paymentCount)
	if paymentCount == 0 {
		payments := []model.Payment{
			{
				Id:          -1,
				Name:        "Balance",
				NameFA:      "کیف پول / موجودی حساب",
				Platform:    model.PlatformBalance,
				Icon:        "wallet",
				Description: "پرداخت مستقیم و آنی از طریق شارژ کیف پول حساب کاربری",
				Config:      "{}",
				Enable:      true,
				Sort:        0,
			},
			{
				Id:          1,
				Name:        "ZarinPal",
				NameFA:      "درگاه پرداخت زرین‌پال (کارت‌های شتاب)",
				Platform:    model.PlatformZarinpal,
				Icon:        "zarinpal",
				Description: "پرداخت امن اینترنتی با تمامی کارت‌های بانکی عضو شبکه شتاب",
				Config:      `{"merchant_id":"00000000-0000-0000-0000-000000000000","sandbox":true}`,
				Enable:      false,
				DisplayMode: "hidden",
				Sort:        1,
			},
			{
				Id:          2,
				Name:        "CardToCard",
				NameFA:      "کارت به کارت (واریز مستقیم بانکی)",
				Platform:    model.PlatformCardToCard,
				Icon:        "credit-card",
				Description: "انتقال وجه کارت به کارت و ارسال رسید و شماره پیگیری برای تایید اپراتور",
				Config:      `{"card_number":"6037-9918-0000-0000","card_holder":"آناهیکس","bank_name":"بانک ملی"}`,
				Enable:      false, // CardToCard disabled per admin settings
				Sort:        2,
			},
			{
				Id:          3,
				Name:        "Cryptocurrency",
				NameFA:      "ارز دیجیتال (تتر USDT / ترون TRX)",
				Platform:    model.PlatformCrypto,
				Icon:        "bitcoin",
				Description: "پرداخت ناشناس و بین‌المللی با تتر شبکه TRC20 یا تون",
				Config:      `{"network":"TRC20","wallet_address":""}`,
				Enable:      false,
				Sort:        3,
			},
		}

		for _, pay := range payments {
			db.Create(&pay)
		}
		log.Println("🌱 Seeded payment methods with Balance (id: -1) as default, ZarinPal, CardToCard, and Crypto")
	}

	// Always ensure CardToCard is disabled as requested by admin
	db.Model(&model.Payment{}).Where("platform = ?", model.PlatformCardToCard).Update("enable", false)

	// Ensure PayPing official gateway exists in database
	var paypingCount int64
	db.Unscoped().Model(&model.Payment{}).Where("platform = ?", model.PlatformPayPing).Count(&paypingCount)
	if paypingCount == 0 {
		paypingGateway := model.Payment{
			Id:          4,
			Name:        "PayPing",
			NameFA:      "درگاه پرداخت اینترنتی پی‌پینگ (کارت‌های شتاب)",
			Platform:    model.PlatformPayPing,
			Icon:        "payping",
			Description: "پرداخت سریع و ایمن عضو شبکه شاپرک با کلیه کارت‌های بانکی",
			Config:      `{"token":"","sandbox":false}`,
			Enable:      false,
			DisplayMode: "active",
			Sort:        1,
		}
		db.Create(&paypingGateway)
		log.Println("🌱 Seeded PayPing payment gateway")
	}

	// Seed System Settings (SMS Gateway & Notification configurations in DB)
	smsTemplateDefaults := []model.SystemSetting{
		{
			Category: "sms",
			Key:      "sms_provider",
			Value:    "smsir",
			Type:     "string",
			Desc:     "سرویس‌دهنده پیامک اصلی (smsir, mock)",
		},
		{
			Category: "sms",
			Key:      "smsir_api_key",
			Value:    "",
			Type:     "string",
			Desc:     "کلید وب‌سرویس اختصاصی سامانه پیامکی SMS.ir",
		},
		{
			Category: "sms",
			Key:      "smsir_line_number",
			Value:    "30004505000017",
			Type:     "string",
			Desc:     "شماره خط فرستنده اختصاصی پیامک",
		},
		{
			Category: "sms",
			Key:      "smsir_template_id",
			Value:    "",
			Type:     "string",
			Desc:     "شناسه قالب پیامک تایید OTP در سامانه پیامک",
		},
		{
			Category: "sms",
			Key:      "smsir_template_otp",
			Value:    "",
			Type:     "string",
			Desc:     "شناسه الگوی خوش‌آمدگویی و ورود OTP",
		},
		{
			Category: "sms",
			Key:      "smsir_template_2fa",
			Value:    "100001",
			Type:     "string",
			Desc:     "شناسه الگوی اعلام درخواست کد ۲FA به مشتری",
		},
		{
			Category: "sms",
			Key:      "smsir_template_order_complete",
			Value:    "100002",
			Type:     "string",
			Desc:     "شناسه الگوی تحویل لایسنس و تکمیل سفارش",
		},
		{
			Category: "sms",
			Key:      "smsir_template_renewal",
			Value:    "100003",
			Type:     "string",
			Desc:     "شناسه الگوی یادآور تمدید اشتراک",
		},
		{
			Category: "sms",
			Key:      "smsir_is_sandbox",
			Value:    "true",
			Type:     "bool",
			Desc:     "حالت آزمایشی سامانه پیامک (بدون کسر اعتبار)",
		},
		{
			Category: "sms",
			Key:      "sms_enabled",
			Value:    "true",
			Type:     "bool",
			Desc:     "فعال بودن ارسال پیامک و کد تایید احراز هویت",
		},
	}

	for _, s := range smsTemplateDefaults {
		var existing model.SystemSetting
		if err := db.Where("category = ? AND `key` = ?", s.Category, s.Key).First(&existing).Error; err != nil {
			db.Create(&s)
		}
	}

	// Seed Virtual Numbers Settings in DB
	var vnCount int64
	db.Model(&model.SystemSetting{}).Where("category IN (?, ?)", "virtual_numbers", "fivesim").Count(&vnCount)
	if vnCount == 0 {
		vnSettings := []model.SystemSetting{
			{
				Category: "virtual_numbers",
				Key:      "vn_enabled",
				Value:    "true",
				Type:     "bool",
				Desc:     "فعال بودن فروش شماره مجازی دریافت پیامک",
			},
			{
				Category: "virtual_numbers",
				Key:      "vn_api_key",
				Value:    "",
				Type:     "string",
				Desc:     "کلید دسترسی زیرساخت شماره‌های مجازی آناهیکس",
			},
			{
				Category: "virtual_numbers",
				Key:      "vn_margin_percent",
				Value:    "25",
				Type:     "number",
				Desc:     "درصد سود فروش روی هر شماره مجازی (پیش‌فرض ۲۵ درصد)",
			},
			{
				Category: "virtual_numbers",
				Key:      "vn_usd_rate",
				Value:    "95000",
				Type:     "number",
				Desc:     "نرخ تبدیل دلار به تومان برای محاسبه قیمت شماره‌ها",
			},
			{
				Category: "virtual_numbers",
				Key:      "vn_rub_rate",
				Value:    "1050",
				Type:     "number",
				Desc:     "نرخ تبدیل روبل به تومان",
			},
			{
				Category: "virtual_numbers",
				Key:      "vn_default_operator",
				Value:    "any",
				Type:     "string",
				Desc:     "اپراتور پیش‌فرض خرید شماره (any برای بهترین درصد موفقیت)",
			},
			{
				Category: "virtual_numbers",
				Key:      "vn_rate_priority",
				Value:    "manual",
				Type:     "string",
				Desc:     "اولویت محاسبه نرخ ارز",
			},
		}

		for _, s := range vnSettings {
			db.Create(&s)
		}
		log.Println("🌱 Seeded dynamic virtual number provider configurations (category: 'virtual_numbers')")
	}

	// Seed Instant Delivery Provider Settings in DB
	var instantCount int64
	db.Model(&model.SystemSetting{}).Where("category IN (?, ?)", "instant_delivery", "insightx").Count(&instantCount)
	if instantCount == 0 {
		instantSettings := []model.SystemSetting{
			{
				Category: "instant_delivery",
				Key:      "provider_enabled",
				Value:    "true",
				Type:     "bool",
				Desc:     "فعال بودن تحویل آنی و خودکار محصولات دیجیتال آناهیکس",
			},
			{
				Category: "instant_delivery",
				Key:      "provider_api_key",
				Value:    "isk_live_jexXb9akFkevDfAGpybP9AM4eI0fNqhE",
				Type:     "string",
				Desc:     "کلید اتصال به موتور تحویل آنی و لایسنس‌های آناهیکس",
			},
			{
				Category: "instant_delivery",
				Key:      "provider_margin_percent",
				Value:    "25",
				Type:     "number",
				Desc:     "درصد مارجین سود محاسبه قیمت تومانی لایسنس‌ها",
			},
		}

		for _, s := range instantSettings {
			db.Create(&s)
		}
		log.Println("🌱 Seeded dynamic instant delivery provider configurations (category: 'instant_delivery')")
	}

	// Update existing sample products with Group Tags and provider mappings
	db.Model(&model.Product{}).Where("COALESCE(external_product_id_str, '') = '' AND slug LIKE ?", "%gemini%").Updates(map[string]interface{}{
		"group_tag":             "gemini",
		"group_title_fa":        "گوگل جمینای (Google Gemini)",
		"delivery_strategy":     "third_party_instant",
		"external_provider":     "third_party_api",
		"external_product_id":   14,
		"external_product_name": "Gemini Pro 18 Months",
	})
	db.Model(&model.Product{}).Where("COALESCE(external_product_id_str, '') = '' AND slug LIKE ?", "%chatgpt%").Updates(map[string]interface{}{
		"group_tag":         "chatgpt",
		"group_title_fa":    "اوپن‌ای‌آی و چت‌جی‌پی‌تی (ChatGPT)",
		"delivery_strategy": "manual_operator",
		"external_provider": "third_party_api",
	})
	db.Model(&model.Product{}).Where("COALESCE(external_product_id_str, '') = '' AND slug LIKE ?", "%claude%").Updates(map[string]interface{}{
		"group_tag":         "claude",
		"group_title_fa":    "سرویس‌های انتروپیک کلود (Anthropic Claude)",
		"delivery_strategy": "manual_operator",
		"external_provider": "third_party_api",
	})

	// Seed Promotional Discount Codes if empty
	var couponCount int64
	db.Model(&model.Coupon{}).Count(&couponCount)
	if couponCount == 0 {
		coupons := []model.Coupon{
			{
				ID:                  uuid.New(),
				Code:                "WELCOME10",
				Label:               "۱۰٪ تخفیف اولین خرید",
				DiscountType:        model.DiscountTypePercentage,
				DiscountValue:       10, // 10%
				MinOrderAmountToman: 100000,
				MaxDiscountToman:    250000,
				PerUserLimit:        1,
				MaxUsage:            1000,
				Category:            "all",
				ShowInCart:          true,
				IsActive:            true,
			},
			{
				ID:                  uuid.New(),
				Code:                "ANAHIX50",
				Label:               "۵۰ هزار تومان تخفیف",
				DiscountType:        model.DiscountTypeFixed,
				DiscountValue:       50000, // 50,000 Toman
				MinOrderAmountToman: 300000,
				PerUserLimit:        1,
				MaxUsage:            500,
				Category:            "all",
				ShowInCart:          true,
				IsActive:            true,
			},
			{
				ID:                  uuid.New(),
				Code:                "TELEGRAM20",
				Label:               "۲۰٪ تخفیف شماره مجازی",
				DiscountType:        model.DiscountTypePercentage,
				DiscountValue:       20, // 20%
				MinOrderAmountToman: 50000,
				MaxDiscountToman:    100000,
				PerUserLimit:        1,
				MaxUsage:            2000,
				Category:            "virtual_number",
				ShowInCart:          true,
				IsActive:            true,
			},
			{
				ID:                  uuid.New(),
				Code:                "NOROOZ1405",
				Label:               "۲۵٪ تخفیف جشنواره نوروز",
				DiscountType:        model.DiscountTypePercentage,
				DiscountValue:       25, // 25%
				MinOrderAmountToman: 50000,
				MaxDiscountToman:    300000,
				PerUserLimit:        1,
				MaxUsage:            1000,
				Category:            "all",
				ShowInCart:          true,
				IsActive:            true,
			},
		}
		for _, c := range coupons {
			db.Create(&c)
		}
		log.Println("🌱 Seeded default promotional coupons ('WELCOME10', 'ANAHIX50', 'TELEGRAM20', 'NOROOZ1405')")
	} else {
		// Ensure NOROOZ1405 is present and show_in_cart is true
		var noroozCount int64
		db.Model(&model.Coupon{}).Where("code = ?", "NOROOZ1405").Count(&noroozCount)
		if noroozCount == 0 {
			norooz := model.Coupon{
				ID:                  uuid.New(),
				Code:                "NOROOZ1405",
				Label:               "۲۵٪ تخفیف جشنواره نوروز",
				DiscountType:        model.DiscountTypePercentage,
				DiscountValue:       25,
				MinOrderAmountToman: 50000,
				MaxDiscountToman:    300000,
				PerUserLimit:        1,
				MaxUsage:            1000,
				Category:            "all",
				ShowInCart:          true,
				IsActive:            true,
			}
			db.Create(&norooz)
		}
	}

	// Seed Official Tax Billing & Corporate Seller Configurations
	var billingCount int64
	db.Model(&model.SystemSetting{}).Where("category = ?", "billing").Count(&billingCount)
	if billingCount == 0 {
		billingSettings := []model.SystemSetting{
			{
				Category: "billing",
				Key:      "billing_seller_company_name",
				Value:    "شرکت نوآوران داده‌پرداز آناهیکس (با مسئولیت محدود)",
				Type:     "string",
				Desc:     "نام رسمی شرکت / فروشگاه جهت صدور فاکتور رسمی",
			},
			{
				Category: "billing",
				Key:      "billing_seller_brand_fa",
				Value:    "فروشگاه تخصصی هوش مصنوعی آناهیکس",
				Type:     "string",
				Desc:     "نام تجاری یا برند فارسی فروشگاه",
			},
			{
				Category: "billing",
				Key:      "billing_seller_national_id",
				Value:    "14012345678",
				Type:     "string",
				Desc:     "شناسه ملی شرکت فروشنده (۱۱ رقمی)",
			},
			{
				Category: "billing",
				Key:      "billing_seller_economic_code",
				Value:    "411567891234",
				Type:     "string",
				Desc:     "کد اقتصادی ۱۲ رقمی سازمان امور مالیاتی",
			},
			{
				Category: "billing",
				Key:      "billing_seller_registration_no",
				Value:    "589234",
				Type:     "string",
				Desc:     "شماره ثبت شرکت در اداره ثبت شرکت‌ها",
			},
			{
				Category: "billing",
				Key:      "billing_seller_postal_code",
				Value:    "1997834561",
				Type:     "string",
				Desc:     "کد پستی ۱۰ رقمی اقامتگاه قانونی فروشنده",
			},
			{
				Category: "billing",
				Key:      "billing_seller_province",
				Value:    "تهران",
				Type:     "string",
				Desc:     "استان محل اقامتگاه قانونی",
			},
			{
				Category: "billing",
				Key:      "billing_seller_city",
				Value:    "تهران",
				Type:     "string",
				Desc:     "شهر محل اقامتگاه قانونی",
			},
			{
				Category: "billing",
				Key:      "billing_seller_address",
				Value:    "تهران، خیابان ولیعصر، تقاطع میرداماد، برج فناوری اطلاعات، طبقه ۵، واحد ۱۵",
				Type:     "string",
				Desc:     "نشانی دقیق پستی دفتر مرکزی فروشنده",
			},
			{
				Category: "billing",
				Key:      "billing_seller_phone",
				Value:    "021-88776655",
				Type:     "string",
				Desc:     "تلفن تماس ثابت و پشتیبانی صدور فاکتور",
			},
			{
				Category: "billing",
				Key:      "billing_seller_email",
				Value:    "billing@anahix.com",
				Type:     "string",
				Desc:     "ایمیل رسمی واحد مالی و صدور فاکتور",
			},
			{
				Category: "billing",
				Key:      "billing_seller_website",
				Value:    "https://anahix.com",
				Type:     "string",
				Desc:     "آدرس وب‌سایت رسمی فروشنده",
			},
			{
				Category: "billing",
				Key:      "billing_vat_percent",
				Value:    "10",
				Type:     "number",
				Desc:     "درصد قانونی مالیات بر ارزش افزوده (پیش‌فرض ۱۰ درصد)",
			},
			{
				Category: "billing",
				Key:      "billing_vat_enabled",
				Value:    "true",
				Type:     "bool",
				Desc:     "فعال بودن محاسبه مالیات بر ارزش افزوده در فاکتور رسمی",
			},
			{
				Category: "billing",
				Key:      "billing_invoice_notes",
				Value:    "این صورتحساب مطابق با ماده ۱۹ قانون مالیات بر ارزش افزوده تنظیم گردیده و مشمول خرید رسمی شرکتی و سازمانی می‌باشد.",
				Type:     "string",
				Desc:     "متن توضیحات و ضوابط حقوقی ذیل فاکتور رسمی",
			},
			{
				Category: "billing",
				Key:      "billing_tax_memory_id",
				Value:    "ANX-TAX-9824",
				Type:     "string",
				Desc:     "شناسه یکتای حافظه مالیاتی یا شماره مجوز رسمی",
			},
			{
				Category: "billing",
				Key:      "billing_stamp_signature_url",
				Value:    "",
				Type:     "string",
				Desc:     "آدرس تصویر مهر و امضای دیجیتال رسمی فروشگاه",
			},
		}

		for _, s := range billingSettings {
			db.Create(&s)
		}
		log.Println("🌱 Seeded official tax billing configurations (category: 'billing')")
	}

	// Seed Loyalty Tiers and VIP Club Configurations (system data, not demo content)
	seedLoyaltyData(db)

	if !seedDemo {
		log.Println("ℹ️ Demo content seeding skipped (set SEED_DEMO_DATA=true or debug mode to enable)")
		return
	}

	// Seed PDP rich configurations (SEO, Plans, Comparison Matrix, Guides, FAQs)
	seedPDPData(db)

	// Seed Verified Buyer Reviews & Social Proof
	seedReviewsData(db)
	seedTicketsData(db)

	// Seed Blog Articles, Knowledge Base Guides, and Content Taxonomies
	seedContentData(db)

	// Seed Promotional Banners, Holiday Theme Settings, and Flash Deals
	seedBannersAndThemeData(db)
}

// runExpiryReaper periodically expires unpaid orders, releases stale inventory
// reservations, and times out/refunds pending virtual-number orders.
func runExpiryReaper(ctx context.Context, svcCtx *svc.ServiceContext, instanceID string) {
	runOnce := func() {
		if !workerlock.TryAcquire(svcCtx.DB, "reaper", instanceID, 90*time.Second) {
			return
		}
		orderLogic := public.NewOrderLogic(ctx, svcCtx)
		if n, err := orderLogic.ExpireStaleOrders(100); err != nil {
			log.Printf("⚠️ [Reaper] order expiry failed: %v", err)
		} else if n > 0 {
			log.Printf("🧹 [Reaper] expired %d unpaid orders", n)
		}

		vnLogic := public.NewVirtualNumberLogic(ctx, svcCtx)
		if n, err := vnLogic.ExpireStaleOrders(100); err != nil {
			log.Printf("⚠️ [Reaper] virtual-number expiry failed: %v", err)
		} else if n > 0 {
			log.Printf("🧹 [Reaper] expired/refunded %d virtual-number orders", n)
		}

		if n, err := orderLogic.ReconcilePendingSupplierOrders(50); err != nil {
			log.Printf("⚠️ [Reaper] supplier reconciliation failed: %v", err)
		} else if n > 0 {
			log.Printf("🔄 [Reaper] reconciled %d pending supplier items", n)
		}
	}

	runOnce()
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runOnce()
		}
	}
}

// encryptExistingSecrets transparently encrypts legacy plaintext Payment.Config
// and secret SystemSetting rows using the vault hooks. Already-encrypted rows
// are skipped via SQL prefix filtering.
func encryptExistingSecrets(db *gorm.DB) {
	var settings []model.SystemSetting
	if err := db.Where("value NOT LIKE ?", "enc:v1:%").Find(&settings).Error; err == nil {
		for i := range settings {
			s := &settings[i]
			if s.Value == "" || secretstore.IsEncrypted(s.Value) || !secretstore.ShouldEncryptKey(s.Key) {
				continue
			}
			if err := db.Save(s).Error; err != nil {
				log.Printf("⚠️ [SecretEncrypt] failed to encrypt setting %s: %v", s.Key, err)
			}
		}
	}
	var payments []model.Payment
	if err := db.Where("config NOT LIKE ? AND config <> '' AND config <> '{}'", "enc:v1:%").Find(&payments).Error; err == nil {
		for i := range payments {
			p := &payments[i]
			if secretstore.IsEncrypted(p.Config) {
				continue
			}
			if err := db.Save(p).Error; err != nil {
				log.Printf("⚠️ [SecretEncrypt] failed to encrypt payment %s config: %v", p.Platform, err)
			}
		}
	}
}

// runCatalogSync periodically refreshes enabled supplier catalogs and raises
// low-balance/out-of-stock/error alerts.
func runCatalogSync(ctx context.Context, svcCtx *svc.ServiceContext, instanceID string) {
	intervalMin := 10
	if raw := os.Getenv("CATALOG_SYNC_INTERVAL_MINUTES"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 1 {
			intervalMin = v
		}
	}
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if !workerlock.TryAcquire(svcCtx.DB, "catalog_sync", instanceID, time.Duration(intervalMin+2)*time.Minute) {
				timer.Reset(time.Duration(intervalMin) * time.Minute)
				continue
			}
			ops := adminlogic.NewSupplierOpsLogic(ctx, svcCtx)
			if n, errs, err := ops.SyncAllCatalogs(); err != nil {
				log.Printf("⚠️ [CatalogSync] failed: %v", err)
			} else {
				log.Printf("🔄 [CatalogSync] synced %d sources (errors: %d)", n, len(errs))
			}
			timer.Reset(time.Duration(intervalMin) * time.Minute)
		}
	}
}

// sanitizeLegacyClaims removes previously seeded Zeroize/Vault/AES marketing
// claims from existing database content (idempotent string cleanup).
func sanitizeLegacyClaims(db *gorm.DB) {
	replacements := [][2]string{
		{"پروتکل امنیتی Zeroize", "پشتیبانی امن"},
		{"پروتکل Zeroize", "پشتیبانی سفارش"},
		{"Vault Zeroize", "پشتیبانی"},
		{"امنیت رمزنگاری Vault", "حریم خصوصی"},
		{"رمزنگاری Vault", "حریم خصوصی"},
		{"Zeroize", "پشتیبانی"},
		{"AES-256-GCM", "حریم خصوصی"},
		{"AES-256", "حریم خصوصی"},
		{"پاکسازی کلمه عبور", "حریم خصوصی"},
		{"نابودسازی رمز", "حریم خصوصی"},
		{"امحای رمز", "تکمیل سفارش"},
		{"رمزها طبق استاندارد Zeroize نابود شدند", "سفارش تکمیل شد"},
		{"رمز عبور طبق پروتکل Zeroize نابود شد", "سفارش تکمیل شد"},
	}
	targets := [][2]string{
		{"products", "description"}, {"products", "meta_description"}, {"products", "meta_title"},
		{"products", "features_json"}, {"products", "faq_json"}, {"products", "guide_json"},
		{"products", "plans_json"}, {"products", "comparison_json"}, {"products", "instructions"},
		{"products", "warranty_text"}, {"products", "delivery_method_text"}, {"products", "pre_purchase_notice"},
		{"orders", "operator_notes"},
		{"admin_action_logs", "details"},
		{"customer_notifications", "title"}, {"customer_notifications", "message"},
		{"system_announcements", "title"}, {"system_announcements", "content"},
		{"articles", "title"}, {"articles", "content"}, {"articles", "excerpt"},
		{"help_guides", "title"}, {"help_guides", "content"}, {"help_guides", "excerpt"},
		{"banners", "title"}, {"banners", "subtitle"},
		{"system", "value"},
	}
	quote := "`"
	if db.Dialector.Name() == "postgres" {
		quote = "\""
	}
	for _, target := range targets {
		table, column := target[0], target[1]
		qt := quote + table + quote
		qc := quote + column + quote
		for _, rep := range replacements {
			oldVal, newVal := rep[0], rep[1]
			_ = db.Exec(
				fmt.Sprintf("UPDATE %s SET %s = REPLACE(%s, ?, ?) WHERE %s LIKE ?", qt, qc, qc, qc),
				oldVal, newVal, "%"+oldVal+"%",
			).Error
		}
	}
}

func hostnameOrLocal() string {
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return "local"
}
