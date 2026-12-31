package panels_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/affiliates"
	"github.com/golaravel/gofilament-affiliates/panels"
	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/hmmdlthf/golaravel/pkg/auth"
	"github.com/hmmdlthf/golaravel/pkg/golaravel"
	"github.com/hmmdlthf/golaravel/pkg/ledger"
)

func TestStartTurnsProgramsOn(t *testing.T) {
	m, err := affiliates.New(affiliates.Options{Store: affiliates.NewMemoryStore(), Ledger: ledger.New(ledger.Options{Tenancy: true}),
		LinkKey: []byte("k"), BaseURL: "https://shop.test"})
	if err != nil {
		t.Fatal(err)
	}
	on, denied := map[string]bool{}, true
	p := filament.NewPanel("app").Path("/app").
		TokenValidator(func(*filament.Context, string) (auth.Authenticatable, error) {
			return &filament.PanelUser{ID: "1", Login: "owner"}, nil
		}).
		Tenancy(&filament.TenantConfig{CanAccessTenant: func(*filament.Context, string) bool { return true }})
	panels.Start(p, m, panels.StartOptions{Resellers: true,
		Options: panels.Options{Can: func(*filament.Context, string) bool { return !denied }},
		Show:    func(ctx *filament.Context) bool { return !on[ctx.Tenant()] },
		TurnOn: func(ctx context.Context) error {
			on[filament.FromContext(ctx).Tenant()] = true
			return nil
		}})
	g := golaravel.New()
	if err := p.Register(g); err != nil {
		t.Fatal(err)
	}
	do := func(method, path string, body any) (int, string) {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "http://example.com/app/api/resources/affiliate-start"+path, strings.NewReader(string(b)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer t")
		req.Header.Set("X-Tenant-ID", "one")
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	if code, out := do("GET", "", nil); code != 200 || !strings.Contains(out, "Distributors") {
		t.Fatalf("%d %s", code, out)
	}
	const act = "/actions/turn_on"
	if code, _ := do("POST", act, map[string]any{"percent": "10"}); code < 400 || on["one"] {
		t.Fatalf("without the permission: %d", code)
	}
	denied = false
	for _, bad := range []string{"200", "-1", "ten", "NaN"} {
		if code, out := do("POST", act, map[string]any{"percent": bad}); code < 400 || !strings.Contains(out, "from 0 to 100") || on["one"] {
			t.Fatalf("%s: %d %s", bad, code, out)
		}
	}
	if code, out := do("POST", act, map[string]any{"percent": "12.5"}); code >= 300 || !on["one"] {
		t.Fatalf("turned on: %d %s", code, out)
	}
	plans, _ := m.Plans(affiliates.ForTenant(context.Background(), "one"))
	if len(plans) != 1 || !plans[0].Default || plans[0].Rules[0].Rate != 1250 {
		t.Fatalf("plans %+v", plans)
	}
	if code, _ := do("GET", "", nil); code < 400 {
		t.Fatalf("the screen stays: %d", code)
	}
}
