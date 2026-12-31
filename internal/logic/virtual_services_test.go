package logic_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/EbadiDev/anahix-server/internal/logic/admin"
	"github.com/EbadiDev/anahix-server/internal/logic/public"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
)

type virtualTransport struct{ t *testing.T }

func (f virtualTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "5sim.net" {
		return nil, errors.New("offline")
	}
	if r.URL.Path != "/v1/guest/products/any/any" {
		f.t.Fatalf("hidden service reached upstream: %s", r.URL.Path)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"first":{"Price":1,"Qty":4},"second":{"Price":2,"Qty":5},"empty":{"Price":0,"Qty":0}}`))}, nil
}

func TestVirtualServicesSelection(t *testing.T) {
	previous := http.DefaultTransport
	http.DefaultTransport = virtualTransport{t}
	t.Cleanup(func() { http.DefaultTransport = previous })
	ctx := context.Background()
	svcCtx := setupSecurityContext(t)
	vn := public.NewVirtualNumberLogic(ctx, svcCtx)
	adm := admin.NewVirtualNumberAdminLogic(ctx, svcCtx)
	all, err := adm.GetServices()
	if err != nil || !all.ShowAll || len(all.Services) != 3 {
		t.Fatalf("admin: %+v, %v", all, err)
	}
	if items, err := vn.ListServices(); err != nil || len(items) != 2 {
		t.Fatalf("default: %+v, %v", items, err)
	}
	showAll := false
	req := types.VirtualServiceSelectionRequest{ShowAll: &showAll, Selected: []string{" First ", "first", "temporarily_absent"}}
	if _, err := adm.UpdateServices(req); err != nil {
		t.Fatal(err)
	}
	all, err = adm.GetServices()
	if err != nil || all.ShowAll || len(all.Services) != 3 || len(all.Selected) != 2 {
		t.Fatalf("admin selection: %+v, %v", all, err)
	}
	if items, err := vn.ListServices(); err != nil || len(items) != 1 || items[0].Slug != "first" {
		t.Fatalf("selected: %+v, %v", items, err)
	}
	user := model.Customer{ID: uuid.New(), Phone: "09120000123", IsActive: true}
	if err := svcCtx.DB.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	var code *xerr.CodeError
	if _, err := vn.ListCountriesForService(" Second "); !errors.As(err, &code) || code.GetErrCode() != xerr.VNInvalidSelection {
		t.Fatalf("prices: %v", err)
	}
	if _, err := vn.CreateOrder(&types.BuyVirtualNumberRequest{Country: "england", Service: "SECOND", AuthCustomerID: &user.ID}); !errors.As(err, &code) || code.GetErrCode() != xerr.VNInvalidSelection {
		t.Fatalf("buy: %v", err)
	}
	for _, invalid := range [][]string{nil, {"../test"}} {
		req.Selected = invalid
		if _, err := adm.UpdateServices(req); err == nil {
			t.Fatalf("invalid selection accepted: %v", invalid)
		}
	}
	req.Selected = []string{}
	if _, err := adm.UpdateServices(req); err != nil {
		t.Fatal(err)
	}
	if items, err := vn.ListServices(); err != nil || items == nil || len(items) != 0 {
		t.Fatalf("hide all: %+v, %v", items, err)
	}
	if err := svcCtx.DB.Model(&model.SystemSetting{}).Where("key = ?", public.VirtualServiceSelectionKey).Update("value", "{}").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := vn.ListServices(); err == nil {
		t.Fatal("invalid settings must not expose services")
	}
}
