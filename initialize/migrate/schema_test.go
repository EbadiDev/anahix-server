package migrate

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestRunSchemaMigrationsIsTrackedAndIdempotent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := RunSchemaMigrations(db); err != nil {
		t.Fatalf("first migration run failed: %v", err)
	}
	if err := RunSchemaMigrations(db); err != nil {
		t.Fatalf("second migration run failed: %v", err)
	}

	var count int64
	if err := db.Table("schema_migrations").Count(&count).Error; err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	if count != 4 {
		t.Fatalf("expected exactly 4 tracked migrations, got %d", count)
	}
	if !db.Migrator().HasTable("orders") || !db.Migrator().HasTable("login_attempts") {
		t.Fatal("baseline schema tables were not created")
	}
}
