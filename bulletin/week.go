package bulletin

import (
	"fmt"
	"strings"
	"time"

	talks "github.com/hmmdlthf/golaravel/pkg/leads"
)

const (
	// weeklyDays is how many days from Monday a summary may still go out,
	// such as after the app was down.
	weeklyDays = 3
	// weeklyNames is how many names a line has at most.
	weeklyNames = 5
	// rewardEnds is how many days before its last day a reward is in the
	// summary of who hasn't reached it.
	rewardEnds = 14
)

// Week is somebody's weekly summary: what changed in the week that ended, and
// what there is to do now.
type Week struct {
	// From and Until are the first day of the week that ended, and of this one.
	From, Until time.Time
	Changed, Do []WeekLine
}

// WeekLine is a line of a summary, and the screen to see more on.
type WeekLine struct{ Text, Slug string }

// WeekEnded is an empty summary of the last week before now. loc is where a
// week starts (nil: UTC).
func WeekEnded(now time.Time, loc *time.Location) Week {
	if loc == nil {
		loc = time.UTC
	}
	t := now.In(loc)
	w := Week{Until: time.Date(t.Year(), t.Month(), t.Day()-(int(t.Weekday())+6)%7, 0, 0, 0, 0, loc)}
	w.From = w.Until.AddDate(0, 0, -7)
	return w
}

// Goes reports whether the summary may go out now: from Monday at hour, for
// three days.
func (w *Week) Goes(now time.Time, hour int) bool {
	return !now.Before(w.Until.Add(time.Duration(hour)*time.Hour)) && now.Before(w.Until.AddDate(0, 0, weeklyDays))
}

// Monday is the day the summary is for, 2006-01-02.
func (w *Week) Monday() string { return w.Until.Format(dayLayout) }

// Empty reports whether there is nothing to tell.
func (w *Week) Empty() bool { return len(w.Changed)+len(w.Do) == 0 }

// In reports whether t is in the week that ended.
func (w *Week) In(t time.Time) bool { return !t.Before(w.From) && t.Before(w.Until) }

// News adds a line of what changed, and Todo one of what there is to do. slug
// is the screen to see more on ("": none).
func (w *Week) News(slug, text string) { w.Changed = append(w.Changed, WeekLine{text, slug}) }

// Todo adds something to do.
func (w *Week) Todo(slug, text string) { w.Do = append(w.Do, WeekLine{text, slug}) }

// Named adds the names to a text, but not too many.
func Named(text string, names []string) string {
	if len(names) == 0 {
		return text
	}
	more := ""
	if n := len(names) - weeklyNames; n > 0 {
		names, more = names[:weeklyNames], fmt.Sprintf(" and %d more", n)
	}
	return text + ": " + strings.Join(names, ", ") + more
}

// Earned adds what the week brought, by currency (moneyText says it).
func (w *Week) Earned(sum map[string]int64, moneyText func(map[string]int64) string) {
	if len(sum) > 0 {
		w.News("", "You earned "+moneyText(sum))
	}
}

// Reward adds a reward somebody hasn't reached yet, when it ends soon.
func (w *Week) Reward(slug string, t Terms, x Progress, now, stopped time.Time) {
	ends, err := time.Parse(dayLayout, t.Until)
	if err != nil || t.State(now, stopped) != Running || !x.ReachedAt.IsZero() || ends.After(now.AddDate(0, 0, rewardEnds)) {
		return
	}
	w.Todo(slug, fmt.Sprintf("The reward “%s” ends on %s. You have %s", t.Title, ends.Format("2 January"), t.SoFar(x.Customers, x.Sales)))
}

// Leads adds the leads of one list: the ones who came and were won, and who
// to get back to this week. one and many are what they are called.
func (w *Week) Leads(l *talks.Leads, list []*talks.Lead, slug, one, many string) {
	last := w.Until.AddDate(0, 0, 6).Format(dayLayout)
	var due []string
	fresh, won, lost := 0, 0, 0
	for _, x := range list {
		if w.In(x.CreatedAt) {
			fresh++
		}
		if !x.Open() && w.In(x.ClosedAt) {
			if x.Stage == talks.StageWon {
				won++
			} else {
				lost++
			}
		}
		if x.Open() && x.PassedTo == "" && (l.Due(x) != "" || x.NextAt != "" && x.NextAt <= last) {
			due = append(due, x.Name)
		}
	}
	var parts []string
	for _, x := range []struct {
		n    int
		text string
	}{{fresh, "new"}, {won, "won"}, {lost, "lost"}} {
		if x.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", x.n, x.text))
		}
	}
	if len(parts) > 0 {
		w.News(slug, strings.ToUpper(many[:1])+many[1:]+": "+strings.Join(parts, ", "))
	}
	if len(due) > 0 {
		w.Todo(slug, Named(Plural(len(due), one, many)+" to get back to this week", due))
	}
}
