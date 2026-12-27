package admin

import (
	"github.com/EbadiDev/anahix-server/internal/logic/admin"
	"github.com/EbadiDev/anahix-server/pkg/result"
	"github.com/gin-gonic/gin"
)

func (h *AdminHandler) LookupPayPing(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var req struct {
		Kind string `json:"kind" binding:"required,oneof=payment withdraw"`
		Code string `json:"code" binding:"required,max=100"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	data, err := admin.NewSiteAdminLogic(c.Request.Context(), h.svcCtx).LookupPayPing(req.Kind, req.Code)
	result.HttpResult(c, data, err)
}
