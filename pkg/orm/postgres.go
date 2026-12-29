package orm

import (
	"fmt"
	"github.com/google/uuid"
	"time"

	"github.com/EbadiDev/anahix-server/internal/config"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/pkg/workerlock"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// InitMySQL initializes a MySQL/MariaDB GORM connection
func InitMySQL(cfg config.PostgresConfig, isDebug bool) (*gorm.DB, error) {
	dsn := fmt.Sprintf(
		"%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=True&loc=Local",
		cfg.User, cfg.Password, cfg.Host, cfg.Port, cfg.DBName,
	)

	logMode := logger.Warn
	if isDebug {
		logMode = logger.Info
	}

	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logMode),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to mysql: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}

	maxIdle := cfg.MaxIdleConns
	if maxIdle <= 0 {
		maxIdle = 10
	}
	maxOpen := cfg.MaxOpenConns
	if maxOpen <= 0 {
		maxOpen = 50
	}

	sqlDB.SetMaxIdleConns(maxIdle)
	sqlDB.SetMaxOpenConns(maxOpen)
	sqlDB.SetConnMaxLifetime(time.Hour)

	return db, nil
}

// AutoMigrate runs schema auto migrations for all domain models
func AutoMigrate(db *gorm.DB) error {
	return db.AutoMigrate(
		&model.Product{},
		&model.StoreCategory{},
		&model.InventoryItem{},
		&model.Order{},
		&model.OrderItem{},
		&model.ExchangeRateSetting{},
		&model.AdminUser{},
		&model.BannedIP{},
		&model.LoginAttempt{},
		&model.Payment{},
		&model.SystemSetting{},
		&model.VirtualNumberOrder{},
		&model.Transaction{},
		&model.AdminActionLog{},
		&model.Customer{},
		&model.OTPVerification{},
		&model.Coupon{},
		&model.CouponUsage{},
		&model.Referral{},
		&model.ReferralCommission{},
		&model.Review{},
		&model.ReviewHelpfulVote{},
		&model.Ticket{},
		&model.TicketMessage{},
		&model.ContentCategory{},
		&model.Article{},
		&model.HelpGuide{},
		&model.ArticleComment{},
		&model.GuideFeedback{},
		&model.ContentTemplate{},
		&model.ServiceTarget{},
		&model.LoyaltyTier{},
		&model.Banner{},
		&model.CustomerNotification{},
		&model.SystemAnnouncement{},
		&model.StockAlert{},
		&model.UserFavorite{},
		&model.ArticleLike{},
		&model.ArticleView{},
		&model.HelpGuideView{},
		&model.SupplierSource{},
		&model.SupplierProduct{},
		&model.PricingRule{},
		&model.ProductSourceBinding{},
		&model.SupplierOrderAttempt{},
		&model.SupplierAlert{},
		&model.SupplierTopup{},
		&model.FulfillmentJob{},
		&workerlock.WorkerLease{},
	)
}

// InitLocalSQLite initializes a persistent file-based SQLite database for local development
func InitLocalSQLite(filePath string) (*gorm.DB, error) {
	db, err := gorm.Open(sqlite.Open(filePath), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Info),
	})
	if err != nil {
		return nil, err
	}

	if err := AutoMigrate(db); err != nil {
		return nil, err
	}

	return db, nil
}

// InitTestDB initializes an isolated in-memory SQLite database for unit testing
func InitTestDB() (*gorm.DB, error) {
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, err
	}
	// SQLite shared-cache connections deadlock when concurrent goroutines open
	// write transactions on multiple pool connections; serialize tests.
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
	}

	if err := AutoMigrate(db); err != nil {
		return nil, err
	}

	return db, nil
}
