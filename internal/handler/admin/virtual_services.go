package admin

import (
	"github.com/EbadiDev/anahix-server/internal/logic/admin"
	"github.com/EbadiDev/anahix-server/internal/logic/audit"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/result"
	"github.com/gin-gonic/gin"
)

func (h *AdminHandler) GetVirtualServices(c *gin.Context) {
	l := admin.NewVirtualNumberAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetServices()
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) UpdateVirtualServices(c *gin.Context) {
	var req types.VirtualServiceSelectionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	l := admin.NewVirtualNumberAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.UpdateServices(req)
	if err == nil {
		audit.LogAdminActionAsync(h.svcCtx.DB, getAdminID(c), c.GetString("username"), "UPDATE_VN_SERVICES", "virtual_numbers", "", "انتخاب سرویس‌های شماره مجازی", resp, c.ClientIP(), c.Request.UserAgent())
	}
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) GetVirtualCountries(c *gin.Context) {
	var req types.VirtualCountryQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	l := admin.NewVirtualNumberAdminLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.GetCountries(req.Service)
	result.HttpResult(c, resp, err)
}
