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
	if err := svcCtx.DB.Model(&model.SystemSetting{}).Where(map[string]any{"key": public.VirtualServiceSelectionKey}).Update("value", "{}").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := vn.ListServices(); err == nil {
		t.Fatal("invalid settings must not expose services")
	}
}

type virtualRulesTransport struct {
	virtualTransport
	priceCalls int
}

func (f *virtualRulesTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == "5sim.net" && req.URL.Path == "/v1/guest/prices" && req.URL.Query().Get("product") == "first" {
		f.priceCalls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"first":{"france":{"virtual2":{"cost":0.01,"count":300}},"england":{"virtual2":{"cost":0.02,"count":100,"rate":99},"virtual5":{"cost":2.5,"count":2,"rate":10}},"unmapped":{"virtual2":{"cost":0.9,"count":4}}}}`))}, nil
	}
	return f.virtualTransport.RoundTrip(req)
}

func TestVirtualCountryAndOperatorRules(t *testing.T) {
	before := http.DefaultTransport
	transport := &virtualRulesTransport{virtualTransport: virtualTransport{t}}
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = before })
	ctx := context.Background()
	svcCtx := setupSecurityContext(t)
	vn := public.NewVirtualNumberLogic(ctx, svcCtx)
	adm := admin.NewVirtualNumberAdminLogic(ctx, svcCtx)
	showAll := true
	req := types.VirtualServiceSelectionRequest{ShowAll: &showAll, Selected: []string{}, Rules: types.VirtualServiceRules{
		" First ": {" England ": {"Virtual5", "virtual5"}}, "second": {},
	}}
	saved, err := adm.UpdateServices(req)
	if err != nil || len(saved.Rules["first"]["england"]) != 1 {
		t.Fatalf("save: %+v %v", saved, err)
	}
	services, err := vn.ListServices()
	if err != nil || len(services) != 1 || services[0].Slug != "first" || services[0].TotalQty != -1 || services[0].MinPriceToman != 0 || transport.priceCalls != 0 {
		t.Fatalf("cold catalog: %+v %v", services, err)
	}
	if _, err = vn.ListCountriesForService("second"); err == nil {
		t.Fatal("empty rule exposes countries")
	}
	countries, err := vn.ListCountriesForService("first")
	if err != nil || len(countries) != 1 || countries[0].Country != "england" || countries[0].TotalStock != 2 || countries[0].BestRate != 10 || countries[0].DefaultOperator != "virtual5" || len(countries[0].Operators) != 1 {
		t.Fatalf("filtered results: %+v %v", countries, err)
	}
	adminCountries, err := adm.GetCountries(" FIRST ")
	if err != nil || len(adminCountries) != 3 || transport.priceCalls != 1 {
		t.Fatalf("full admin catalog: %+v %v", adminCountries, err)
	}
	for _, c := range adminCountries {
		if c.Country == "unmapped" && c.CountryCode != "" {
			t.Fatal("fabricated ISO code")
		}
	}
	services, err = vn.ListServices()
	if err != nil || len(services) != 1 || services[0].TotalQty != 2 || services[0].MinPriceToman != countries[0].CheapestPriceToman || services[0].MinPriceUSD != 2.5 {
		t.Fatalf("warm catalog: %+v %v", services, err)
	}
	items, err := vn.GetCatalog()
	if err != nil || len(items) != 1 || items[0].AvailableStock != 2 || items[0].Country != "england" {
		t.Fatalf("legacy catalog: %+v %v", items, err)
	}
	user := model.Customer{ID: uuid.New(), Phone: "09120000789", IsActive: true}
	if err := svcCtx.DB.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"england", "virtual2"}, {"england", "any"}, {"england", ""}, {"france", "virtual2"}, {"any", "virtual5"}} {
		_, err = vn.CreateOrder(&types.BuyVirtualNumberRequest{Country: pair[0], Service: " FIRST ", Operator: pair[1], AuthCustomerID: &user.ID})
		var code *xerr.CodeError
		if !errors.As(err, &code) || code.GetErrCode() != xerr.VNInvalidSelection {
			t.Fatalf("unsafe buy %+v: %v", pair, err)
		}
	}
	req.Rules = nil
	saved, err = adm.UpdateServices(req)
	if err != nil || len(saved.Rules) != 2 {
		t.Fatalf("legacy client removed rules: %+v %v", saved, err)
	}
	for _, invalid := range []types.VirtualServiceRules{{"first": nil}, {"first": {"france": nil}}, {"first": {"france": {"any"}}}, {"first": {"../x": {}}}, {"first": {"france": {"bad/url"}}}} {
		req.Rules = invalid
		if _, err = adm.UpdateServices(req); err == nil {
			t.Fatalf("accepted invalid rule %+v", invalid)
		}
	}
	req.Rules = types.VirtualServiceRules{"first": {"england": {}}}
	if _, err = adm.UpdateServices(req); err != nil {
		t.Fatal(err)
	}
	countries, err = vn.ListCountriesForService("first")
	if err != nil || len(countries) != 1 || len(countries[0].Operators) != 2 || countries[0].TotalStock != 102 {
		t.Fatalf("all operators: %+v %v", countries, err)
	}
	req.Rules = types.VirtualServiceRules{}
	if _, err = adm.UpdateServices(req); err != nil {
		t.Fatal(err)
	}
	countries, err = vn.ListCountriesForService("first")
	if err != nil || len(countries) != 3 || transport.priceCalls != 1 {
		t.Fatalf("reset: %+v %v", countries, err)
	}
}
