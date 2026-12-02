package affiliates

import (
	"context"

	"github.com/golaravel/golaravel/pkg/privacy"
)

// Tenant scope
//
// Every record belongs to one tenant, or to the app's own program (TenantID
// ""). Each call works in the scope its context names, the same way as
// golaravel's pkg/payment and pkg/ledger, and fails closed:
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

type scopeKey struct{}

type scopeValue struct{ tenant string }

// ForPlatform scopes calls to the app's own program (an empty TenantID),
// whatever tenant the context carries.
func ForPlatform(ctx context.Context) context.Context { return ForTenant(ctx, "") }

// ForTenant scopes calls to one tenant's records. It is the same as
// privacy.WithTenantID, but also wins over a bypass in the context.
func ForTenant(ctx context.Context, tenantID string) context.Context {
	return context.WithValue(ctx, scopeKey{}, scopeValue{tenantID})
}

type scope struct {
	tenant string
	all    bool
}

func (s scope) owns(tenant string) bool { return s.all || s.tenant == tenant }

func resolve(ctx context.Context) (scope, error) {
	if v, ok := ctx.Value(scopeKey{}).(scopeValue); ok {
		return scope{tenant: v.tenant}, nil
	}
	if privacy.IsTenancyBypassed(ctx) {
		return scope{all: true}, nil
	}
	if t, ok := privacy.TenantFromContext(ctx); ok {
		return scope{tenant: t}, nil
	}
	return scope{}, privacy.ErrTenantMissing
}

// writeTenant is the one tenant a write works in.
func writeTenant(ctx context.Context) (string, error) {
	s, err := resolve(ctx)
	if err != nil {
		return "", err
	}
	if s.all {
		return "", privacy.ErrTenantMissing
	}
	return s.tenant, nil
}
