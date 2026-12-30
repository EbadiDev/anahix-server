package public

import (
	"github.com/EbadiDev/anahix-server/internal/logic/public"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/result"
	"github.com/EbadiDev/anahix-server/pkg/turnstile"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/gin-gonic/gin"
	"os"
)

type CustomerAuthHandler struct {
	svcCtx *svc.ServiceContext
}

func NewCustomerAuthHandler(svcCtx *svc.ServiceContext) *CustomerAuthHandler {
	return &CustomerAuthHandler{svcCtx: svcCtx}
}

// SendOTP triggers SMS.ir verification code dispatch
func (h *CustomerAuthHandler) SendOTP(c *gin.Context) {
	var req types.SendOTPRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	if err := turnstile.Verify(c.Request.Context(), req.TurnstileToken, c.ClientIP()); err != nil {
		result.HttpResult(c, nil, xerr.NewErrCodeMsg(xerr.Forbidden, err.Error()))
		return
	}
	l := public.NewCustomerAuthLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.SendOTP(&req)
	result.HttpResult(c, resp, err)
}

// VerifyOTP validates the OTP code and creates or logs in the customer
func (h *CustomerAuthHandler) VerifyOTP(c *gin.Context) {
	var req types.VerifyOTPRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := public.NewCustomerAuthLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.VerifyOTP(&req)
	result.HttpResult(c, resp, err)
}

// GetMe returns the authenticated customer profile
func (h *CustomerAuthHandler) GetMe(c *gin.Context) {
	customerID := c.GetString("customer_id")
	if customerID == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.Unauthorized))
		return
	}

	l := public.NewCustomerAuthLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetMe(customerID)
	result.HttpResult(c, resp, err)
}

// UpdateMe modifies customer profile info
func (h *CustomerAuthHandler) UpdateMe(c *gin.Context) {
	customerID := c.GetString("customer_id")
	if customerID == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.Unauthorized))
		return
	}

	var req types.UpdateCustomerProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := public.NewCustomerAuthLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.UpdateProfile(customerID, &req)
	result.HttpResult(c, resp, err)
}

// LoginWithPassword allows customer login via phone/email and password
func (h *CustomerAuthHandler) LoginWithPassword(c *gin.Context) {
	var req types.PasswordLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	if err := turnstile.Verify(c.Request.Context(), req.TurnstileToken, c.ClientIP()); err != nil {
		result.HttpResult(c, nil, xerr.NewErrCodeMsg(xerr.Forbidden, err.Error()))
		return
	}
	l := public.NewCustomerAuthLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.LoginWithPassword(&req)
	result.HttpResult(c, resp, err)
}

// RegisterWithPassword allows direct customer registration via email and password
func (h *CustomerAuthHandler) RegisterWithPassword(c *gin.Context) {
	var req types.RegisterWithPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	if err := turnstile.Verify(c.Request.Context(), req.TurnstileToken, c.ClientIP()); err != nil {
		result.HttpResult(c, nil, xerr.NewErrCodeMsg(xerr.Forbidden, err.Error()))
		return
	}
	l := public.NewCustomerAuthLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.RegisterWithPassword(&req)
	result.HttpResult(c, resp, err)
}

// OAuthSimulate handles Google and GitHub social logins and profile synchronization
func (h *CustomerAuthHandler) OAuthSimulate(c *gin.Context) {
	if !h.svcCtx.Config.Server.Debug && os.Getenv("ALLOW_SOCIAL_SIMULATE") != "true" {
		result.HttpResult(c, nil, xerr.NewErrCodeMsg(xerr.Forbidden, "ورود شبکه اجتماعی در محیط تولید غیرفعال است"))
		return
	}
	var req types.OAuthSimulateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := public.NewCustomerAuthLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.OAuthSimulate(&req)
	result.HttpResult(c, resp, err)
}

// LoginWithGoogle verifies a Google ID token and logs in the customer
func (h *CustomerAuthHandler) LoginWithGoogle(c *gin.Context) {
	var req types.GoogleSocialLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	l := public.NewCustomerAuthLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.LoginWithGoogleIDToken(req.IDToken)
	result.HttpResult(c, resp, err)
}

// LoginWithGitHub exchanges an OAuth code and logs in the customer
func (h *CustomerAuthHandler) LoginWithGitHub(c *gin.Context) {
	var req types.GitHubSocialLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	l := public.NewCustomerAuthLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.LoginWithGitHubCode(req.Code)
	result.HttpResult(c, resp, err)
}

// SetPassword sets or changes password for authenticated customer
func (h *CustomerAuthHandler) SetPassword(c *gin.Context) {
	customerID := c.GetString("customer_id")
	if customerID == "" {
		result.ParamErrorResult(c, xerr.NewErrCode(xerr.Unauthorized))
		return
	}

	var req types.SetPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}

	l := public.NewCustomerAuthLogic(c.Request.Context(), h.svcCtx)
	err := l.SetPassword(customerID, &req)
	result.HttpResult(c, gin.H{"updated": true}, err)
}

func (h *CustomerAuthHandler) SendProfileOTP(c *gin.Context) {
	var req types.SendOTPRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	l := public.NewCustomerAuthLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.SendProfileOTP(c.GetString("customer_id"), &req)
	result.HttpResult(c, resp, err)
}

func (h *CustomerAuthHandler) VerifyProfileOTP(c *gin.Context) {
	var req types.VerifyOTPRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	l := public.NewCustomerAuthLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.VerifyProfileOTP(c.GetString("customer_id"), &req)
	result.HttpResult(c, resp, err)
}
