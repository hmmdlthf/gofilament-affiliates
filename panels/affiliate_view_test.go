package panels

import (
	"testing"

	"github.com/golaravel/gofilament/pkg/infolists"
)

// The row keeps the raw status in a private field: the page shows the words.
func TestAffiliatePageShowsTheStatus(t *testing.T) {
	m, _ := infolists.BadgeEntry("status").APIData(infolists.APIContext{}, &AffiliateRow{Status: "Active"})
	if m["value"] != "Active" {
		t.Fatalf("status = %q, want Active", m["value"])
	}
}
