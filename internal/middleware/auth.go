package middleware

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/pkg/result"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
)

type AdminClaims struct {
	AdminID  string `json:"admin_id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	jwt.RegisteredClaims
}

type CustomerClaims struct {
	CustomerID string `json:"customer_id"`
	Mobile     string `json:"mobile"`
	jwt.RegisteredClaims
}

// GenerateAdminToken generates a signed JWT token for an admin user
func GenerateAdminToken(secret string, adminID string, username string, role string, expireHours int) (string, error) {
	claims := AdminClaims{
		AdminID:  adminID,
		Username: username,
		Role:     role,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Duration(expireHours) * time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			Issuer:    "anahix-server",
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

// GenerateCustomerToken generates a signed JWT token for a customer
func GenerateCustomerToken(secret string, customerID string, mobile string, expireDays int) (string, error) {
	claims := CustomerClaims{
		CustomerID: customerID,
		Mobile:     mobile,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Duration(expireDays) * 24 * time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			Issuer:    "anahix-server",
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

func jwtKeyFunc(secret string) jwt.Keyfunc {
	return func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return []byte(secret), nil
	}
}

func normalizeRole(role model.AdminRole) string {
	switch strings.ToLower(strings.TrimSpace(string(role))) {
	case "", "superadmin", "super_admin":
		return "super_admin"
	case "operator":
		return "operator"
	case "support":
		return "support"
	default:
		return string(role)
	}
}

// AdminAuthMiddleware validates the Bearer token and verifies the principal
// against the database on every request (active flag + authoritative role).
func AdminAuthMiddleware(secret string, db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		authHeader := c.GetHeader("Authorization")
		if authHeader == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, result.Error(xerr.Unauthorized, "توکن احراز هویت ادمین ارسال نشده است"))
			return
		}

		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || strings.ToLower(parts[0]) != "bearer" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, result.Error(xerr.Unauthorized, "فرمت توکن نامعتبر است"))
			return
		}
		tokenStr := parts[1]

		// 1. AdminUser token: role and active state come from the database.
		adminClaims := &AdminClaims{}
		adminToken, adminErr := jwt.ParseWithClaims(tokenStr, adminClaims, jwtKeyFunc(secret), jwt.WithIssuer("anahix-server"))
		if adminErr == nil && adminToken.Valid && adminClaims.AdminID != "" && db != nil {
			var adminUser model.AdminUser
			if err := db.Where("id = ? AND is_active = ?", adminClaims.AdminID, true).First(&adminUser).Error; err == nil {
				c.Set("admin_id", adminUser.ID.String())
				c.Set("username", adminUser.Username)
				c.Set("role", normalizeRole(adminUser.Role))
				c.Next()
				return
			}
			c.AbortWithStatusJSON(http.StatusUnauthorized, result.Error(xerr.Unauthorized, "حساب مدیریتی غیرفعال یا یافت نشد"))
			return
		}

		// 2. Customer token for active is_admin customers (verified against DB).
		custClaims := &CustomerClaims{}
		custToken, custErr := jwt.ParseWithClaims(tokenStr, custClaims, jwtKeyFunc(secret), jwt.WithIssuer("anahix-server"))
		if custErr == nil && custToken.Valid && custClaims.CustomerID != "" && db != nil {
			var cust model.Customer
			if err := db.Where("id = ? AND is_active = ? AND is_admin = ?", custClaims.CustomerID, true, true).First(&cust).Error; err == nil {
				username := cust.Email
				if username == "" {
					username = cust.Phone
				}
				c.Set("admin_id", cust.ID.String())
				c.Set("username", username)
				c.Set("role", "super_admin")
				c.Next()
				return
			}
		}

		c.AbortWithStatusJSON(http.StatusUnauthorized, result.Error(xerr.Unauthorized, "توکن منقضی شده یا دسترسی مدیریت ندارید"))
	}
}

// RequireAdminRoles restricts a route to the given authoritative roles.
func RequireAdminRoles(roles ...string) gin.HandlerFunc {
	allowed := make(map[string]struct{}, len(roles))
	for _, role := range roles {
		allowed[role] = struct{}{}
	}
	return func(c *gin.Context) {
		if _, ok := allowed[c.GetString("role")]; !ok {
			c.AbortWithStatusJSON(http.StatusForbidden, result.Error(xerr.Forbidden, "دسترسی کافی برای این عملیات ندارید"))
			return
		}
		c.Next()
	}
}

// CorsMiddleware sets CORS headers only for explicitly allowlisted origins.
func CorsMiddleware(allowedOrigins []string) gin.HandlerFunc {
	allowed := make(map[string]struct{}, len(allowedOrigins))
	for _, origin := range allowedOrigins {
		origin = strings.TrimSpace(origin)
		if origin != "" {
			allowed[origin] = struct{}{}
		}
	}
	return func(c *gin.Context) {
		origin := c.Request.Header.Get("Origin")
		if origin != "" {
			if _, ok := allowed[origin]; ok {
				c.Writer.Header().Set("Access-Control-Allow-Origin", origin)
				c.Writer.Header().Set("Access-Control-Allow-Credentials", "true")
				c.Writer.Header().Set("Vary", "Origin")
			}
		}
		c.Writer.Header().Set("Access-Control-Allow-Headers", "Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization, accept, origin, Cache-Control, X-Requested-With, X-Order-Token")
		c.Writer.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS, GET, PUT, DELETE, PATCH")

		if c.Request.Method == "OPTIONS" {
			if origin != "" {
				if _, ok := allowed[origin]; !ok {
					c.AbortWithStatus(http.StatusForbidden)
					return
				}
			}
			c.AbortWithStatus(http.StatusNoContent)
			return
		}

		c.Next()
	}
}

// CustomerAuthMiddleware validates customer Bearer token and verifies the
// customer exists and is active in the database.
func CustomerAuthMiddleware(secret string, db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		authHeader := c.GetHeader("Authorization")
		if authHeader == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, result.Error(xerr.Unauthorized, "لطفاً ابتدا وارد حساب کاربری خود شوید"))
			return
		}

		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || strings.ToLower(parts[0]) != "bearer" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, result.Error(xerr.Unauthorized, "فرمت توکن ورود نامعتبر است"))
			return
		}

		claims := &CustomerClaims{}
		token, err := jwt.ParseWithClaims(parts[1], claims, jwtKeyFunc(secret), jwt.WithIssuer("anahix-server"))
		if err != nil || !token.Valid || claims.CustomerID == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, result.Error(xerr.Unauthorized, "نشست شما منقضی شده است، لطفاً مجدداً وارد شوید"))
			return
		}

		if db != nil {
			var cust model.Customer
			if err := db.Where("id = ? AND is_active = ?", claims.CustomerID, true).First(&cust).Error; err != nil {
				c.AbortWithStatusJSON(http.StatusUnauthorized, result.Error(xerr.Unauthorized, "حساب کاربری غیرفعال یا یافت نشد"))
				return
			}
			c.Set("customer_id", cust.ID.String())
			c.Set("mobile", cust.Phone)
		} else {
			c.Set("customer_id", claims.CustomerID)
			c.Set("mobile", claims.Mobile)
		}
		c.Next()
	}
}

// CustomerOptionalAuthMiddleware extracts customer identity if a valid token is
// present, but doesn't abort if absent. Invalid/inactive tokens are ignored.
func CustomerOptionalAuthMiddleware(secret string, db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		authHeader := c.GetHeader("Authorization")
		if authHeader != "" {
			parts := strings.SplitN(authHeader, " ", 2)
			if len(parts) == 2 && strings.ToLower(parts[0]) == "bearer" {
				claims := &CustomerClaims{}
				token, err := jwt.ParseWithClaims(parts[1], claims, jwtKeyFunc(secret), jwt.WithIssuer("anahix-server"))
				if err == nil && token.Valid && claims.CustomerID != "" {
					if db != nil {
						var cust model.Customer
						if dbErr := db.Where("id = ? AND is_active = ?", claims.CustomerID, true).First(&cust).Error; dbErr == nil {
							c.Set("customer_id", cust.ID.String())
							c.Set("mobile", cust.Phone)
						}
					} else {
						c.Set("customer_id", claims.CustomerID)
						c.Set("mobile", claims.Mobile)
					}
				}
			}
		}
		c.Next()
	}
}
