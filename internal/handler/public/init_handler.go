package public

import (
	"os"
	"strings"

	"github.com/EbadiDev/anahix-server/internal/bootstrap"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/pkg/result"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func (h *PublicHandler) InitStatus(c *gin.Context) {
	initialized := bootstrap.IsInitialized(h.svcCtx.DB.WithContext(c.Request.Context()))
	result.HttpResult(c, gin.H{"initialized": initialized}, nil)
}

func (h *PublicHandler) InitSetup(c *gin.Context) {
	var req struct {
		InitToken string `json:"init_token" binding:"required"`
		Email     string `json:"email" binding:"required"`
		Password  string `json:"password" binding:"required"`
		FullName  string `json:"full_name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	if bootstrap.IsInitialized(h.svcCtx.DB.WithContext(c.Request.Context())) {
		result.HttpResult(c, nil, xerr.NewErrCodeMsg(xerr.Forbidden, "سامانه قبلاً راه‌اندازی شده است"))
		return
	}
	if !bootstrap.ValidateInitToken(req.InitToken) {
		result.HttpResult(c, nil, xerr.NewErrCodeMsg(xerr.Forbidden, "توکن راه‌اندازی نامعتبر است"))
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	password := strings.TrimSpace(req.Password)
	if !strings.Contains(email, "@") || len(password) < 8 {
		result.HttpResult(c, nil, xerr.NewErrCodeMsg(xerr.InvalidParams, "ایمیل معتبر و رمز عبور حداقل ۸ کاراکتری الزامی است"))
		return
	}
	var existing int64
	_ = h.svcCtx.DB.WithContext(c.Request.Context()).Model(&model.Customer{}).Where("LOWER(email) = ?", email).Count(&existing).Error
	if existing > 0 {
		result.HttpResult(c, nil, xerr.NewErrMsg("این ایمیل قبلاً ثبت شده است"))
		return
	}
	fullName := strings.TrimSpace(req.FullName)
	if fullName == "" {
		fullName = "مدیر کل آناهیکس"
	}
	syntheticPhone := "098" + strings.ReplaceAll(uuid.New().String(), "-", "")[:8]
	cust := model.Customer{
		Phone: syntheticPhone, FullName: fullName, Email: email, EmailVerified: true,
		AuthProvider: "manual", IsAdmin: true, IsActive: true,
	}
	if err := cust.SetPassword(password); err != nil {
		result.HttpResult(c, nil, xerr.NewErrCodeMsg(xerr.InvalidParams, "خطا در پردازش رمز عبور"))
		return
	}
	if err := h.svcCtx.DB.WithContext(c.Request.Context()).Create(&cust).Error; err != nil {
		result.HttpResult(c, nil, xerr.NewErrCode(xerr.DatabaseError))
		return
	}

	jwtSecret, err1 := bootstrap.GenerateSecret(32)
	vaultKey, err2 := bootstrap.GenerateSecret(32)
	if err1 != nil || err2 != nil {
		result.HttpResult(c, nil, xerr.NewErrCode(xerr.ERROR))
		return
	}
	secretsPath := strings.TrimSpace(os.Getenv("INIT_SECRETS_FILE"))
	if secretsPath == "" {
		secretsPath = strings.TrimSpace(os.Getenv("ANAHIX_SECRETS_FILE"))
	}
	if secretsPath == "" {
		secretsPath = "etc/secrets.env"
	}
	writeErr := bootstrap.WriteSecretsFile(secretsPath, map[string]string{
		"JWT_ACCESS_SECRET": jwtSecret,
		"VAULT_MASTER_KEY":  vaultKey,
	})
	bootstrap.ClearInitToken()

	resp := gin.H{
		"success":           true,
		"admin_email":       email,
		"jwt_access_secret": jwtSecret,
		"vault_master_key":  vaultKey,
		"secrets_file":      secretsPath,
		"restart_required":  true,
		"next_step":         "Set these values in your production environment (or deploy the generated secrets file) and restart the server.",
	}
	if writeErr != nil {
		resp["secrets_file_warning"] = writeErr.Error()
	}
	result.HttpResult(c, resp, nil)
}
