package domain

import (
	"sort"
	"time"

	"zenvosoft.com/retail-execution-app/internal/platform/store"
)

// Ways to group the scores.
const (
	ByFormat  = "format"
	ByStore   = "store"
	ByAuditor = "auditor"
	ByMonth   = "month"
)

// mean adds up values and gives their average.
type mean struct {
	sum float64
	n   int
}

func (m *mean) add(p Part) {
	if p.Used {
		m.sum += p.Value
		m.n++
	}
}

func (m mean) part() Part {
	if m.n == 0 {
		return Part{}
	}
	return Part{Used: true, Value: m.sum / float64(m.n)}
}

// ScoreRow is a group of finished visits. Each part is the average of the visits
// in which it was judged.
type ScoreRow struct {
	Name   string
	Visits int
	Good   int // visits that reached the target
	Stores int

	order                               string
	shelf, price, space, display, total mean
	seen                                map[int64]bool
}

// Shelf is the average availability.
func (r ScoreRow) Shelf() Part { return r.shelf.part() }

// Price is the average of prices in the range.
func (r ScoreRow) Price() Part { return r.price.part() }

// Space is the average of shelf space against the agreement.
func (r ScoreRow) Space() Part { return r.space.part() }

// Display is the average of displays in place.
func (r ScoreRow) Display() Part { return r.display.part() }

// Total is the average score.
func (r ScoreRow) Total() float64 { return r.total.part().Value }

// GoodRate is good visits / visits x 100.
func (r ScoreRow) GoodRate() float64 {
	if r.Visits == 0 {
		return 0
	}
	return float64(r.Good) / float64(r.Visits) * 100
}

func (r *ScoreRow) add(v Visit) {
	r.Visits++
	if v.Good() {
		r.Good++
	}
	if r.seen == nil {
		r.seen = make(map[int64]bool)
	}
	r.seen[v.StoreID] = true
	r.Stores = len(r.seen)
	r.shelf.add(v.Score.Shelf)
	r.price.add(v.Score.Price)
	r.space.add(v.Score.Space)
	r.display.add(v.Score.Display)
	r.total.add(Part{Used: true, Value: v.Score.Total})
}

func finished(from, until time.Time) func(Visit) bool {
	return func(v Visit) bool {
		return v.Status == VisitDone && !v.CreatedAt.Before(from) && v.CreatedAt.Before(until)
	}
}

// Scores groups finished visits, the lowest score first; months stay in order.
func (s *Service) Scores(by string, from, until time.Time) (rows []ScoreRow, total ScoreRow, err error) {
	total.Name = "All visits"
	at := make(map[string]int)
	err = s.db.View(func(tx *store.Tx) error {
		for _, v := range s.visits.List(tx, finished(from, until)) {
			x, err := s.stores.Get(tx, v.StoreID)
			if err != nil {
				return err
			}
			f, err := s.formats.Get(tx, x.FormatID)
			if err != nil {
				return err
			}
			name, order := f.Name, ""
			switch by {
			case ByStore:
				name = x.Label()
			case ByAuditor:
				name = v.Auditor
			case ByMonth:
				name, order = v.CreatedAt.Local().Format("Jan 2006"), v.CreatedAt.Local().Format("2006-01")
			}
			i, known := at[name]
			if !known {
				i = len(rows)
				at[name] = i
				rows = append(rows, ScoreRow{Name: name, order: order})
			}
			rows[i].add(v)
			total.add(v)
		}
		return nil
	})
	sort.SliceStable(rows, func(a, b int) bool {
		if by == ByMonth {
			return rows[a].order < rows[b].order
		}
		return rows[a].Total() < rows[b].Total()
	})
	return rows, total, err
}

// ShelfRow is what visits saw of one product.
type ShelfRow struct {
	Product Product
	Checked int // visits with the product on the list
	Have    int
	Out     int
	Missing int
	Wrong   int // prices outside the range
	Priced  int
	Low     Money
	High    Money

	prices  int64
	facings int64
}

// Rate is on the shelf / checked x 100.
func (r ShelfRow) Rate() float64 {
	if r.Checked == 0 {
		return 0
	}
	return float64(r.Have) / float64(r.Checked) * 100
}

// Average is the average shelf price.
func (r ShelfRow) Average() Money {
	if r.Priced == 0 {
		return 0
	}
	return Money((r.prices + int64(r.Priced)/2) / int64(r.Priced))
}

// Facings is the average number of facings where the product is on the shelf.
func (r ShelfRow) Facings() float64 {
	if r.Have == 0 {
		return 0
	}
	return float64(r.facings) / float64(r.Have)
}

// Shelf adds up the answers for each product, the lowest availability first. With
// latest, only the last visit of each store in the period counts.
func (s *Service) Shelf(from, until time.Time, latest bool) ([]ShelfRow, error) {
	var out []ShelfRow
	err := s.db.View(func(tx *store.Tx) error {
		use, last := make(map[int64]bool), make(map[int64]int64)
		for _, v := range s.visits.List(tx, finished(from, until)) {
			if latest {
				delete(use, last[v.StoreID])
				last[v.StoreID] = v.ID
			}
			use[v.ID] = true
		}
		at := make(map[int64]int)
		for _, c := range s.checks.List(tx, func(c Check) bool { return use[c.VisitID] }) {
			i, known := at[c.ProductID]
			if !known {
				p, err := s.products.Get(tx, c.ProductID)
				if err != nil {
					return err
				}
				i = len(out)
				at[c.ProductID] = i
				out = append(out, ShelfRow{Product: p})
			}
			r := &out[i]
			r.Checked++
			switch c.State {
			case OnShelf:
				r.Have++
				r.facings += c.Facings
			case OutOfShelf:
				r.Out++
			case NotListed:
				r.Missing++
			}
			if c.State == OnShelf && c.Price > 0 {
				if r.Priced == 0 || c.Price < r.Low {
					r.Low = c.Price
				}
				r.High = max(r.High, c.Price)
				r.Priced++
				r.prices += int64(c.Price)
				if c.Ranged() && !c.PriceOK() {
					r.Wrong++
				}
			}
		}
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Rate() != out[b].Rate() {
			return out[a].Rate() < out[b].Rate()
		}
		return out[a].Product.Code < out[b].Product.Code
	})
	return out, err
}

// Answer is one product line of a finished visit, for the export.
type Answer struct {
	Visit   Visit
	Store   Store
	Product Product
	Check   Check
}

// Answers lists every product line of the finished visits.
func (s *Service) Answers(from, until time.Time) ([]Answer, error) {
	var out []Answer
	err := s.db.View(func(tx *store.Tx) error {
		visits := make(map[int64]Visit)
		for _, v := range s.visits.List(tx, finished(from, until)) {
			visits[v.ID] = v
		}
		for _, c := range s.checks.List(tx, func(c Check) bool { return visits[c.VisitID].ID != 0 }) {
			x, err := s.stores.Get(tx, visits[c.VisitID].StoreID)
			if err != nil {
				return err
			}
			p, err := s.products.Get(tx, c.ProductID)
			if err != nil {
				return err
			}
			out = append(out, Answer{visits[c.VisitID], x, p, c})
		}
		return nil
	})
	return out, err
}

// Dashboard is the first page.
type Dashboard struct {
	Rules    Settings
	Empty    bool
	Mine     VisitRow // my visit in progress; ID 0 = none
	Going    []VisitRow
	Month    ScoreRow // last 30 days
	Before   ScoreRow // the 30 days before
	Issues   []IssueRow
	Live     int
	Late     int
	Fixed    int
	Suspects int
	Away     int // finished visits of the last 30 days away from the store
	Stores   int
	Due      []StoreRow
	DueCount int
	Gaps     []ShelfRow // products that are missing most often
}

const dashboardLines = 8

// Overview collects the dashboard for a user.
func (s *Service) Overview(actor string) (Dashboard, error) {
	var d Dashboard
	from, until := Today().AddDate(0, 0, -29), Today().AddDate(0, 0, 1)
	err := s.db.View(func(tx *store.Tx) error {
		d.Rules = s.rules(tx)
		var err error
		if d.Going, err = s.visitRows(tx, func(v Visit) bool { return v.Status == VisitOpen }); err != nil {
			return err
		}
		for _, v := range d.Going {
			if v.Auditor == actor {
				d.Mine = v
			}
		}
		for _, v := range s.visits.List(tx, finished(from.AddDate(0, 0, -30), until)) {
			if v.CreatedAt.Before(from) {
				d.Before.add(v)
				continue
			}
			d.Month.add(v)
			if v.Away {
				d.Away++
			}
		}
		if d.Issues, err = s.issueRows(tx, Issue.Live); err != nil {
			return err
		}
		d.Live = len(d.Issues)
		for _, i := range d.Issues {
			if i.Late() {
				d.Late++
			}
			if i.Status == IssueFixed {
				d.Fixed++
			}
		}
		d.Issues = d.Issues[:min(len(d.Issues), dashboardLines)]
		pairs, err := s.pairs(tx)
		if err != nil {
			return err
		}
		d.Suspects = len(pairs)
		stores, err := s.storeRows(tx, func(x Store) bool { return x.Active })
		if err != nil {
			return err
		}
		d.Stores, d.Empty = len(stores), len(stores) == 0
		for _, r := range stores {
			if r.due(d.Rules.EveryDays) {
				d.Due = append(d.Due, r)
			}
		}
		// Never visited first, then the longest without a visit.
		sort.SliceStable(d.Due, func(a, b int) bool { return d.Due[a].Last.CreatedAt.Before(d.Due[b].Last.CreatedAt) })
		d.DueCount = len(d.Due)
		d.Due = d.Due[:min(len(d.Due), dashboardLines)]
		return nil
	})
	if err != nil {
		return d, err
	}
	rows, err := s.Shelf(from, until, true)
	for _, r := range rows {
		if r.Have < r.Checked && len(d.Gaps) < 5 {
			d.Gaps = append(d.Gaps, r)
		}
	}
	return d, err
}
