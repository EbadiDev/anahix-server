package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func setupMiddlewareTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + t.Name() + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&model.Customer{}, &model.AdminUser{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestAdminAuthMiddlewareUsesDBRoleAndActiveState(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupMiddlewareTestDB(t)
	secret := "test-secret"

	admin := model.AdminUser{
		ID:       uuid.New(),
		Username: "op1",
		Role:     model.RoleOperator,
		IsActive: true,
	}
	if err := admin.SetPassword("pass"); err != nil {
		t.Fatalf("hash: %v", err)
	}
	db.Create(&admin)

	// Forge a token claiming super_admin; middleware must override from DB.
	token, err := GenerateAdminToken(secret, admin.ID.String(), admin.Username, "super_admin", 1)
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	router := gin.New()
	router.GET("/test", AdminAuthMiddleware(secret, db), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"role": c.GetString("role"), "admin_id": c.GetString("admin_id")})
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	if body := w.Body.String(); body == "" || !contains(body, "\"role\":\"operator\"") {
		t.Fatalf("expected role to come from DB as operator, got %s", body)
	}

	// Deactivated admin token must be rejected.
	db.Model(&model.AdminUser{}).Where("id = ?", admin.ID).Update("is_active", false)
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/test", nil)
	req2.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(w2, req2)
	if w2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for inactive admin, got %d", w2.Code)
	}
}

func TestCustomerAuthMiddlewareRejectsInactiveCustomer(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupMiddlewareTestDB(t)
	secret := "test-secret"

	cust := model.Customer{ID: uuid.New(), Phone: "09120000999", IsActive: true}
	db.Create(&cust)
	db.Model(&model.Customer{}).Where("id = ?", cust.ID).Update("is_active", false)
	token, err := GenerateCustomerToken(secret, cust.ID.String(), cust.Phone, 30)
	if err != nil {
		t.Fatalf("token: %v", err)
	}

	router := gin.New()
	router.GET("/test", CustomerAuthMiddleware(secret, db), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for inactive customer, got %d", w.Code)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
