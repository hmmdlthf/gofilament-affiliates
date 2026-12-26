package partnerpanels

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/infolists"
	"github.com/golaravel/gofilament/pkg/saleskit"
	"github.com/golaravel/gofilament/pkg/tables"
	"github.com/hmmdlthf/golaravel/pkg/mcp"
)

// DemosSlug is the slug of the Demo shops screen.
const DemosSlug = "demo-shops"

// DemoState is how far a demo is.
type DemoState string

// Where a demo can be.
const (
	DemoNone   DemoState = "none"
	DemoMaking DemoState = "making"
	DemoReady  DemoState = "ready"
	DemoFailed DemoState = "failed"
)

// Demo is a workspace full of examples that a partner shows to customers.
type Demo struct {
	// Key names the kind, "cafe". It stays the same.
	Key string
	// Title and Note say what it is and whom to show it to.
	Title, Note string
	State       DemoState
	// Link opens it, and User and Password sign in: with the rights of
	// someone a stranger may be, because partners pass them on.
	Link, User, Password string
	// Until is when it is removed (zero: never).
	Until time.Time
}

// DemoOptions are demos partners make for themselves.
type DemoOptions struct {
	// List is every kind of demo there is for a partner's org (TenantID),
	// made or not.
	List func(ctx context.Context, account string) ([]Demo, error)
	// Make starts making one, in place of the one before, and returns at
	// once: List says DemoMaking until it is there. ErrDemoBusy: it is being
	// made already.
	Make func(ctx context.Context, account, key string) error
}

// ErrDemoBusy is Make's answer while the demo is being made.
var ErrDemoBusy = errors.New("partnerpanels: this demo is being made")

// DemoRow is a demo on the screen.
type DemoRow struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Note     string `json:"note"`
	State    string `json:"state"`
	Link     string `json:"link"`
	User     string `json:"user"`
	Password string `json:"password"`
	Until    string `json:"until"`
	// Share is what a customer gets.
	Share string `json:"share"`
}

var demoStates = map[DemoState]string{DemoNone: "Not made yet", DemoMaking: "Being made", DemoReady: "Ready", DemoFailed: "Didn't work"}

func demoRow(d Demo) *DemoRow {
	r := &DemoRow{ID: d.Key, Title: d.Title, Note: d.Note, State: cmp.Or(demoStates[d.State], demoStates[DemoNone])}
	if d.State != DemoReady {
		return r
	}
	r.Link, r.User, r.Password = d.Link, d.User, d.Password
	if !d.Until.IsZero() {
		r.Until = d.Until.Format("2 January 2006")
	}
	r.Share = "Try it yourself, on your phone or computer:\n" + d.Link + "\n\nUsername: " + d.User + "\nPassword: " + d.Password +
		"\n\nEverything in it is made up, so press whatever you like."
	return r
}

type demoScreen struct {
	o AgentOptions
	d *DemoOptions
}

func newDemos(o AgentOptions) *demoScreen {
	if o.SalesKit == nil || o.SalesKit.Demos == nil {
		return nil
	}
	return &demoScreen{o, o.SalesKit.Demos}
}

// account is whose demos the signed-in user works with ("": nobody's).
func (s *demoScreen) account(ctx *filament.Context, change bool) string {
	if ctx == nil || ctx.User() == nil {
		return ""
	}
	p, err := s.o.PartnerOf(ctx)
	if err != nil || !p.Status.Live() {
		return ""
	}
	if t := s.o.Team; t != nil {
		if l := t.Level(ctx, AreaSalesKit); !l.Sees() || change && !l.Changes() {
			return ""
		}
	}
	return p.TenantID
}

func (s *demoScreen) list(ctx *filament.Context) ([]*DemoRow, error) {
	account := s.account(ctx, false)
	if account == "" {
		return nil, nil
	}
	list, err := s.d.List(ctx.GoContext(), account)
	if err != nil {
		return nil, err
	}
	out := make([]*DemoRow, len(list))
	for i, d := range list {
		out[i] = demoRow(d)
	}
	return out, nil
}

func (s *demoScreen) find(ctx *filament.Context, id string) (*DemoRow, error) {
	list, err := s.list(ctx)
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(list, func(r *DemoRow) bool { return r.ID == id }); i >= 0 {
		return list[i], nil
	}
	return nil, filament.ErrRecordNotFound
}

// start makes one as the signed-in user.
func (s *demoScreen) start(ctx *filament.Context, id string) error {
	account := s.account(ctx, true)
	if account == "" {
		return filament.ErrForbidden
	}
	if _, err := s.find(ctx, id); err != nil {
		return err
	}
	return s.d.Make(ctx.GoContext(), account, id)
}

func (s *demoScreen) resource() *filament.BaseResource[*DemoRow] {
	res := filament.NewResource[*DemoRow](DemosSlug)
	sees := func(ctx *filament.Context) bool { return s.account(ctx, false) != "" }
	no := func(*filament.Context) bool { return false }
	never := func(*filament.Context, *DemoRow) bool { return false }
	res.ModelName("Demo shop").PluralModelName("Demo shops").NavigationGroup(cmp.Or(s.o.NavigationGroup, "Customers")).
		NavigationIcon("heroicon-play").RecordID(func(r *DemoRow) string { return r.ID }).
		CanViewAny(sees).CanView(func(ctx *filament.Context, _ *DemoRow) bool { return sees(ctx) }).
		CanCreate(no).CanEdit(never).CanDelete(never).CanDeleteAny(no)
	ready := func(r *DemoRow) bool { return r.State == demoStates[DemoReady] }
	may := func(ctx context.Context, _ *DemoRow) bool { return s.account(filament.FromContext(ctx), true) != "" }
	run := func(ctx context.Context, r *DemoRow, _ map[string]any) error {
		err := s.start(filament.FromContext(ctx), r.ID)
		if errors.Is(err, ErrDemoBusy) {
			return filament.ActionConflict("It is being made already. Give it a minute.")
		}
		return err
	}
	const started = "It takes a minute or two. You can go on with something else."
	res.Table(func(t *tables.Table[*DemoRow]) *tables.Table[*DemoRow] {
		return t.Poll("10s").Columns(
			tables.TextColumn[*DemoRow]("title").Label("Demo shop").Weight("bold"),
			tables.BadgeColumn[*DemoRow]("state").Label("Now").Colors(map[string]string{
				demoStates[DemoNone]: "gray", demoStates[DemoMaking]: "warning", demoStates[DemoReady]: "success", demoStates[DemoFailed]: "danger"}),
			tables.TextColumn[*DemoRow]("note").Label("Show it to"),
			tables.TextColumn[*DemoRow]("user").Label("Username").Copyable(),
			tables.TextColumn[*DemoRow]("password").Label("Password").Copyable(),
			tables.TextColumn[*DemoRow]("until").Label("Kept until"),
		).Actions(
			tables.Action[*DemoRow]("open").Label("Open").Icon("heroicon-arrow-top-right-on-square").Color("primary").
				Visible(ready).URL(func(r *DemoRow) string { return r.Link }),
			tables.Action[*DemoRow]("whatsapp").Label("WhatsApp").Icon("heroicon-chat-bubble-left-right").Color("success").
				Visible(ready).URL(func(r *DemoRow) string { return saleskit.WhatsApp(r.Share) }),
			tables.Action[*DemoRow]("make").Label("Make it").Icon("heroicon-sparkles").Color("primary").
				Visible(func(r *DemoRow) bool { return r.State == demoStates[DemoNone] || r.State == demoStates[DemoFailed] }).
				Authorize(may).Handle(run).SuccessMessage(started),
			tables.Action[*DemoRow]("fresh").Label("Start fresh").Icon("heroicon-arrow-path").
				Visible(ready).Authorize(may).RequiresConfirmation().ModalHeading("Start fresh?").
				ModalDescription("Everything done in this demo shop goes, and it is made again with sales up to today. "+
					"The address, username and password stay the same. Do it an hour before you show it, not while you do.").
				Handle(run).SuccessMessage(started),
			tables.ViewAction[*DemoRow](),
		)
	})
	res.Infolist(func(il *infolists.Infolist) *infolists.Infolist {
		return il.Schema(infolists.Section("Demo shop").Description("Everything in it is made up. Whoever has the username and password can use it.").Schema(
			infolists.TextEntry("title").Label("Demo shop").Weight("bold"), infolists.TextEntry("state").Label("Now"),
			infolists.TextEntry("note").Label("Show it to"), infolists.TextEntry("link").Label("Address").Copyable(),
			infolists.TextEntry("user").Label("Username").Copyable(), infolists.TextEntry("password").Label("Password").Copyable(),
			infolists.TextEntry("until").Label("Kept until"), infolists.TextEntry("share").Label("To send to a customer").Copyable()))
	})
	res.OnList(func(ctx *filament.Context, search, _, _ string, page, perPage int, _ map[string]string) ([]*DemoRow, int, error) {
		list, err := s.list(ctx)
		if err != nil {
			return nil, 0, err
		}
		q := strings.ToLower(strings.TrimSpace(search))
		list = slices.DeleteFunc(list, func(r *DemoRow) bool { return !strings.Contains(strings.ToLower(r.Title+" "+r.Note), q) })
		if perPage <= 0 {
			return list, len(list), nil
		}
		return pageOf(list, page, perPage), len(list), nil
	})
	res.OnFind(s.find)
	return res
}

func addDemos(p *filament.Panel, o AgentOptions) *filament.BaseResource[*DemoRow] {
	s := newDemos(o)
	if s == nil {
		return nil
	}
	res := s.resource()
	p.Resources(res)
	return res
}

// demoTools are the partner's demos for AI apps.
func demoTools(o AgentOptions, to ToolOptions, group string, mine func(context.Context) *mcp.Result, allow func(context.Context, *mcp.Caller) bool) []mcp.Tool {
	s := newDemos(o)
	if s == nil {
		return nil
	}
	return []mcp.Tool{{
		Name: "demo_shops_list", Title: "List your demo shops", Group: group, Ability: to.ability(DemosSlug + ".viewAny"), Allow: allow, Annotations: readOnlyTool,
		Description: "Shops full of made-up sales to show to customers: which are ready, their address, username and password, and a text to send. It sends nothing.",
		Input:       mcp.Object(map[string]mcp.Schema{}),
		Handle: func(ctx context.Context, _ *mcp.Caller, _ mcp.Args) (mcp.Result, error) {
			if bad := mine(ctx); bad != nil {
				return *bad, nil
			}
			list, err := s.list(toolCtx(ctx))
			if err != nil {
				return mcp.Result{}, err
			}
			return mcp.JSON(map[string]any{"items": list}), nil
		},
	}, {
		Name: "demo_shops_make", Title: "Make a demo shop", Group: group, Ability: to.change(DemosSlug + ".make"), Allow: allow, Annotations: changeTool,
		Description: "Makes a demo shop, with sales up to today. When there is one already, everything done in it goes. It takes a minute or two: call demo_shops_list to see when it is ready.",
		Input:       mcp.Object(map[string]mcp.Schema{"id": mcp.String("From demo_shops_list")}, "id"),
		Handle: func(ctx context.Context, _ *mcp.Caller, a mcp.Args) (mcp.Result, error) {
			if bad := mine(ctx); bad != nil {
				return *bad, nil
			}
			err := s.start(toolCtx(ctx), a.String("id"))
			switch {
			case errors.Is(err, filament.ErrForbidden):
				return mcp.Error("You may not make demo shops."), nil
			case errors.Is(err, filament.ErrRecordNotFound):
				return mcp.Error("There is no such demo shop.", "call demo_shops_list for the ids"), nil
			case errors.Is(err, ErrDemoBusy):
				return mcp.Error("It is being made already."), nil
			case err != nil:
				return mcp.Result{}, err
			}
			return mcp.JSON(map[string]any{"id": a.String("id"), "state": demoStates[DemoMaking]}), nil
		},
	}}
}
