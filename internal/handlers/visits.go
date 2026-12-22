package handlers

import (
	"fmt"
	"strconv"

	"zenvosoft.com/retail-execution-app/internal/domain"
	"zenvosoft.com/retail-execution-app/internal/platform/auth"
	"zenvosoft.com/retail-execution-app/internal/platform/web"
)

var visitStates = []web.Option{
	{Value: domain.VisitOpen, Label: "In progress"}, {Value: domain.VisitDone, Label: "Finished"}, {Value: "below", Label: "Below the target"},
	{Value: "away", Label: "Not at the store"}, {Value: domain.VisitVoid, Label: "Void"},
}

func (s *server) visitList(c *web.Ctx) error {
	from, to, until := period(c)
	rows, err := s.svc.Visits(domain.VisitFilter{Q: c.Query("q"), State: c.Query("state"), From: from, Until: until})
	if err != nil {
		return err
	}
	d := listPage[domain.VisitRow]{Lists: map[string][]web.Option{"states": visitStates}, Export: exportLink(c, "/reports/answers.csv")}
	d.F = web.NewForm(map[string]string{"q": c.Query("q"), "state": c.Query("state"), "from": web.FormatDate(from), "to": web.FormatDate(to)})
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("visits", "Visits", d)
}

func (s *server) visitStart(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	place := domain.Place{Known: f.Get("lat") != "" && f.Get("lon") != ""}
	if place.Known {
		place.Lat = f.Float("lat", "Latitude", -90, 90, true)
		place.Lon = f.Float("lon", "Longitude", -180, 180, true)
		place.Accuracy = f.Float("accuracy", "Accuracy", 0, 1e7, false)
	}
	if err := formFault(f); err != nil {
		return err
	}
	visit, err := s.svc.Start(c.Actor(), id, place)
	if err != nil {
		return err
	}
	return c.Redirect(path("/visits/%d", visit), "ok", "Visit started.")
}

type visitPage struct {
	domain.VisitView
	Kinds  []string
	Writer bool // may change the answers
	Today  string
}

func (s *server) visitView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.VisitByID(id)
	if err != nil {
		return err
	}
	d := visitPage{VisitView: v, Kinds: domain.PhotoKinds, Today: web.FormatDate(domain.Today())}
	d.Writer = v.Status == domain.VisitOpen && v.Auditor == c.Actor() && c.User.Can(auth.Operator)
	if d.Writer {
		return c.Render("visit_sheet", v.Store.Name, d)
	}
	return c.Render("visit", v.Number()+" "+v.Store.Name, d)
}

// sheet reads the answers. The names of the fields end with the ID of the line.
func (s *server) sheet(c *web.Ctx, id int64, f *web.Form) (domain.Sheet, error) {
	in := domain.Sheet{Products: map[int64]domain.ProductAnswer{}, Totals: map[int64]int64{}, Displays: map[int64]domain.DisplayAnswer{}}
	v, err := s.svc.VisitByID(id)
	if err != nil {
		return in, err
	}
	name := func(field string, id int64) string { return field + "_" + strconv.FormatInt(id, 10) }
	states := []web.Option{{Value: domain.OnShelf}, {Value: domain.OutOfShelf}, {Value: domain.NotListed}}
	for _, p := range v.Products {
		in.Products[p.ID] = domain.ProductAnswer{
			State:   f.Choice(name("state", p.ID), p.Product.Label(), states, false),
			Facings: f.Int(name("facings", p.ID), p.Product.Label()+": facings", 0, 9999, false),
			Price:   domain.ToMoney(f.Float(name("price", p.ID), p.Product.Label()+": price", 0, 1_000_000, false)),
		}
	}
	for _, x := range v.Spaces {
		if field := name("total", x.ID); f.Get(field) != "" {
			in.Totals[x.ID] = f.Int(field, x.Category.Name+": all facings", 1, 99999, true)
		}
	}
	kinds := []web.Option{{Value: domain.DisplayGood}, {Value: domain.DisplayPartly}, {Value: domain.DisplayMissing}}
	for _, x := range v.Displays {
		in.Displays[x.ID] = domain.DisplayAnswer{
			State: f.Choice(name("display", x.ID), x.Name, kinds, false),
			Note:  f.Text(name("dnote", x.ID), x.Name+": note", 200, false),
		}
	}
	in.Note, in.PlaceNote = f.Text("note", "Note", 1000, false), f.Text("place_note", "Note about the place", 300, false)
	return in, formFault(f)
}

func (s *server) visitSave(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	in, err := s.sheet(c, id, c.Form())
	if err != nil {
		return err
	}
	if err := s.svc.SaveSheet(c.Actor(), id, in); err != nil {
		return err
	}
	return c.Redirect(path("/visits/%d", id), "ok", "Answers saved. The visit is still in progress.")
}

func (s *server) visitFinish(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	in, err := s.sheet(c, id, c.Form())
	if err != nil {
		return err
	}
	// Save first, so that nothing typed is lost when an answer is missing.
	if err := s.svc.SaveSheet(c.Actor(), id, in); err != nil {
		return err
	}
	found, solved, err := s.svc.Finish(c.Actor(), id, in)
	if err != nil {
		return err
	}
	return c.Redirect(path("/visits/%d", id), "ok", fmt.Sprintf("Visit finished. Problems found: %d. Solved since the last visit: %d.", found, solved))
}

func (s *server) visitVoid(c *web.Ctx) error {
	return with(c, at("/visits/%d"), "The visit is void and does not count.", func(f *web.Form) func(int64) error {
		note := f.Text("reason", "Reason", 300, true)
		return func(id int64) error { return s.svc.Void(c.Actor(), c.User.Can(auth.Supervisor), id, note) }
	})
}

func (s *server) visitPosition(c *web.Ctx) error {
	return with(c, at("/visits/%d"), "The store now has the position of this visit.", func(*web.Form) func(int64) error {
		return func(id int64) error { return s.svc.LocateFromVisit(c.Actor(), id) }
	})
}

// Issues

var issueStates = []web.Option{
	{Value: "live", Label: "Not solved"}, {Value: "late", Label: "Overdue"}, {Value: domain.IssueFixed, Label: "Fixed, not confirmed"},
	{Value: domain.IssueSolved, Label: "Solved"}, {Value: domain.IssueDropped, Label: "Dropped"},
}

var issueKinds = []string{domain.KindShelf, domain.KindPrice, domain.KindFacings, domain.KindDisplay, domain.KindOther}

func issueFilter(c *web.Ctx) domain.IssueFilter {
	return domain.IssueFilter{Q: c.Query("q"), State: c.Query("state"), Kind: c.Query("kind"), Owner: c.Query("owner")}
}

// people lists the users who can solve issues.
func (s *server) people() ([]web.Option, error) {
	users, err := s.app.Auth.Users()
	if err != nil {
		return nil, err
	}
	var out []web.Option
	for _, u := range users {
		if u.Active && u.Can(auth.Operator) {
			out = append(out, web.Option{Value: u.Username, Label: u.Name + " (" + u.Username + ")"})
		}
	}
	return out, nil
}

func (s *server) issueList(c *web.Ctx) error {
	rows, err := s.svc.Issues(issueFilter(c))
	if err != nil {
		return err
	}
	people, err := s.people()
	if err != nil {
		return err
	}
	d := listPage[domain.IssueRow]{Export: exportLink(c, "/issues/export.csv")}
	d.Lists = map[string][]web.Option{"states": issueStates, "kinds": options(issueKinds), "people": people}
	d.F = web.NewForm(map[string]string{"q": c.Query("q"), "state": c.Query("state"), "kind": c.Query("kind"), "owner": c.Query("owner")})
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("issues", "Problems", d)
}

func (s *server) issueExport(c *web.Ctx) error {
	rows, err := s.svc.Issues(issueFilter(c))
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, i := range rows {
		out = append(out, []string{i.Number(), i.Store.Code, i.Store.Name, i.Kind, i.Text, i.Status, i.Owner, web.FormatDate(i.Due), whole(int64(i.Seen)), stamp(i.CreatedAt), stamp(i.EndedAt), i.FixNote})
	}
	return c.CSV("problems.csv", []string{"number", "store_code", "store", "kind", "problem", "status", "owner", "due", "seen", "found_at", "ended_at", "note"}, out)
}

func (s *server) issueView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.IssueByID(id)
	if err != nil {
		return err
	}
	people, err := s.people()
	if err != nil {
		return err
	}
	d := struct {
		domain.IssueView
		People []web.Option
	}{v, people}
	return c.Render("issue", v.Number(), d)
}

func (s *server) issueReport(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	text, due := f.Text("text", "Problem", 300, true), f.Date("due", "Solve until", true)
	if err := formFault(f); err != nil {
		return err
	}
	n, err := s.svc.Report(c.Actor(), id, text, due)
	if err != nil {
		return err
	}
	if visit := f.ID("visit", "Visit", false); visit != 0 {
		return c.Redirect(path("/visits/%d", visit), "ok", "Problem reported.")
	}
	return c.Redirect(path("/issues/%d", n), "ok", "Problem reported.")
}

func (s *server) issueFix(c *web.Ctx) error {
	return with(c, at("/issues/%d"), "Thank you. The next visit will confirm it.", func(f *web.Form) func(int64) error {
		note := f.Text("note", "What was done", 300, true)
		return func(id int64) error { return s.svc.Fix(c.Actor(), id, note) }
	})
}

func (s *server) issueSolve(c *web.Ctx) error {
	return with(c, at("/issues/%d"), "Solved.", func(*web.Form) func(int64) error {
		return func(id int64) error { return s.svc.Solve(c.Actor(), id) }
	})
}

func (s *server) issueAssign(c *web.Ctx) error {
	people, err := s.people()
	if err != nil {
		return err
	}
	return with(c, at("/issues/%d"), "Assigned.", func(f *web.Form) func(int64) error {
		owner, due := f.Choice("owner", "Person", people, true), f.Date("due", "Solve until", true)
		return func(id int64) error { return s.svc.Assign(c.Actor(), id, owner, due) }
	})
}

func (s *server) issueDrop(c *web.Ctx) error {
	return with(c, at("/issues/%d"), "Dropped.", func(f *web.Form) func(int64) error {
		note := f.Text("note", "Reason", 300, true)
		return func(id int64) error { return s.svc.Drop(c.Actor(), id, note) }
	})
}
