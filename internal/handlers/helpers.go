package handlers

import (
	"fmt"
	"sort"
	"strconv"
	"time"

	"zenvosoft.com/retail-execution-app/internal/domain"
	"zenvosoft.com/retail-execution-app/internal/platform/fault"
	"zenvosoft.com/retail-execution-app/internal/platform/web"
)

// finish saves a form with its own page. When the form or the rules find a
// mistake, the page is shown again with the values that were typed.
func finish(c *web.Ctx, f *web.Form, page, title string, data any, save func() (to, message string, err error)) error {
	if f.OK() {
		to, message, err := save()
		if err == nil {
			return c.Redirect(to, "ok", message)
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid(page, title, data)
}

// act runs a small form without its own page. Mistakes are shown on the page it
// came from.
func act(c *web.Ctx, f *web.Form, to, message string, do func() error) error {
	if err := formFault(f); err != nil {
		return err
	}
	if err := do(); err != nil {
		return err
	}
	return c.Redirect(to, "ok", message)
}

func formFault(f *web.Form) error {
	if f.OK() {
		return nil
	}
	messages := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		messages = append(messages, m)
	}
	sort.Strings(messages)
	return fault.Invalid("", "%s", messages[0])
}

func queryID(c *web.Ctx, name string) int64 {
	id, err := strconv.ParseInt(c.Query(name), 10, 64)
	if err != nil || id < 1 {
		return 0
	}
	return id
}

func queryDate(c *web.Ctx, name string) time.Time {
	t, err := time.ParseInLocation("2006-01-02", c.Query(name), time.Local)
	if err != nil {
		return time.Time{}
	}
	return t
}

// period reads from and to, defaulting to the last 30 days. Both are dates;
// until is the exclusive end.
func period(c *web.Ctx) (from, to, until time.Time) {
	if to = queryDate(c, "to"); to.IsZero() {
		to = domain.Today()
	}
	if from = queryDate(c, "from"); from.IsZero() {
		from = to.AddDate(0, 0, -29)
	}
	return from, to, to.AddDate(0, 0, 1)
}

func exportLink(c *web.Ctx, path string) string {
	if c.R.URL.RawQuery == "" {
		return path
	}
	return path + "?" + c.R.URL.RawQuery
}

// stamp formats a time for exports and the API; zero gives "".
func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func whole(n int64) string { return strconv.FormatInt(n, 10) }

func decimal(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }

func path(format string, id int64) string { return fmt.Sprintf(format, id) }

func options(values []string) []web.Option {
	out := make([]web.Option, 0, len(values))
	for _, v := range values {
		out = append(out, web.Option{Value: v, Label: v})
	}
	return out
}
