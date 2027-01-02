// Package bulletin is what the ones who run a program send to the people who
// sell for it: news, sales material and lessons, and extra rewards for a
// goal. The rules and the screens are here once, for a distributor and its
// resellers (partners, partnerpanels) and for a business and its affiliates
// (affiliates, panels). Each keeps its own records.
package bulletin

import (
	"errors"
	"net/url"
	"strings"
	"time"
)

const dayLayout = time.DateOnly

// Kind says what a message is.
type Kind string

// The kinds of messages.
const (
	Note     Kind = "news"
	Material Kind = "material"
	Lesson   Kind = "lesson"
)

// Message is something to tell, with a link or without.
type Message struct {
	Kind Kind
	// Title, Text and Link: a page, a video or a file on the web.
	Title, Text, Link string
}

// Clean is the message without spaces around it, or why it can't be sent.
func (m Message) Clean() (Message, error) {
	m.Title, m.Text, m.Link = strings.TrimSpace(m.Title), strings.TrimSpace(m.Text), strings.TrimSpace(m.Link)
	switch m.Kind {
	case "":
		m.Kind = Note
	case Note, Material, Lesson:
	default:
		return m, errors.New("news, material or a lesson")
	}
	switch {
	case m.Title == "" || len([]rune(m.Title)) > 120 || strings.ContainsAny(m.Title, "\r\n"):
		return m, errors.New("give it a title of up to 120 characters")
	case m.Text == "" && m.Link == "":
		return m, errors.New("write a text or add a link")
	case len([]rune(m.Text)) > 5000:
		return m, errors.New("keep the text under 5,000 characters")
	}
	if m.Link != "" {
		if u, err := url.Parse(m.Link); err != nil || u.Scheme != "https" || u.Host == "" || len(m.Link) > 1000 {
			return m, errors.New("a link starts with https://")
		}
	}
	return m, nil
}

const (
	// PayingGrace is how many days after a reward's last day its customers
	// may still start to pay, when only those who pay count.
	PayingGrace = 30
	// rewardGrace is how long after its last day a reward is still counted,
	// for what comes in late.
	rewardGrace = 2
)

// Terms are what a reward is and what it takes.
type Terms struct {
	Title string
	// Gives is what they get, in words: "A tablet", "Rs 25,000".
	Gives, Text string
	// Customers is how many new customers they need; Paying counts only those
	// who pay, not trials. Sales is an amount to reach, in minor units of
	// Currency.
	Customers int
	Paying    bool
	Sales     int64
	Currency  string
	// From and Until are the first and last day, 2006-01-02.
	From, Until string
}

// Clean is the terms as they are kept, or why they can't be. sales says what
// Sales counts: "what they buy from you".
func (t Terms) Clean(now time.Time, sales string) (Terms, error) {
	today := now.UTC().Format(dayLayout)
	t.Title, t.Gives, t.Text = strings.TrimSpace(t.Title), strings.TrimSpace(t.Gives), strings.TrimSpace(t.Text)
	t.Paying = t.Paying && t.Customers > 0
	t.From, t.Until, t.Currency = strings.TrimSpace(t.From), strings.TrimSpace(t.Until), strings.ToUpper(strings.TrimSpace(t.Currency))
	if t.From == "" {
		t.From = today
	}
	if t.Sales == 0 {
		t.Currency = ""
	}
	from, err1 := time.Parse(dayLayout, t.From)
	until, err2 := time.Parse(dayLayout, t.Until)
	switch {
	case t.Title == "" || len([]rune(t.Title)) > 120 || strings.ContainsAny(t.Title, "\r\n"):
		return t, errors.New("give it a title of up to 120 characters")
	case t.Gives == "" || len([]rune(t.Gives)) > 200:
		return t, errors.New("say what they get, in up to 200 characters")
	case len([]rune(t.Text)) > 2000:
		return t, errors.New("keep the text under 2,000 characters")
	case t.Customers < 0 || t.Customers > 100_000 || t.Sales < 0:
		return t, errors.New("a goal is a number from 0")
	case t.Customers == 0 && t.Sales == 0:
		return t, errors.New("set a goal: new customers, or " + sales)
	case t.Sales > 0 && len(t.Currency) != 3:
		return t, errors.New("the currency of the goal")
	case err1 != nil || err2 != nil || until.Before(from):
		return t, errors.New("the last day is on or after the first day")
	case t.Until < today:
		return t, errors.New("the last day is over already")
	case until.Sub(from) > 366*24*time.Hour:
		return t, errors.New("the last day is at most a year after the first day")
	}
	return t, nil
}

// State is where a reward is in time.
type State string

// The states of a reward.
const (
	Coming  State = "coming"
	Running State = "running"
	Over    State = "over"
	Stopped State = "stopped"
)

// State is where the reward is at a time. stopped is when it was ended early
// (zero: it wasn't).
func (t Terms) State(now, stopped time.Time) State {
	today := now.UTC().Format(dayLayout)
	switch {
	case !stopped.IsZero():
		return Stopped
	case today < t.From:
		return Coming
	case today > t.Until:
		return Over
	}
	return Running
}

// Counting reports whether somebody can still reach it.
func (t Terms) Counting(now, stopped time.Time) bool {
	grace := rewardGrace
	if t.Paying {
		grace = PayingGrace
	}
	return stopped.IsZero() && now.UTC().Format(dayLayout) >= t.From && now.UTC().AddDate(0, 0, -grace).Format(dayLayout) <= t.Until
}

// In reports whether something that happened at a time counts.
func (t Terms) In(at time.Time) bool {
	d := at.UTC().Format(dayLayout)
	return d >= t.From && d <= t.Until
}

// Met reports whether this is enough.
func (t Terms) Met(customers int, sales int64) bool {
	return customers >= t.Customers && sales >= t.Sales
}

// Given is a reward that was handed over.
type Given struct {
	Day  string `json:"day"`
	Note string `json:"note,omitempty"`
	By   string `json:"by,omitempty"`
}

// Clean is g on a day, or why it can't be kept.
func (g Given) Clean(now time.Time) (Given, error) {
	if g.Day = strings.TrimSpace(g.Day); g.Day == "" {
		g.Day = now.UTC().Format(dayLayout)
	}
	if len([]rune(g.Note)) > 500 {
		return g, errors.New("keep the note under 500 characters")
	}
	if _, err := time.Parse(dayLayout, g.Day); err != nil {
		return g, errors.New("choose the day")
	}
	return g, nil
}
