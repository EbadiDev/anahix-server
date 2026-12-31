package migrate

import (
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"testing"
)

func TestStorefrontUpgrade(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&schemaMigration{}); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"0001", "0002", "0003", "0004"} {
		if err := db.Create(&schemaMigration{Version: v}).Error; err != nil {
			t.Fatal(err)
		}
	}
	type legacy struct{ ID string }
	table := db.NamingStrategy.TableName("Product")
	if err := db.Table(table).AutoMigrate(&legacy{}); err != nil {
		t.Fatal(err)
	}
	if db.Migrator().HasColumn(&model.Product{}, "Storefront") {
		t.Fatal("unexpected column")
	}
	if err := db.Table(table).Create(&legacy{ID: "old"}).Error; err != nil {
		t.Fatal(err)
	}
	orders := db.NamingStrategy.TableName("OrderItem")
	if err := db.Table(orders).AutoMigrate(&legacy{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table(orders).Create(&legacy{ID: "old"}).Error; err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := RunSchemaMigrations(db); err != nil {
			t.Fatal(err)
		}
	}
	var count int64
	if err := db.Table(orders).Where("id = ? AND offer_plan_id IS NULL AND price_version IS NULL", "old").Count(&count).Error; err != nil || count != 1 {
		t.Fatal("lost legacy offer", err)
	}
	if err := db.Table(table).Where("id = ? AND storefront IS NULL AND duration_days = 0 AND is_shared = false AND custom_stock_text IS NULL", "old").Count(&count).Error; err != nil || count != 1 {
		t.Fatal(err, count)
	}
}
