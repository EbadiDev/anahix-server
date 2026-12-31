package migrate

import (
	"fmt"
	"time"

	"github.com/EbadiDev/anahix-server/internal/logic/provider/fulfillment"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/pkg/orm"
	"github.com/EbadiDev/anahix-server/pkg/workerlock"
	"gorm.io/gorm"
)

type schemaMigration struct {
	Version   string    `gorm:"primaryKey;size:64"`
	Name      string    `gorm:"size:190;not null"`
	AppliedAt time.Time `gorm:"not null"`
}

func (schemaMigration) TableName() string {
	return "schema_migrations"
}

type schemaMigrationStep struct {
	Version string
	Name    string
	Up      func(*gorm.DB) error
}

// RunSchemaMigrations applies each registered schema migration once and records
// it in schema_migrations. The baseline step uses GORM AutoMigrate for the core
// model set; future schema changes should be registered as new versioned steps.
func RunSchemaMigrations(db *gorm.DB) error {
	if err := db.AutoMigrate(&schemaMigration{}); err != nil {
		return fmt.Errorf("failed to create schema_migrations table: %w", err)
	}

	steps := []schemaMigrationStep{
		{
			Version: "0001",
			Name:    "baseline_models",
			Up: func(tx *gorm.DB) error {
				return orm.AutoMigrate(tx)
			},
		},
		{
			Version: "0002",
			Name:    "supplier_sources_and_pricing_rules",
			Up: func(tx *gorm.DB) error {
				if err := tx.AutoMigrate(&model.SupplierSource{}, &model.SupplierProduct{}, &model.PricingRule{}); err != nil {
					return err
				}
				return fulfillment.EnsureDefaultSources(tx)
			},
		},
		{
			Version: "0003",
			Name:    "supplier_routing_attempts_alerts_jobs",
			Up: func(tx *gorm.DB) error {
				return tx.AutoMigrate(
					&model.SupplierSource{},
					&model.ProductSourceBinding{},
					&model.SupplierOrderAttempt{},
					&model.SupplierAlert{},
					&model.SupplierTopup{},
					&model.FulfillmentJob{},
					&model.Product{},
					&model.OrderItem{},
					&model.SupplierProduct{},
				)
			},
		},
		{
			Version: "0004",
			Name:    "worker_leases",
			Up: func(tx *gorm.DB) error {
				return tx.AutoMigrate(&workerlock.WorkerLease{})
			},
		},
		{
			Version: "0005",
			Name:    "product_storefront_options",
			Up: func(tx *gorm.DB) error {
				if tx.Migrator().HasColumn(&model.Product{}, "Storefront") {
					return nil
				}
				return tx.Migrator().AddColumn(&model.Product{}, "Storefront")
			},
		},
		{
			Version: "0006", Name: "order_item_offer_snapshot",
			Up: func(tx *gorm.DB) error {
				return tx.Transaction(func(db *gorm.DB) error {
					m := db.Migrator()
					for _, field := range []string{"OfferPlanID", "PriceVersion"} {
						if !m.HasColumn(&model.OrderItem{}, field) {
							if err := m.AddColumn(&model.OrderItem{}, field); err != nil {
								return err
							}
						}
					}
					return nil
				})
			},
		},
		{
			Version: "0007", Name: "product_presentation_fields",
			Up: func(db *gorm.DB) error {
				// Existing installations have already recorded the Product baseline.
				// Check columns individually so partially applied MySQL DDL is retryable.
				m := db.Migrator()
				for _, field := range []string{"DurationDays", "IsShared", "CustomStockText"} {
					if !m.HasColumn(&model.Product{}, field) {
						if err := m.AddColumn(&model.Product{}, field); err != nil {
							return err
						}
					}
				}
				return nil
			},
		},
	}

	for _, step := range steps {
		var applied int64
		if err := db.Model(&schemaMigration{}).Where("version = ?", step.Version).Count(&applied).Error; err != nil {
			return fmt.Errorf("failed to check migration %s: %w", step.Version, err)
		}
		if applied > 0 {
			continue
		}

		if err := step.Up(db); err != nil {
			return fmt.Errorf("migration %s (%s) failed: %w", step.Version, step.Name, err)
		}
		if err := db.Create(&schemaMigration{
			Version:   step.Version,
			Name:      step.Name,
			AppliedAt: time.Now(),
		}).Error; err != nil {
			return fmt.Errorf("failed to record migration %s: %w", step.Version, err)
		}
	}
	return nil
}
