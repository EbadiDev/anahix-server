package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/EbadiDev/anahix-server/internal/logic/provider/fulfillment"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
)

func (l *SupplierOpsLogic) aisuBSAdapterAndConfig() (*fulfillment.AISUBSAdapter, fulfillment.ProviderConfig, error) {
	cfg, err := fulfillment.LoadProviderConfig(l.svcCtx.DB.WithContext(l.ctx), fulfillment.ProviderAISUBS)
	if err != nil || strings.TrimSpace(cfg.APIKey) == "" {
		return nil, fulfillment.ProviderConfig{}, xerr.NewErrMsg("کلید API آی‌سابس (AISUBS) تنظیم نشده است")
	}
	return &fulfillment.AISUBSAdapter{}, cfg, nil
}

func (l *SupplierOpsLogic) AISUBSProxies() ([]fulfillment.AISUBSAutoRegProxy, error) {
	adapter, cfg, err := l.aisuBSAdapterAndConfig()
	if err != nil {
		return nil, err
	}
	proxies, err := adapter.GetAutoRegProxies(nil, cfg)
	if err != nil {
		return nil, xerr.NewErrMsg(err.Error())
	}
	return proxies, nil
}

func (l *SupplierOpsLogic) AISUBSCreateAutoReg(ctx context.Context, accounts []string, proxy, currency, clientBatchID string) (*model.FulfillmentJob, error) {
	adapter, cfg, err := l.aisuBSAdapterAndConfig()
	if err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		return nil, xerr.NewErrCodeMsg(xerr.InvalidParams, "لیست اکانت‌ها الزامی است")
	}
	if clientBatchID == "" {
		clientBatchID = uuid.New().String()
	}
	res, err := adapter.CreateAutoRegBatch(cfg, accounts, proxy, currency, clientBatchID)
	if err != nil {
		return nil, xerr.NewErrMsg(err.Error())
	}
	batchID := stringFromMap(res, "batch")
	status := stringFromMap(res, "status")
	if status == "" {
		status = "queued"
	}
	reqJSON, _ := json.Marshal(map[string]interface{}{"accounts": len(accounts), "proxy": proxy, "currency": currency})
	resJSON, _ := json.Marshal(res)
	job := model.FulfillmentJob{
		SourceKey:   fulfillment.ProviderAISUBS,
		ToolType:    "autoreg",
		BatchID:     batchID,
		ClientRef:   clientBatchID,
		Status:      status,
		RequestJSON: string(reqJSON),
		ResultJSON:  string(resJSON),
	}
	l.svcCtx.DB.WithContext(l.ctx).Create(&job)
	return &job, nil
}

func (l *SupplierOpsLogic) AISUBSGetAutoReg(batchID string) (map[string]interface{}, error) {
	adapter, cfg, err := l.aisuBSAdapterAndConfig()
	if err != nil {
		return nil, err
	}
	res, err := adapter.GetAutoRegBatch(cfg, batchID)
	if err != nil {
		return nil, xerr.NewErrMsg(err.Error())
	}
	l.updateJobFromResult("autoreg", batchID, res)
	return res, nil
}

func (l *SupplierOpsLogic) AISUBSCreateCodex(ctx context.Context, accounts []string, currency, clientBatchID string) (*model.FulfillmentJob, error) {
	adapter, cfg, err := l.aisuBSAdapterAndConfig()
	if err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		return nil, xerr.NewErrCodeMsg(xerr.InvalidParams, "لیست اکانت‌ها الزامی است")
	}
	if clientBatchID == "" {
		clientBatchID = uuid.New().String()
	}
	res, err := adapter.CreateCodexBatch(cfg, accounts, currency, clientBatchID)
	if err != nil {
		return nil, xerr.NewErrMsg(err.Error())
	}
	batchID := stringFromMap(res, "batch")
	status := stringFromMap(res, "status")
	if status == "" {
		status = "queued"
	}
	reqJSON, _ := json.Marshal(map[string]interface{}{"accounts": len(accounts), "currency": currency})
	resJSON, _ := json.Marshal(res)
	job := model.FulfillmentJob{
		SourceKey:   fulfillment.ProviderAISUBS,
		ToolType:    "codex",
		BatchID:     batchID,
		ClientRef:   clientBatchID,
		Status:      status,
		RequestJSON: string(reqJSON),
		ResultJSON:  string(resJSON),
	}
	l.svcCtx.DB.WithContext(l.ctx).Create(&job)
	return &job, nil
}

func (l *SupplierOpsLogic) AISUBSGetCodex(batchID string) (map[string]interface{}, error) {
	adapter, cfg, err := l.aisuBSAdapterAndConfig()
	if err != nil {
		return nil, err
	}
	res, err := adapter.GetCodexBatch(cfg, batchID)
	if err != nil {
		return nil, xerr.NewErrMsg(err.Error())
	}
	l.updateJobFromResult("codex", batchID, res)
	return res, nil
}

func (l *SupplierOpsLogic) AISUBSMailboxOTP(emails []string) (map[string]interface{}, error) {
	adapter, cfg, err := l.aisuBSAdapterAndConfig()
	if err != nil {
		return nil, err
	}
	if len(emails) == 0 || len(emails) > 50 {
		return nil, xerr.NewErrCodeMsg(xerr.InvalidParams, "تعداد ایمیل‌ها باید بین ۱ تا ۵۰ باشد")
	}
	res, err := adapter.MailboxOTP(cfg, emails)
	if err != nil {
		return nil, xerr.NewErrMsg(err.Error())
	}
	return res, nil
}

func (l *SupplierOpsLogic) updateJobFromResult(toolType, batchID string, res map[string]interface{}) {
	status := stringFromMap(res, "status")
	if status == "" {
		return
	}
	resJSON, _ := json.Marshal(res)
	var job model.FulfillmentJob
	if err := l.svcCtx.DB.WithContext(l.ctx).
		Where("tool_type = ? AND batch_id = ?", toolType, batchID).
		Order("created_at desc").First(&job).Error; err != nil {
		return
	}
	_ = l.svcCtx.DB.WithContext(l.ctx).Model(&model.FulfillmentJob{}).
		Where("id = ?", job.ID).
		Updates(map[string]interface{}{"status": status, "result_json": string(resJSON)}).Error
}

func stringFromMap(m map[string]interface{}, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key]; ok {
		switch t := v.(type) {
		case string:
			return t
		case float64:
			return fmt.Sprintf("%v", t)
		}
	}
	return ""
}

var _ = errors.New
