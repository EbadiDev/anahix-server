package admin

import (
	"context"
	"strconv"
	"strings"

	"github.com/EbadiDev/anahix-server/internal/logic/admin"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/result"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/gin-gonic/gin"
)

func (h *AdminHandler) ListSupplierAlerts(c *gin.Context) {
	includeResolved := strings.EqualFold(c.Query("include_resolved"), "true")
	l := admin.NewSupplierOpsLogic(c.Request.Context(), h.svcCtx)
	rows, err := l.ListAlerts(includeResolved)
	result.HttpResult(c, rows, err)
}

func (h *AdminHandler) ResolveSupplierAlert(c *gin.Context) {
	l := admin.NewSupplierOpsLogic(c.Request.Context(), h.svcCtx)
	err := l.ResolveAlert(c.Param("id"))
	result.HttpResult(c, gin.H{"resolved": true}, err)
}

func (h *AdminHandler) SyncAllSupplierCatalogs(c *gin.Context) {
	l := admin.NewSupplierOpsLogic(c.Request.Context(), h.svcCtx)
	synced, errs, err := l.SyncAllCatalogs()
	if err != nil {
		result.HttpResult(c, nil, err)
		return
	}
	result.HttpResult(c, gin.H{"synced": synced, "errors": errs}, nil)
}

func (h *AdminHandler) ListProductSourceBindings(c *gin.Context) {
	l := admin.NewSupplierOpsLogic(c.Request.Context(), h.svcCtx)
	rows, err := l.ListProductBindings(c.Param("id"))
	result.HttpResult(c, rows, err)
}

func (h *AdminHandler) UpsertProductSourceBinding(c *gin.Context) {
	var req types.UpsertProductSourceBindingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	l := admin.NewSupplierOpsLogic(c.Request.Context(), h.svcCtx)
	row, err := l.UpsertProductBinding(c.Param("id"), &req)
	result.HttpResult(c, row, err)
}

func (h *AdminHandler) DeleteProductSourceBinding(c *gin.Context) {
	l := admin.NewSupplierOpsLogic(c.Request.Context(), h.svcCtx)
	err := l.DeleteProductBinding(c.Param("id"))
	result.HttpResult(c, gin.H{"deleted": true}, err)
}

func (h *AdminHandler) BulkImportSupplierProducts(c *gin.Context) {
	var req types.BulkImportSupplierProductsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	l := admin.NewSupplierOpsLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.BulkImportSupplierProducts(&req)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) ListSupplierTopups(c *gin.Context) {
	l := admin.NewSupplierOpsLogic(c.Request.Context(), h.svcCtx)
	rows, err := l.ListTopups(c.Param("key"))
	result.HttpResult(c, rows, err)
}

func (h *AdminHandler) CreateSupplierTopup(c *gin.Context) {
	var req types.CreateSupplierTopupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	l := admin.NewSupplierOpsLogic(c.Request.Context(), h.svcCtx)
	row, err := l.CreateTopup(c.Param("key"), &req, c.GetString("username"))
	result.HttpResult(c, row, err)
}

func (h *AdminHandler) GetProfitReport(c *gin.Context) {
	req := &types.ProfitReportRequest{
		GroupBy: c.DefaultQuery("group_by", "product"),
		From:    c.Query("from"),
		To:      c.Query("to"),
	}
	l := admin.NewSupplierOpsLogic(c.Request.Context(), h.svcCtx)
	resp, err := l.ProfitReport(req)
	result.HttpResult(c, resp, err)
}

func (h *AdminHandler) AISUBSProxies(c *gin.Context) {
	l := admin.NewSupplierOpsLogic(c.Request.Context(), h.svcCtx)
	proxies, err := l.AISUBSProxies()
	result.HttpResult(c, proxies, err)
}

func (h *AdminHandler) AISUBSCreateAutoReg(c *gin.Context) {
	var req struct {
		Accounts      []string `json:"accounts" binding:"required"`
		Proxy         string   `json:"proxy"`
		Currency      string   `json:"currency"`
		ClientBatchID string   `json:"client_batch_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	l := admin.NewSupplierOpsLogic(c.Request.Context(), h.svcCtx)
	job, err := l.AISUBSCreateAutoReg(c.Request.Context(), req.Accounts, req.Proxy, req.Currency, req.ClientBatchID)
	result.HttpResult(c, job, err)
}

func (h *AdminHandler) AISUBSGetAutoReg(c *gin.Context) {
	l := admin.NewSupplierOpsLogic(c.Request.Context(), h.svcCtx)
	res, err := l.AISUBSGetAutoReg(c.Param("batch"))
	result.HttpResult(c, res, err)
}

func (h *AdminHandler) AISUBSCreateCodex(c *gin.Context) {
	var req struct {
		Accounts      []string `json:"accounts" binding:"required"`
		Currency      string   `json:"currency"`
		ClientBatchID string   `json:"client_batch_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	l := admin.NewSupplierOpsLogic(c.Request.Context(), h.svcCtx)
	job, err := l.AISUBSCreateCodex(c.Request.Context(), req.Accounts, req.Currency, req.ClientBatchID)
	result.HttpResult(c, job, err)
}

func (h *AdminHandler) AISUBSGetCodex(c *gin.Context) {
	l := admin.NewSupplierOpsLogic(c.Request.Context(), h.svcCtx)
	res, err := l.AISUBSGetCodex(c.Param("batch"))
	result.HttpResult(c, res, err)
}

func (h *AdminHandler) AISUBSMailboxOTP(c *gin.Context) {
	var req struct {
		Emails []string `json:"emails" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		result.ParamErrorResult(c, err)
		return
	}
	l := admin.NewSupplierOpsLogic(c.Request.Context(), h.svcCtx)
	res, err := l.AISUBSMailboxOTP(req.Emails)
	result.HttpResult(c, res, err)
}

var _ = context.Background
var _ = strconv.Itoa
var _ = xerr.InvalidParams
