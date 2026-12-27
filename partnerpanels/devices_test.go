package partnerpanels_test

import (
	"context"
	"strings"
	"testing"

	"github.com/golaravel/gofilament-affiliates/partnerpanels"
	"github.com/golaravel/gofilament-affiliates/partners"
	"github.com/golaravel/gofilament/pkg/devices"
	things "github.com/hmmdlthf/golaravel/pkg/devices"
)

func (a *teamApp) devicesConfig() *devices.Config {
	a.t.Helper()
	engine, err := things.New(things.Options{Store: &things.MemoryStore{}})
	if err != nil {
		a.t.Fatal(err)
	}
	return &devices.Config{Devices: engine}
}

// A reseller gives devices to its customers. An employee with only their own
// customers sees the stock and what those have. Agents have no devices.
func TestDevicesOfPartners(t *testing.T) {
	ctx := context.Background()
	const list = "resources/" + devices.SlugDevices
	agent := newTeamApp(t, partners.Agent)
	if code, _ := agent.do("1", "GET", list, nil); code < 400 {
		t.Error("an agent has devices")
	}
	a := newTeamApp(t, partners.Reseller)
	a.ready()
	a.live(a.p.ID, "org", "")
	var ids []string
	for _, s := range []string{"shop-1", "shop-2"} {
		at, err := a.m.AttributeManual(ctx, s, a.p.ID, "staff")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, at.ID)
	}
	a.want(201, "1", "POST", list, map[string]any{"kind": "Till", "model": "Sunmi", "serials": "S1\nS2\nS3\nS4"})
	engine := a.opts.Devices.Devices
	all, err := engine.List(ctx, "org")
	if err != nil || len(all) != 4 {
		t.Fatal(all, err)
	}
	give := func(i int, who string, data map[string]any) string {
		t.Helper()
		data["deal"], data["months"], data["day"] = "sold", 12, engine.Today()
		return a.want(200, who, "POST", list+"/"+all[i].ID+"/actions/give", data)
	}
	form := a.want(200, "1", "GET", list+"/"+all[0].ID+"/actions/give/form", nil)
	a.has(form, "customer:shop-1", "customer:shop-2")
	give(0, "1", map[string]any{"customer": "customer:shop-1"})
	give(1, "1", map[string]any{"customer": "customer:shop-2"})
	give(2, "1", map[string]any{"holder": "Corner Shop"})

	// Ed looks after the first customer only
	a.want(200, "1", "PUT", "resources/my-team/2", everything("own"))
	a.want(200, "1", "PUT", "resources/"+partnerpanels.CustomerOnboardingSlug+"/"+ids[0], map[string]any{"in_charge": "2", "next_at": "", "done_steps": []string{}})
	out := a.want(200, "2", "GET", list, nil)
	a.has(out, "S1", "S4")
	a.hasNot(out, "S2", "S3", "Corner Shop")
	a.want(404, "2", "GET", list+"/"+all[1].ID, nil)
	form = a.want(200, "2", "GET", list+"/"+all[3].ID+"/actions/give/form", nil)
	a.has(form, "customer:shop-1")
	a.hasNot(form, "customer:shop-2")
	give(3, "2", map[string]any{"holder": "Ed's friend"})
	a.has(a.want(200, "2", "GET", list, nil), "S4")

	if _, err := a.m.SaveMember(ctx, a.p.ID, "2", "1", func(x *partners.Member) error {
		x.Areas[partnerpanels.AreaDevices] = partners.AreaSee
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a.want(200, "2", "GET", list, nil)
	a.want(403, "2", "POST", list, map[string]any{"kind": "Till", "model": "Sunmi"})
}

// A distributor gives devices to its resellers.
func TestDevicesOfDistributors(t *testing.T) {
	a := newTeamApp(t, partners.Distributor)
	a.ready()
	a.live(a.p.ID, "org", "")
	r := a.joins(partners.Reseller, "Nuwan", a.p.ID)
	const list = "resources/" + devices.SlugDevices
	a.want(201, "1", "POST", list, map[string]any{"kind": "Till", "model": "Sunmi", "count": 1})
	all, _ := a.opts.Devices.Devices.List(context.Background(), "org")
	form := a.want(200, "1", "GET", list+"/"+all[0].ID+"/actions/give/form", nil)
	if !strings.Contains(form, "reseller:"+r.ID) {
		t.Errorf("the reseller can't be chosen: %s", form)
	}
}
