package partners

import "context"

// TakeWeek reports whether the partner's summary of the week that starts on
// monday (2006-01-02) is still to be sent, and remembers that it is: only the
// first call says yes.
func (m *Manager) TakeWeek(ctx context.Context, partnerID, monday string) (bool, error) {
	first := false
	_, err := change[Partner](ctx, m, kindPartner, partnerID, func(p *Partner) error {
		if first = p.WeeklyAt < monday; first {
			p.WeeklyAt = monday
		}
		return nil
	})
	return first && err == nil, err
}
