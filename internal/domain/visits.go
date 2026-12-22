package domain

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"zenvosoft.com/retail-execution-app/internal/photos"
	"zenvosoft.com/retail-execution-app/internal/platform/audit"
	"zenvosoft.com/retail-execution-app/internal/platform/fault"
	"zenvosoft.com/retail-execution-app/internal/platform/store"
)

const maxPhotos = 40 // in one visit

// VisitRow is a visit with its store.
type VisitRow struct {
	Visit
	Store   Store
	Photos  int
	Suspect int // photos that look like an earlier one
}

func (s *Service) visitRows(tx *store.Tx, keep func(Visit) bool) ([]VisitRow, error) {
	photoCount, suspect := make(map[int64]int), make(map[int64]int)
	for _, p := range s.photos.List(tx, nil) {
		photoCount[p.VisitID]++
		if p.Suspect() {
			suspect[p.VisitID]++
		}
	}
	var out []VisitRow
	for _, v := range s.visits.List(tx, keep) {
		x, err := s.stores.Get(tx, v.StoreID)
		if err != nil {
			return nil, err
		}
		out = append(out, VisitRow{Visit: v, Store: x, Photos: photoCount[v.ID], Suspect: suspect[v.ID]})
	}
	slices.Reverse(out)
	return out, nil
}

// VisitFilter narrows the list of visits.
type VisitFilter struct {
	Q           string
	State       string // a status, "away" or "below"
	From, Until time.Time
}

// Visits lists visits, the latest first.
func (s *Service) Visits(f VisitFilter) ([]VisitRow, error) {
	var out []VisitRow
	err := s.db.View(func(tx *store.Tx) error {
		rows, err := s.visitRows(tx, func(v Visit) bool {
			if v.CreatedAt.Before(f.From) || !v.CreatedAt.Before(f.Until) {
				return false
			}
			switch f.State {
			case "":
				return true
			case "away":
				return v.Away && v.Status != VisitVoid
			case "below":
				return v.Status == VisitDone && !v.Good()
			}
			return v.Status == f.State
		})
		for _, r := range rows {
			if has(r.Number()+" "+r.Store.Label()+" "+r.Auditor, f.Q) {
				out = append(out, r)
			}
		}
		return err
	})
	return out, err
}

// CheckRow is a product line of a visit.
type CheckRow struct {
	Check
	Product  Product
	Category Category
	First    bool  // first line of its category
	Before   Check // answer of the last visit; ID 0 = none
}

// SpaceRow is a category count of a visit.
type SpaceRow struct {
	Space
	Category Category
}

// VisitView is everything on a visit's page.
type VisitView struct {
	VisitRow
	Format   Format
	Rules    Settings
	Products []CheckRow
	Spaces   []SpaceRow
	Displays []DisplayCheck
	Pictures []Photo
	Found    []IssueRow // found or seen again in this visit
	Waiting  []IssueRow // live issues of the store that no answer of the sheet decides
	Solved   []IssueRow // confirmed as solved by this visit
	Before   Visit      // last finished visit of the store
	Missing  []string   // what is needed before the visit can end
	Now      Score      // score of the answers so far
	History  []audit.Entry
}

func (s *Service) answers(tx *store.Tx, visitID int64) ([]Check, []Space, []DisplayCheck) {
	return s.checks.List(tx, func(c Check) bool { return c.VisitID == visitID }),
		s.spaces.List(tx, func(x Space) bool { return x.VisitID == visitID }),
		s.shown.List(tx, func(d DisplayCheck) bool { return d.VisitID == visitID })
}

// VisitByID returns a visit with all answers.
func (s *Service) VisitByID(id int64) (VisitView, error) {
	var v VisitView
	err := s.db.View(func(tx *store.Tx) error {
		if _, err := s.visits.Get(tx, id); err != nil {
			return err
		}
		rows, err := s.visitRows(tx, func(x Visit) bool { return x.ID == id })
		if err != nil {
			return err
		}
		v.VisitRow, v.Rules = rows[0], s.rules(tx)
		if v.Format, err = s.formats.Get(tx, v.Store.FormatID); err != nil {
			return err
		}
		for _, x := range s.visits.List(tx, func(x Visit) bool { return x.StoreID == v.StoreID && x.Status == VisitDone && x.ID < id }) {
			v.Before = x
		}
		before := make(map[int64]Check)
		if v.Before.ID != 0 {
			for _, c := range s.checks.List(tx, func(c Check) bool { return c.VisitID == v.Before.ID }) {
				before[c.ProductID] = c
			}
		}
		checks, spaces, shown := s.answers(tx, id)
		last := int64(0)
		for _, c := range checks {
			r := CheckRow{Check: c, Before: before[c.ProductID], First: c.CategoryID != last}
			if r.Product, err = s.products.Get(tx, c.ProductID); err != nil {
				return err
			}
			if r.Category, err = s.categories.Get(tx, c.CategoryID); err != nil {
				return err
			}
			last = c.CategoryID
			v.Products = append(v.Products, r)
		}
		for _, x := range spaces {
			c, err := s.categories.Get(tx, x.CategoryID)
			if err != nil {
				return err
			}
			v.Spaces = append(v.Spaces, SpaceRow{x, c})
		}
		v.Displays = shown
		v.Pictures = s.photos.List(tx, func(p Photo) bool { return p.VisitID == id })
		if v.Found, err = s.issueRows(tx, func(i Issue) bool { return i.VisitID == id || (i.LastID == id && i.EndVisit != id) }); err != nil {
			return err
		}
		if v.Solved, err = s.issueRows(tx, func(i Issue) bool { return i.EndVisit == id }); err != nil {
			return err
		}
		if v.Status == VisitOpen {
			v.Missing = s.missing(v.Visit, v.Rules, checks, spaces, shown, len(v.Pictures))
			v.Now = score(v.Rules, checks, spaces, shown)
			v.Waiting, err = s.issueRows(tx, func(i Issue) bool {
				return i.StoreID == v.StoreID && i.Live() && i.Kind == KindOther && i.VisitID != id
			})
		}
		v.History = s.audit.For(tx, "visit", id)
		return err
	})
	return v, err
}

// missing lists what still has to be done before a visit can end.
func (s *Service) missing(v Visit, x Settings, checks []Check, spaces []Space, shown []DisplayCheck, pictures int) []string {
	var out []string
	add := func(n int, text string) {
		if n > 0 {
			out = append(out, fmt.Sprintf(text, n))
		}
	}
	open, price, facings := 0, 0, 0
	for _, c := range checks {
		switch {
		case c.State == "":
			open++
		case c.State == OnShelf && c.Facings == 0:
			facings++
		}
		if c.State == OnShelf && c.Ranged() && c.Price == 0 {
			price++
		}
	}
	add(open, "%d products without an answer")
	add(facings, "%d products on the shelf without a count of facings")
	add(price, "%d products on the shelf without a price")
	n := 0
	for _, x := range spaces {
		switch {
		case !x.Counted:
			n++
		case x.Total < x.Own:
			out = append(out, fmt.Sprintf("a new count of all facings (%d is less than the %d of our own products)", x.Total, x.Own))
		}
	}
	add(n, "%d categories without a count of all facings")
	n = 0
	for _, d := range shown {
		if d.State == "" {
			n++
		}
	}
	add(n, "%d displays without an answer")
	if x.NeedPhoto && pictures == 0 {
		out = append(out, "a photo")
	}
	if v.Away && v.PlaceNote == "" {
		out = append(out, "a note why the phone is not at the store")
	}
	return out
}

// Start begins a visit. The list of the store's format, the prices and the
// displays of today are copied into it.
func (s *Service) Start(actor string, storeID int64, at Place) (int64, error) {
	v := Visit{StoreID: storeID, Auditor: actor, Status: VisitOpen, Place: at, Distance: -1}
	err := s.db.Update(func(tx *store.Tx) error {
		x, err := s.stores.Get(tx, storeID)
		if err != nil {
			return err
		}
		if !x.Active {
			return fault.Invalid("", "This store is not active.")
		}
		if busy, found := s.visits.First(tx, func(v Visit) bool {
			return v.Status == VisitOpen && (v.StoreID == storeID || v.Auditor == actor)
		}); found {
			if busy.Auditor == actor {
				return fault.Invalid("", "You are still in the visit %s. Finish it first.", busy.Number())
			}
			return fault.Invalid("", "%s is already in this store with visit %s.", busy.Auditor, busy.Number())
		}
		list, err := s.list(tx, x.FormatID, false)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return fault.Invalid("", "The format of this store has no products on its list yet.")
		}
		if at.Known && (at.Lat < -90 || at.Lat > 90 || at.Lon < -180 || at.Lon > 180) {
			return fault.Invalid("", "The phone sent a position that does not exist.")
		}
		rules := s.rules(tx)
		if x.Located {
			v.Away = true
			if at.Known {
				v.Distance = metres(x.Lat, x.Lon, at.Lat, at.Lon)
				// The phone may be anywhere within its accuracy, but a very
				// uncertain position must not excuse every distance.
				v.Away = v.Distance-min(at.Accuracy, float64(rules.Radius)) > float64(rules.Radius)
			}
		}
		if err := s.visits.Insert(tx, &v); err != nil {
			return err
		}
		done := make(map[int64]bool)
		for _, i := range list {
			c := Check{VisitID: v.ID, ProductID: i.ProductID, CategoryID: i.Category.ID, Must: i.Must, Least: i.Facings, PriceMin: i.Product.PriceMin, PriceMax: i.Product.PriceMax}
			if err := s.checks.Insert(tx, &c); err != nil {
				return err
			}
			if i.Category.Share > 0 && !done[i.Category.ID] {
				done[i.Category.ID] = true
				if err := s.spaces.Insert(tx, &Space{VisitID: v.ID, CategoryID: i.Category.ID, Agreed: i.Category.Share}); err != nil {
					return err
				}
			}
		}
		for _, d := range s.displays.List(tx, func(d Display) bool { return d.StoreID == storeID && d.Runs(Today()) }) {
			if err := s.shown.Insert(tx, &DisplayCheck{VisitID: v.ID, DisplayID: d.ID, Name: d.Name}); err != nil {
				return err
			}
		}
		where := "position unknown"
		if v.Distance >= 0 {
			where = fmt.Sprintf("%.0f m from the store", v.Distance)
		}
		return s.audit.Add(tx, actor, "started", "visit", v.ID, x.Label()+", "+where)
	})
	return v.ID, err
}

// openVisit returns a visit that the actor may still change.
func (s *Service) openVisit(tx *store.Tx, actor string, id int64) (Visit, error) {
	v, err := s.visits.Get(tx, id)
	switch {
	case err != nil:
		return v, err
	case v.Status != VisitOpen:
		return v, fault.Invalid("", "%s is not in progress any more.", v.Number())
	case v.Auditor != actor:
		return v, fault.Denied("Only the auditor of this visit can change it.")
	}
	return v, nil
}

// ProductAnswer is what the auditor saw of a product.
type ProductAnswer struct {
	State   string
	Facings int64
	Price   Money
}

// DisplayAnswer is what the auditor saw of a display.
type DisplayAnswer struct{ State, Note string }

// Sheet holds the answers of a visit by the ID of their line. A category that is
// not in Totals has not been counted.
type Sheet struct {
	Products  map[int64]ProductAnswer
	Totals    map[int64]int64
	Displays  map[int64]DisplayAnswer
	Note      string
	PlaceNote string
}

// SaveSheet stores the answers so far. Missing answers are allowed until the end.
func (s *Service) SaveSheet(actor string, id int64, in Sheet) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.openVisit(tx, actor, id)
		if err != nil {
			return err
		}
		return s.putSheet(tx, v, in)
	})
}

func (s *Service) putSheet(tx *store.Tx, v Visit, in Sheet) error {
	checks, spaces, shown := s.answers(tx, v.ID)
	own := make(map[int64]int64)
	for _, c := range checks {
		a := in.Products[c.ID]
		if a.State != OnShelf {
			a.Facings, a.Price = 0, 0
		}
		c.State, c.Facings, c.Price = a.State, a.Facings, a.Price
		own[c.CategoryID] += c.Facings
		if err := s.checks.Update(tx, &c); err != nil {
			return err
		}
	}
	for _, x := range spaces {
		x.Total, x.Counted = in.Totals[x.ID]
		x.Own = own[x.CategoryID]
		if err := s.spaces.Update(tx, &x); err != nil {
			return err
		}
	}
	for _, d := range shown {
		d.State, d.Note = in.Displays[d.ID].State, in.Displays[d.ID].Note
		if err := s.shown.Update(tx, &d); err != nil {
			return err
		}
	}
	v.Note, v.PlaceNote = in.Note, in.PlaceNote
	return s.visits.Update(tx, &v)
}

// Finish stores the last answers, works out the score, and updates the issues of
// the store: new ones are opened, known ones are seen again or confirmed as solved.
func (s *Service) Finish(actor string, id int64, in Sheet) (found, solved int, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		v, err := s.openVisit(tx, actor, id)
		if err != nil {
			return err
		}
		if err := s.putSheet(tx, v, in); err != nil {
			return err
		}
		if v, err = s.visits.Get(tx, id); err != nil {
			return err
		}
		rules := s.rules(tx)
		checks, spaces, shown := s.answers(tx, id)
		pictures := s.photos.Count(tx, func(p Photo) bool { return p.VisitID == id })
		if m := s.missing(v, rules, checks, spaces, shown, pictures); len(m) > 0 {
			return fault.Invalid("", "Still needed: %s.", strings.Join(m, ", "))
		}
		v.Score, v.Target = score(rules, checks, spaces, shown), rules.Target
		v.Status, v.EndedAt = VisitDone, time.Now().UTC()
		if err := s.visits.Update(tx, &v); err != nil {
			return err
		}
		judge := func(kind string, ref int64, wrong bool, text string) error {
			var n int
			var err error
			if wrong {
				n, err = 1, s.raise(tx, actor, v, kind, ref, text, rules)
				found += n
			} else {
				n, err = s.confirm(tx, actor, v, kind, ref)
				solved += n
			}
			return err
		}
		for _, c := range checks {
			p, err := s.products.Get(tx, c.ProductID)
			if err != nil {
				return err
			}
			text := p.Label() + " is out of stock on the shelf"
			if c.State == NotListed {
				text = p.Label() + " has no place in the store"
			}
			if c.Must || c.State == OnShelf {
				if err := judge(KindShelf, p.ID, c.State != OnShelf, text); err != nil {
					return err
				}
			}
			if c.State != OnShelf {
				continue // price and space cannot be judged
			}
			if c.Ranged() {
				if err := judge(KindPrice, p.ID, !c.PriceOK(), fmt.Sprintf("%s costs %s, agreed is %s to %s", p.Label(), c.Price, c.PriceMin, c.PriceMax)); err != nil {
					return err
				}
			}
			if err := judge(KindFacings, p.ID, c.Facings < c.Least, fmt.Sprintf("%s has %d facings, agreed are %d", p.Label(), c.Facings, c.Least)); err != nil {
				return err
			}
		}
		for _, d := range shown {
			text := d.Name + " is missing"
			if d.State == DisplayPartly {
				text = d.Name + " is not complete"
			}
			if d.Note != "" {
				text += ": " + d.Note
			}
			if err := judge(KindDisplay, d.DisplayID, d.State != DisplayGood, text); err != nil {
				return err
			}
		}
		return s.audit.Add(tx, actor, "finished", "visit", id, fmt.Sprintf("score %.1f%%, %d problems, %d solved", v.Score.Total, found, solved))
	})
	return found, solved, err
}

// Void takes a visit out of all results. The auditor may give up a visit in
// progress, only a manager may void a finished one. Its issues are taken back.
func (s *Service) Void(actor string, manager bool, id int64, note string) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.visits.Get(tx, id)
		if err != nil {
			return err
		}
		switch {
		case v.Status == VisitVoid:
			return fault.Invalid("", "%s is already void.", v.Number())
		case !manager && (v.Status == VisitDone || v.Auditor != actor):
			return fault.Denied("Only a manager can void this visit.")
		}
		for _, i := range s.issues.List(tx, func(i Issue) bool { return i.VisitID == id || i.LastID == id || i.EndVisit == id }) {
			switch {
			case i.EndVisit == id:
				i.Status, i.EndVisit, i.EndedAt, i.EndedBy = IssueOpen, 0, time.Time{}, ""
			case !i.Live():
				continue
			case i.VisitID == id && i.LastID == id && i.Kind != KindOther:
				i.Status, i.EndedAt, i.EndedBy, i.FixNote = IssueDropped, time.Now().UTC(), actor, "the visit was declared void"
			case i.LastID == id && i.Seen > 1:
				i.Seen--
			}
			if err := s.issues.Update(tx, &i); err != nil {
				return err
			}
		}
		v.Status, v.VoidedBy, v.VoidNote = VisitVoid, actor, note
		if err := s.visits.Update(tx, &v); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "voided", "visit", id, note)
	})
}

// AddPhoto stores a picture for a visit in progress and looks for an earlier
// photo that shows the same.
func (s *Service) AddPhoto(actor string, visitID int64, kind, note string, raw []byte) (same bool, err error) {
	info, err := photos.Inspect(raw)
	switch {
	case errors.Is(err, photos.ErrLarge):
		return false, fault.Invalid("photo", "The picture is too large. Use a lower resolution.")
	case err != nil:
		return false, fault.Invalid("photo", "This is not a JPEG or PNG picture.")
	}
	sha, err := s.files.Put(raw)
	if err != nil {
		return false, err
	}
	err = s.db.Update(func(tx *store.Tx) error {
		v, err := s.openVisit(tx, actor, visitID)
		if err != nil {
			return err
		}
		if n := s.photos.Count(tx, func(p Photo) bool { return p.VisitID == visitID }); n >= maxPhotos {
			return fault.Invalid("photo", "A visit can have %d photos.", maxPhotos)
		}
		p := Photo{VisitID: visitID, StoreID: v.StoreID, By: actor, Kind: kind, Note: note, SHA: sha, Type: info.Type, Width: info.Width, Height: info.Height, Look: info.Look, Plain: info.Plain}
		for _, old := range s.photos.List(tx, func(o Photo) bool {
			return o.SHA == sha || (!o.Plain && !p.Plain && photos.Alike(o.Look, p.Look))
		}) {
			if old.VisitID == visitID {
				if old.SHA == sha {
					return fault.Invalid("photo", "This photo is already in the visit.")
				}
				continue // two photos of the same shelf in one visit are normal
			}
			p.SameAs = old.ID
			break
		}
		same = p.SameAs != 0
		if err := s.photos.Insert(tx, &p); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "added photo", "visit", visitID, fmt.Sprintf("%s, photo %d", kind, p.ID))
	})
	return same, err
}

// RemovePhoto takes a photo out of a visit in progress.
func (s *Service) RemovePhoto(actor string, visitID, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.openVisit(tx, actor, visitID); err != nil {
			return err
		}
		p, err := s.photos.Get(tx, id)
		if err != nil {
			return err
		}
		if p.VisitID != visitID {
			return store.ErrNotFound
		}
		if err := s.photos.Delete(tx, id); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "removed photo", "visit", visitID, fmt.Sprintf("photo %d", id))
	})
}

// PhotoFile returns a photo with its content.
func (s *Service) PhotoFile(id int64) (Photo, []byte, error) {
	p, err := get(s, s.photos, id)
	if err != nil {
		return p, nil, err
	}
	raw, err := s.files.Read(p.SHA)
	return p, raw, err
}

// Pair is a photo that looks like an earlier one.
type Pair struct {
	Photo
	Visit      VisitRow
	Earlier    Photo
	EarlierRow VisitRow
	Exact      bool
}

func (s *Service) pairs(tx *store.Tx) ([]Pair, error) {
	rows, err := s.visitRows(tx, nil)
	if err != nil {
		return nil, err
	}
	at := make(map[int64]VisitRow)
	for _, r := range rows {
		at[r.ID] = r
	}
	var out []Pair
	for _, p := range s.photos.List(tx, Photo.Suspect) {
		if at[p.VisitID].Status == VisitVoid {
			continue
		}
		old, err := s.photos.Get(tx, p.SameAs)
		if errors.Is(err, store.ErrNotFound) {
			continue // the earlier photo was removed before its visit ended
		}
		if err != nil {
			return nil, err
		}
		out = append(out, Pair{Photo: p, Visit: at[p.VisitID], Earlier: old, EarlierRow: at[old.VisitID], Exact: p.SHA == old.SHA})
	}
	return out, nil
}

// Suspects lists photos that somebody has to look at.
func (s *Service) Suspects() ([]Pair, error) {
	var out []Pair
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		out, err = s.pairs(tx)
		return err
	})
	return out, err
}

// AcceptPhoto records that a photo is fine although it looks like another one.
func (s *Service) AcceptPhoto(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		p, err := s.photos.Get(tx, id)
		if err != nil {
			return err
		}
		if !p.Suspect() {
			return fault.Invalid("", "This photo does not wait for a decision.")
		}
		if p.By == actor {
			return fault.Invalid("", "You took this photo. Someone else has to look at it.")
		}
		p.Reviewed = actor
		if err := s.photos.Update(tx, &p); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "accepted photo", "visit", p.VisitID, fmt.Sprintf("photo %d", id))
	})
}
