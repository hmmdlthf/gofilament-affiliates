package billing

import (
	"testing"
	"time"
)

func TestSubscriptionOfferPriceAt(t *testing.T) {
	from := time.Date(2027, 1, 9, 12, 0, 0, 0, time.UTC)
	o := &SubscriptionOffer{Prices: map[string]int64{"p": 1500}, From: from, Until: from.AddDate(0, 12, 0)}
	for _, c := range []struct {
		price string
		at    time.Time
		ok    bool
	}{
		{"p", from.Add(-time.Second), false},
		{"p", from, true},
		{"p", from.AddDate(0, 11, 0), true},
		{"p", from.AddDate(0, 12, 0), false},
		{"other", from, false},
	} {
		if v, ok := o.PriceAt(c.price, c.at); ok != c.ok || (ok && v != 1500) {
			t.Errorf("%s at %s: %d %v", c.price, c.at, v, ok)
		}
	}
	if _, ok := (*SubscriptionOffer)(nil).PriceAt("p", from); ok {
		t.Error("nil offer has a price")
	}
}
