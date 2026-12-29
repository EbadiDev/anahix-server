package workerlock

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// WorkerLease is a tiny DB-backed lease used to ensure only one API instance
// runs periodic background workers (reaper, catalog sync) at a time.
type WorkerLease struct {
	Name      string    `gorm:"primaryKey;size:80"`
	Owner     string    `gorm:"size:160;not null"`
	ExpiresAt time.Time `gorm:"index;not null"`
	UpdatedAt time.Time
}

func (WorkerLease) TableName() string { return "worker_leases" }

// TryAcquire atomically acquires or renews a lease when it is free/expired or
// already owned by this instance.
func TryAcquire(db *gorm.DB, name, owner string, ttl time.Duration) bool {
	if db == nil || name == "" || owner == "" {
		return true
	}
	now := time.Now()
	expires := now.Add(ttl)

	res := db.Model(&WorkerLease{}).
		Where("name = ? AND (expires_at < ? OR owner = ?)", name, now, owner).
		Updates(map[string]interface{}{"owner": owner, "expires_at": expires, "updated_at": now})
	if res.Error == nil && res.RowsAffected > 0 {
		return true
	}

	// A competing instance may already hold the lease; avoid noisy logs on duplicate insert.
	silentDB := db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	err := silentDB.Create(&WorkerLease{Name: name, Owner: owner, ExpiresAt: expires, UpdatedAt: now}).Error
	if err == nil {
		return true
	}

	// Lost a create race with another instance: attempt one conditional update.
	res = db.Model(&WorkerLease{}).
		Where("name = ? AND (expires_at < ? OR owner = ?)", name, now, owner).
		Updates(map[string]interface{}{"owner": owner, "expires_at": expires, "updated_at": now})
	return res.Error == nil && res.RowsAffected > 0
}

// Release drops the lease if still owned by this instance.
func Release(db *gorm.DB, name, owner string) {
	if db == nil {
		return
	}
	_ = db.Where("name = ? AND owner = ?", name, owner).Delete(&WorkerLease{}).Error
}

var _ = uuid.New
