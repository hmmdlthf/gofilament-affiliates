package bulletin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/golaravel/gofilament/pkg/filament"
	"github.com/golaravel/gofilament/pkg/forms"
	"github.com/golaravel/gofilament/pkg/infolists"
)

// Words are what the people are called who get the news and the rewards:
// "reseller", "resellers".
type Words struct{ One, Many string }

// Title is One with a capital.
func (w Words) Title() string { return strings.ToUpper(w.One[:1]) + w.One[1:] }

// To says who something is for.
func (w Words) To(chosen int) string {
	if chosen > 0 {
		return "Chosen " + w.Many
	}
	return "All " + w.Many
}

// Plural is "1 customer" or "3 customers".
func Plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func str(v any) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func truthy(v any) bool {
	return slices.Contains([]string{"1", "true", "on", "yes"}, strings.ToLower(str(v)))
}

func stringList(v any) (out []string) {
	switch l := v.(type) {
	case []string:
		return l
	case []any:
		for _, x := range l {
			if s := str(x); s != "" {
				out = append(out, s)
			}
		}
	case string:
		if l != "" {
			return []string{l}
		}
	}
	return out
}

// dayOf is a chosen day without its time.
func dayOf(v any) string {
	d, _, _ := strings.Cut(str(v), "T")
	return d
}

func help[T any](c T, text string) T {
	switch f := any(c).(type) {
	case *forms.TextareaField:
		f.HelperText(text)
	case interface{ HelperText(string) *forms.BaseField }:
		f.HelperText(text)
	}
	return c
}

func badge(name, label string, colors map[string]string) *infolists.BadgeEntryDef {
	b := infolists.BadgeEntry(name).Colors(colors)
	b.Label(label)
	return b
}

// refused puts an error at the box it is about: the first of pairs whose
// words are in it. The rest is where nothing matches.
func refused(err error, rest string, pairs ...[2]string) error {
	if err == nil {
		return nil
	}
	var v *forms.ValidationError
	if errors.As(err, &v) {
		return err
	}
	for _, x := range pairs {
		if strings.Contains(err.Error(), x[0]) {
			rest = x[1]
			break
		}
	}
	return &forms.ValidationError{Errors: map[string]string{rest: err.Error()}}
}

// conflict lets an action without a form say why it didn't run.
func conflict(err error) error {
	if err == nil {
		return nil
	}
	r := []rune(err.Error())
	s := strings.ToUpper(string(r[:1])) + string(r[1:])
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return filament.ActionConflict(s)
}

func pageOf[T any](rows []T, page, perPage int) []T {
	if perPage <= 0 {
		return rows
	}
	from := (max(page, 1) - 1) * perPage
	if from >= len(rows) {
		return nil
	}
	return rows[from:min(from+perPage, len(rows))]
}

// fixed is a list nobody edits or deletes in.
func fixed[T any](res *filament.BaseResource[T]) *filament.BaseResource[T] {
	return res.CanEdit(func(*filament.Context, T) bool { return false }).
		CanDelete(func(*filament.Context, T) bool { return false }).
		CanDeleteAny(func(*filament.Context) bool { return false })
}

func options(fn func(ctx *filament.Context) []forms.Option) func(context.Context) []forms.Option {
	return func(ctx context.Context) []forms.Option {
		if fc := filament.FromContext(ctx); fc != nil && fn != nil {
			return fn(fc)
		}
		return nil
	}
}
