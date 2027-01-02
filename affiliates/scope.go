package affiliates

import (
	"context"

	"github.com/hmmdlthf/golaravel/pkg/tenantscope"
)

// Tenant scope
//
// Every record belongs to one tenant, or to the app's own program (TenantID
// ""). Each call works in the scope its context names, the same way as
// golaravel's pkg/payment and pkg/ledger (the rule is golaravel's
// pkg/tenantscope), and fails closed:
//
//   - ForPlatform(ctx): the app's own program (an empty TenantID);
//   - ForTenant(ctx, id), or privacy.WithTenantID: that tenant's records;
//   - privacy.WithBypassTenancy(ctx): reads see every tenant (a super admin
//     screen, the RunDue schedule); writes need one of the above;
//   - none of these: privacy.ErrTenantMissing.
//
// A record outside the scope answers ErrNotFound, never "forbidden", so ids
// of other tenants cannot be probed. Events and background work take the
// scope from the record they touch.

const scopePkg = "affiliates"

// ForPlatform scopes calls to the app's own program (an empty TenantID),
// whatever tenant the context carries.
func ForPlatform(ctx context.Context) context.Context { return tenantscope.Platform(ctx, scopePkg) }

// ForTenant scopes calls to one tenant's records. It is the same as
// privacy.WithTenantID, but also wins over a bypass in the context.
func ForTenant(ctx context.Context, tenantID string) context.Context {
	return tenantscope.For(ctx, scopePkg, tenantID)
}

type scope struct {
	tenant string
	all    bool
}

func (s scope) owns(tenant string) bool { return s.all || s.tenant == tenant }

func resolve(ctx context.Context) (scope, error) {
	s, err := tenantscope.Resolve(ctx, scopePkg, true)
	return scope{tenant: s.Tenant, all: s.All}, err
}

// writeTenant is the one tenant a write works in.
func writeTenant(ctx context.Context) (string, error) { return tenantscope.Write(ctx, scopePkg, true) }

// TenantOf is the tenant ctx works in; "" for the app's own program, and
// when ctx names none. For the functions of Options that get a context.
func TenantOf(ctx context.Context) string {
	t, err := writeTenant(ctx)
	if err != nil {
		return ""
	}
	return t
}
