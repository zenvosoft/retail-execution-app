package domain

import (
	"fmt"
	"time"

	"zenvosoft.com/retail-execution-app/internal/platform/audit"
	"zenvosoft.com/retail-execution-app/internal/platform/fault"
	"zenvosoft.com/retail-execution-app/internal/platform/store"
)

func (s *Service) rules(tx *store.Tx) Settings {
	x, found := s.settings.First(tx, func(Settings) bool { return true })
	if !found {
		x = Settings{WeightShelf: 40, WeightPrice: 20, WeightSpace: 20, WeightDisplay: 20, Target: 80, Radius: 200, NeedPhoto: true, DueDays: 7, EveryDays: 30}
	}
	return x
}

// Rules returns the settings.
func (s *Service) Rules() (Settings, error) {
	var x Settings
	err := s.db.View(func(tx *store.Tx) error {
		x = s.rules(tx)
		return nil
	})
	return x, err
}

// SaveRules stores the settings.
func (s *Service) SaveRules(actor string, in Settings) error {
	if sum := in.WeightShelf + in.WeightPrice + in.WeightSpace + in.WeightDisplay; sum != 100 {
		return fault.Invalid("weight_shelf", "The four weights add up to %d. They must add up to 100.", sum)
	}
	return s.db.Update(func(tx *store.Tx) error {
		in.Meta = s.rules(tx).Meta
		err := save(tx, s.settings, in.ID, &in)
		if err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "changed", "settings", in.ID, fmt.Sprintf("weights %d/%d/%d/%d, target %g%%, radius %d m, photo needed %t, %d days to solve, visit every %d days",
			in.WeightShelf, in.WeightPrice, in.WeightSpace, in.WeightDisplay, in.Target, in.Radius, in.NeedPhoto, in.DueDays, in.EveryDays))
	})
}

// save inserts a record (id 0) or replaces it.
func save[T any, P store.Row[T]](tx *store.Tx, table *store.Table[T, P], id int64, v P) error {
	if id == 0 {
		return table.Insert(tx, v)
	}
	return table.Update(tx, v)
}

func verb(id int64) string {
	if id == 0 {
		return "created"
	}
	return "updated"
}

// get reads one record in its own transaction.
func get[T any, P store.Row[T]](s *Service, table *store.Table[T, P], id int64) (T, error) {
	var x T
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		x, err = table.Get(tx, id)
		return err
	})
	return x, err
}

// Categories lists the shelf sections by name.
func (s *Service) Categories() ([]Category, error) {
	var out []Category
	err := s.db.View(func(tx *store.Tx) error {
		out = byLabel(s.categories.List(tx, nil), func(c Category) string { return c.Name })
		return nil
	})
	return out, err
}

// CategoryByID returns one category.
func (s *Service) CategoryByID(id int64) (Category, error) { return get(s, s.categories, id) }

// SaveCategory adds a category (id 0) or changes one.
func (s *Service) SaveCategory(actor string, id int64, in Category) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.categories.First(tx, func(c Category) bool { return code(c.Name) == code(in.Name) && c.ID != id }); dup {
			return fault.Invalid("name", "There is already a category with this name.")
		}
		if id != 0 {
			old, err := s.categories.Get(tx, id)
			if err != nil {
				return err
			}
			in.Meta = old.Meta
		}
		if err := save(tx, s.categories, id, &in); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, verb(id), "category", in.ID, fmt.Sprintf("%s, agreed share %g%%", in.Name, in.Share))
	})
}

// ProductRow is a product with its category.
type ProductRow struct {
	Product
	Category Category
}

// Products lists products by code.
func (s *Service) Products(q string, activeOnly bool) ([]ProductRow, error) {
	var out []ProductRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, p := range s.products.List(tx, func(p Product) bool { return p.Active || !activeOnly }) {
			c, err := s.categories.Get(tx, p.CategoryID)
			if err != nil {
				return err
			}
			if has(p.Label()+" "+c.Name, q) {
				out = append(out, ProductRow{p, c})
			}
		}
		return nil
	})
	return byLabel(out, func(p ProductRow) string { return p.Code }), err
}

// ProductByID returns one product.
func (s *Service) ProductByID(id int64) (Product, error) { return get(s, s.products, id) }

// SaveProduct adds a product (id 0) or changes one. Visits that exist keep the
// price range they were judged with.
func (s *Service) SaveProduct(actor string, id int64, in Product) error {
	in.Code = code(in.Code)
	if in.PriceMax < in.PriceMin {
		return fault.Invalid("price_max", "The highest price is below the lowest price.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.products.First(tx, func(p Product) bool { return p.Code == in.Code && p.ID != id }); dup {
			return fault.Invalid("code", "Product code %s is already used.", in.Code)
		}
		if _, err := s.categories.Get(tx, in.CategoryID); err != nil {
			return err
		}
		if id != 0 {
			old, err := s.products.Get(tx, id)
			if err != nil {
				return err
			}
			in.Meta = old.Meta
		}
		if err := save(tx, s.products, id, &in); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, verb(id), "product", in.ID, fmt.Sprintf("%s, price %s to %s, active %t", in.Label(), in.PriceMin, in.PriceMax, in.Active))
	})
}

// ItemRow is a line of a format's list.
type ItemRow struct {
	Item
	Product  Product
	Category Category
}

// FormatView is a format with its list.
type FormatView struct {
	Format
	Items   []ItemRow
	Stores  int
	History []audit.Entry
}

// list returns the products of a format by category and code. Products that are
// not active are left out unless all is set.
func (s *Service) list(tx *store.Tx, formatID int64, all bool) ([]ItemRow, error) {
	var out []ItemRow
	for _, i := range s.items.List(tx, func(i Item) bool { return i.FormatID == formatID }) {
		p, err := s.products.Get(tx, i.ProductID)
		if err != nil {
			return nil, err
		}
		c, err := s.categories.Get(tx, p.CategoryID)
		if err != nil {
			return nil, err
		}
		if p.Active || all {
			out = append(out, ItemRow{i, p, c})
		}
	}
	return byLabel(out, func(r ItemRow) string { return r.Category.Name + "\x00" + r.Product.Code }), nil
}

// Formats lists the store formats by name.
func (s *Service) Formats() ([]FormatView, error) {
	var out []FormatView
	err := s.db.View(func(tx *store.Tx) error {
		for _, f := range s.formats.List(tx, nil) {
			v := FormatView{Format: f, Stores: s.stores.Count(tx, func(x Store) bool { return x.FormatID == f.ID && x.Active })}
			var err error
			if v.Items, err = s.list(tx, f.ID, false); err != nil {
				return err
			}
			out = append(out, v)
		}
		return nil
	})
	return byLabel(out, func(f FormatView) string { return f.Name }), err
}

// FormatByID returns a format with its list.
func (s *Service) FormatByID(id int64) (FormatView, error) {
	var v FormatView
	err := s.db.View(func(tx *store.Tx) error {
		var err error
		if v.Format, err = s.formats.Get(tx, id); err != nil {
			return err
		}
		v.Stores = s.stores.Count(tx, func(x Store) bool { return x.FormatID == id && x.Active })
		v.History = s.audit.For(tx, "format", id)
		v.Items, err = s.list(tx, id, true)
		return err
	})
	return v, err
}

// SaveFormat adds a format (id 0) or renames one.
func (s *Service) SaveFormat(actor string, id int64, in Format) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.formats.First(tx, func(f Format) bool { return code(f.Name) == code(in.Name) && f.ID != id }); dup {
			return fault.Invalid("name", "There is already a format with this name.")
		}
		if id != 0 {
			old, err := s.formats.Get(tx, id)
			if err != nil {
				return err
			}
			in.Meta = old.Meta
		}
		if err := save(tx, s.formats, id, &in); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, verb(id), "format", in.ID, in.Name)
	})
	return in.ID, err
}

// SetItem puts a product on the list of a format or changes its line.
func (s *Service) SetItem(actor string, in Item) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.formats.Get(tx, in.FormatID); err != nil {
			return err
		}
		p, err := s.products.Get(tx, in.ProductID)
		if err != nil {
			return err
		}
		if !p.Active {
			return fault.Invalid("", "%s is not active.", p.Label())
		}
		old, _ := s.items.First(tx, func(i Item) bool { return i.FormatID == in.FormatID && i.ProductID == in.ProductID })
		in.Meta = old.Meta
		if err := save(tx, s.items, old.ID, &in); err != nil {
			return err
		}
		what := "nice to have"
		if in.Must {
			what = "must have"
		}
		return s.audit.Add(tx, actor, "set product", "format", in.FormatID, fmt.Sprintf("%s, %s, at least %d facings", p.Label(), what, in.Facings))
	})
}

// RemoveItem takes a product off the list. Old visits keep their answers.
func (s *Service) RemoveItem(actor string, formatID, itemID int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		i, err := s.items.Get(tx, itemID)
		if err != nil {
			return err
		}
		if i.FormatID != formatID {
			return store.ErrNotFound
		}
		p, err := s.products.Get(tx, i.ProductID)
		if err != nil {
			return err
		}
		if err := s.items.Delete(tx, itemID); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "removed product", "format", formatID, p.Label())
	})
}

// StoreRow is a store with its last result.
type StoreRow struct {
	Store
	Format Format
	Last   Visit // last finished visit; ID 0 = never visited
	Issues int   // issues that are not solved
}

// Days is the time since the last visit in days.
func (r StoreRow) Days() int {
	return int((Today().Sub(dayOf(r.Last.CreatedAt)).Hours() + 12) / 24)
}

func (s *Service) storeRows(tx *store.Tx, keep func(Store) bool) ([]StoreRow, error) {
	last := make(map[int64]Visit)
	for _, v := range s.visits.List(tx, func(v Visit) bool { return v.Status == VisitDone }) {
		last[v.StoreID] = v
	}
	live := make(map[int64]int)
	for _, i := range s.issues.List(tx, Issue.Live) {
		live[i.StoreID]++
	}
	var out []StoreRow
	for _, x := range s.stores.List(tx, keep) {
		f, err := s.formats.Get(tx, x.FormatID)
		if err != nil {
			return nil, err
		}
		out = append(out, StoreRow{Store: x, Format: f, Last: last[x.ID], Issues: live[x.ID]})
	}
	return byLabel(out, func(r StoreRow) string { return r.Code }), nil
}

// StoreFilter narrows the list of stores.
type StoreFilter struct {
	Q      string
	Format int64
	Due    bool // without a visit for longer than the settings allow
}

func (r StoreRow) due(every int64) bool {
	return r.Active && (r.Last.ID == 0 || int64(r.Days()) > every)
}

// Stores lists stores by code.
func (s *Service) Stores(f StoreFilter) ([]StoreRow, error) {
	var out []StoreRow
	err := s.db.View(func(tx *store.Tx) error {
		rows, err := s.storeRows(tx, func(x Store) bool {
			return has(x.Label()+" "+x.Address, f.Q) && (f.Format == 0 || x.FormatID == f.Format)
		})
		every := s.rules(tx).EveryDays
		for _, r := range rows {
			if !f.Due || r.due(every) {
				out = append(out, r)
			}
		}
		return err
	})
	return out, err
}

// StoreView is everything on a store's page.
type StoreView struct {
	StoreRow
	Displays []Display
	Visits   []VisitRow // the latest first
	Problems []IssueRow
	Open     Visit // visit in progress; ID 0 = none
	History  []audit.Entry
}

// StoreByID returns a store with its visits, displays and issues.
func (s *Service) StoreByID(id int64) (StoreView, error) {
	var v StoreView
	err := s.db.View(func(tx *store.Tx) error {
		if _, err := s.stores.Get(tx, id); err != nil {
			return err
		}
		rows, err := s.storeRows(tx, func(x Store) bool { return x.ID == id })
		if err != nil {
			return err
		}
		v.StoreRow = rows[0]
		v.Open, _ = s.visits.First(tx, func(x Visit) bool { return x.StoreID == id && x.Status == VisitOpen })
		v.Displays = s.displays.List(tx, func(d Display) bool { return d.StoreID == id })
		if v.Visits, err = s.visitRows(tx, func(x Visit) bool { return x.StoreID == id }); err != nil {
			return err
		}
		if len(v.Visits) > 20 {
			v.Visits = v.Visits[:20]
		}
		v.Problems, err = s.issueRows(tx, func(i Issue) bool { return i.StoreID == id && i.Live() })
		v.History = s.audit.For(tx, "store", id)
		return err
	})
	return v, err
}

func (s *Service) checkStore(tx *store.Tx, id int64, in *Store) error {
	in.Code = code(in.Code)
	if _, dup := s.stores.First(tx, func(x Store) bool { return x.Code == in.Code && x.ID != id }); dup {
		return fault.Invalid("code", "Store code %s is already used.", in.Code)
	}
	if _, err := s.formats.Get(tx, in.FormatID); err != nil {
		return err
	}
	if in.Located && (in.Lat < -90 || in.Lat > 90 || in.Lon < -180 || in.Lon > 180) {
		return fault.Invalid("lat", "This is not a position on the earth.")
	}
	return nil
}

func (s *Service) putStore(tx *store.Tx, actor string, id int64, in *Store) error {
	if err := s.checkStore(tx, id, in); err != nil {
		return err
	}
	if id != 0 {
		old, err := s.stores.Get(tx, id)
		if err != nil {
			return err
		}
		if v, busy := s.visits.First(tx, func(v Visit) bool { return v.StoreID == id && v.Status == VisitOpen }); busy && (!in.Active || in.FormatID != old.FormatID) {
			return fault.Invalid("", "Finish or void the visit %s in this store first.", v.Number())
		}
		in.Meta = old.Meta
	}
	if err := save(tx, s.stores, id, in); err != nil {
		return err
	}
	at := "no position"
	if in.Located {
		at = fmt.Sprintf("%.5f, %.5f", in.Lat, in.Lon)
	}
	return s.audit.Add(tx, actor, verb(id), "store", in.ID, fmt.Sprintf("%s, %s, active %t", in.Label(), at, in.Active))
}

// SaveStore adds a store (id 0) or changes one.
func (s *Service) SaveStore(actor string, id int64, in Store) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error { return s.putStore(tx, actor, id, &in) })
	return in.ID, err
}

// LocateFromVisit gives the store the position the phone had in a visit.
func (s *Service) LocateFromVisit(actor string, visitID int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		v, err := s.visits.Get(tx, visitID)
		if err != nil {
			return err
		}
		if !v.Place.Known {
			return fault.Invalid("", "The phone did not give a position in this visit.")
		}
		x, err := s.stores.Get(tx, v.StoreID)
		if err != nil {
			return err
		}
		x.Located, x.Lat, x.Lon = true, v.Place.Lat, v.Place.Lon
		if err := s.stores.Update(tx, &x); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "set position", "store", x.ID, fmt.Sprintf("%.5f, %.5f from %s", x.Lat, x.Lon, v.Number()))
	})
}

// AddDisplay promises a display in a store.
func (s *Service) AddDisplay(actor string, in Display) error {
	if in.To.Before(in.From) {
		return fault.Invalid("to", "The last day is before the first day.")
	}
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.stores.Get(tx, in.StoreID); err != nil {
			return err
		}
		in.Ended = false
		if err := s.displays.Insert(tx, &in); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "added display", "store", in.StoreID, fmt.Sprintf("%s, %s to %s", in.Name, day(in.From), day(in.To)))
	})
}

// EndDisplay stops asking for a display. Its open issues are dropped.
func (s *Service) EndDisplay(actor string, storeID, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		d, err := s.displays.Get(tx, id)
		if err != nil {
			return err
		}
		if d.StoreID != storeID {
			return store.ErrNotFound
		}
		if d.Ended {
			return fault.Invalid("", "This display has already ended.")
		}
		d.Ended = true
		if err := s.displays.Update(tx, &d); err != nil {
			return err
		}
		for _, i := range s.issues.List(tx, func(i Issue) bool { return i.Live() && i.Kind == KindDisplay && i.RefID == id }) {
			i.Status, i.EndedAt, i.EndedBy, i.FixNote = IssueDropped, time.Now().UTC(), actor, "the display was ended"
			if err := s.issues.Update(tx, &i); err != nil {
				return err
			}
		}
		return s.audit.Add(tx, actor, "ended display", "store", d.StoreID, d.Name)
	})
}
