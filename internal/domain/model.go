// Package domain holds the rules of store audits: what must be on the shelf, at
// which price and with which displays, how a visit is scored, and how a problem
// found in one visit is followed until a later visit shows that it is solved.
// It knows nothing about HTTP.
package domain

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/retail-execution-app/internal/photos"
	"zenvosoft.com/retail-execution-app/internal/platform/audit"
	"zenvosoft.com/retail-execution-app/internal/platform/store"
)

// Visit states.
const (
	VisitOpen = "open"
	VisitDone = "done"
	VisitVoid = "void"
)

// Answers for a product.
const (
	OnShelf    = "shelf"
	OutOfShelf = "out"     // the store lists it, but the place is empty
	NotListed  = "missing" // no place and no price label for it
)

// Answers for a display.
const (
	DisplayGood    = "good"
	DisplayPartly  = "partly"
	DisplayMissing = "missing"
)

// Issue states.
const (
	IssueOpen    = "open"
	IssueFixed   = "fixed"  // somebody says so, no visit has confirmed it
	IssueSolved  = "solved" // confirmed in a visit
	IssueDropped = "dropped"
)

// Issue kinds.
const (
	KindShelf   = "Not on the shelf"
	KindPrice   = "Price"
	KindFacings = "Too little space"
	KindDisplay = "Display"
	KindOther   = "Other"
)

// PhotoKinds are the things a photo can show.
var PhotoKinds = []string{"Shelf", "Price label", "Display", "Problem"}

// Money is an amount in hundredths of the currency.
type Money int64

// String prints the amount with two decimals.
func (m Money) String() string { return fmt.Sprintf("%d.%02d", int64(m)/100, int64(m)%100) }

// Float is the amount in whole currency units.
func (m Money) Float() float64 { return float64(m) / 100 }

// ToMoney rounds a typed amount to hundredths.
func ToMoney(v float64) Money { return Money(math.Round(v * 100)) }

// Settings are the rules of the company. There is one record.
type Settings struct {
	store.Meta
	WeightShelf   int64   `json:"weight_shelf"` // the four weights add up to 100
	WeightPrice   int64   `json:"weight_price"`
	WeightSpace   int64   `json:"weight_space"`
	WeightDisplay int64   `json:"weight_display"`
	Target        float64 `json:"target"` // a store with this score or more is good
	Radius        int64   `json:"radius"` // metres from the store that still count as there
	NeedPhoto     bool    `json:"need_photo"`
	DueDays       int64   `json:"due_days"`   // days to solve a problem
	EveryDays     int64   `json:"every_days"` // a store without a visit for longer is due
}

// Format is a type of store with its own list of products.
type Format struct {
	store.Meta
	Name string `json:"name"`
}

// Category is a shelf section, such as chocolate.
type Category struct {
	store.Meta
	Name  string  `json:"name"`
	Share float64 `json:"share"` // our agreed part of the facings in percent; 0 = not measured
}

// Product is one of our articles.
type Product struct {
	store.Meta
	Code       string `json:"code"`
	Name       string `json:"name"`
	CategoryID int64  `json:"category_id"`
	PriceMin   Money  `json:"price_min"` // shelf price range; both 0 = any price
	PriceMax   Money  `json:"price_max"`
	Active     bool   `json:"active"`
}

// Label is the code and name.
func (p Product) Label() string { return p.Code + " " + p.Name }

// Item puts a product on the list of a format.
type Item struct {
	store.Meta
	FormatID  int64 `json:"format_id"`
	ProductID int64 `json:"product_id"`
	Must      bool  `json:"must"`    // false = nice to have: counted, but never a problem when absent
	Facings   int64 `json:"facings"` // fewest facings
}

// Store is an outlet that is audited.
type Store struct {
	store.Meta
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	Address  string  `json:"address"`
	FormatID int64   `json:"format_id"`
	Located  bool    `json:"located"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Active   bool    `json:"active"`
}

// Label is the code and name.
func (s Store) Label() string { return s.Code + " " + s.Name }

// Display is a promised extra placement in a store.
type Display struct {
	store.Meta
	StoreID int64     `json:"store_id"`
	Name    string    `json:"name"`
	From    time.Time `json:"from"` // local dates, both included
	To      time.Time `json:"to"`
	Ended   bool      `json:"ended"`
}

// Runs tells whether the display must stand on a day.
func (d Display) Runs(on time.Time) bool { return !d.Ended && !on.Before(d.From) && !on.After(d.To) }

// Place is where a phone says it is.
type Place struct {
	Known    bool    `json:"known"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Accuracy float64 `json:"accuracy"` // metres
}

// Visit is one audit of one store.
type Visit struct {
	store.Meta
	StoreID   int64     `json:"store_id"`
	Auditor   string    `json:"auditor"`
	EndedAt   time.Time `json:"ended_at"`
	Status    string    `json:"status"`
	Place     Place     `json:"place"`
	Distance  float64   `json:"distance"` // metres from the store; -1 = unknown
	Away      bool      `json:"away"`     // too far away, or position unknown although the store has one
	PlaceNote string    `json:"place_note"`
	Note      string    `json:"note"`
	Score     Score     `json:"score"`
	Target    float64   `json:"target"` // of the day the visit ended
	VoidedBy  string    `json:"voided_by"`
	VoidNote  string    `json:"void_note"`
}

// Number is the printed number of the visit.
func (v Visit) Number() string { return fmt.Sprintf("V-%05d", v.ID) }

// StatusText names the state.
func (v Visit) StatusText() string {
	return map[string]string{VisitOpen: "In progress", VisitDone: "Finished", VisitVoid: "Void"}[v.Status]
}

// StatusKind is the colour of the state.
func (v Visit) StatusKind() string {
	return map[string]string{VisitOpen: "info", VisitDone: "good", VisitVoid: "muted"}[v.Status]
}

// Minutes is the time spent in the store.
func (v Visit) Minutes() float64 {
	if v.EndedAt.IsZero() {
		return 0
	}
	return math.Round(v.EndedAt.Sub(v.CreatedAt).Minutes())
}

// Good tells whether a finished visit reached the target.
func (v Visit) Good() bool { return v.Score.Total >= v.Target }

// Check is the answer for one product in one visit. Rules are copied, so that a
// later change of the list does not change old scores.
type Check struct {
	store.Meta
	VisitID    int64  `json:"visit_id"`
	ProductID  int64  `json:"product_id"`
	CategoryID int64  `json:"category_id"`
	Must       bool   `json:"must"`
	Least      int64  `json:"least"` // fewest facings
	PriceMin   Money  `json:"price_min"`
	PriceMax   Money  `json:"price_max"`
	State      string `json:"state"`
	Facings    int64  `json:"facings"`
	Price      Money  `json:"price"`
}

// Ranged tells whether the price is judged.
func (c Check) Ranged() bool { return c.PriceMax > 0 }

// PriceOK tells whether the shelf price is within the range.
func (c Check) PriceOK() bool { return c.Price >= c.PriceMin && c.Price <= c.PriceMax }

// Space is the count of all facings of a category in one visit.
type Space struct {
	store.Meta
	VisitID    int64   `json:"visit_id"`
	CategoryID int64   `json:"category_id"`
	Agreed     float64 `json:"agreed"` // percent
	Counted    bool    `json:"counted"`
	Total      int64   `json:"total"` // facings of all brands
	Own        int64   `json:"own"`   // facings of our products on the list, from the checks
}

// Share is our part of the facings in percent.
func (s Space) Share() float64 {
	if s.Total == 0 {
		return 0
	}
	return float64(s.Own) / float64(s.Total) * 100
}

// DisplayCheck is the answer for a promised display in one visit.
type DisplayCheck struct {
	store.Meta
	VisitID   int64  `json:"visit_id"`
	DisplayID int64  `json:"display_id"`
	Name      string `json:"name"`
	State     string `json:"state"`
	Note      string `json:"note"`
}

// Photo is a picture taken in a visit. The file itself lies in the data folder.
type Photo struct {
	store.Meta
	VisitID  int64  `json:"visit_id"`
	StoreID  int64  `json:"store_id"`
	By       string `json:"by"`
	Kind     string `json:"kind"`
	Note     string `json:"note"`
	SHA      string `json:"sha"`
	Type     string `json:"type"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Look     uint64 `json:"look"`
	Plain    bool   `json:"plain"`
	SameAs   int64  `json:"same_as"`  // an earlier photo that looks the same; 0 = none
	Reviewed string `json:"reviewed"` // who decided that it is fine
}

// Suspect tells whether somebody should look at the photo.
func (p Photo) Suspect() bool { return p.SameAs != 0 && p.Reviewed == "" }

// Issue is a problem in a store that has to be solved.
type Issue struct {
	store.Meta
	StoreID  int64     `json:"store_id"`
	VisitID  int64     `json:"visit_id"` // where it was found; 0 = reported without a visit
	LastID   int64     `json:"last_id"`  // last visit that saw it
	Kind     string    `json:"kind"`
	RefID    int64     `json:"ref_id"` // product or display
	Text     string    `json:"text"`
	Owner    string    `json:"owner"`
	Due      time.Time `json:"due"`
	Status   string    `json:"status"`
	Seen     int       `json:"seen"` // visits that found it
	FixNote  string    `json:"fix_note"`
	EndedAt  time.Time `json:"ended_at"`
	EndedBy  string    `json:"ended_by"`
	EndVisit int64     `json:"end_visit"` // the visit that confirmed the solution
}

// Number is the printed number of the issue.
func (i Issue) Number() string { return fmt.Sprintf("P-%05d", i.ID) }

// Live tells whether the issue still needs something.
func (i Issue) Live() bool { return i.Status == IssueOpen || i.Status == IssueFixed }

// Late tells whether an open issue is over its day.
func (i Issue) Late() bool { return i.Status == IssueOpen && i.Due.Before(Today()) }

// StatusText names the state.
func (i Issue) StatusText() string {
	if i.Late() {
		return "Overdue"
	}
	return map[string]string{IssueOpen: "Open", IssueFixed: "Fixed, not confirmed", IssueSolved: "Solved", IssueDropped: "Dropped"}[i.Status]
}

// StatusKind is the colour of the state.
func (i Issue) StatusKind() string {
	if i.Late() {
		return "bad"
	}
	return map[string]string{IssueOpen: "warn", IssueFixed: "info", IssueSolved: "good", IssueDropped: "muted"}[i.Status]
}

// Service runs all changes and queries.
type Service struct {
	db         *store.DB
	audit      *audit.Log
	files      *photos.Store
	settings   *store.Table[Settings, *Settings]
	formats    *store.Table[Format, *Format]
	categories *store.Table[Category, *Category]
	products   *store.Table[Product, *Product]
	items      *store.Table[Item, *Item]
	stores     *store.Table[Store, *Store]
	displays   *store.Table[Display, *Display]
	visits     *store.Table[Visit, *Visit]
	checks     *store.Table[Check, *Check]
	spaces     *store.Table[Space, *Space]
	shown      *store.Table[DisplayCheck, *DisplayCheck]
	photos     *store.Table[Photo, *Photo]
	issues     *store.Table[Issue, *Issue]
}

// New registers the tables. Call it before the store is loaded.
func New(db *store.DB, log *audit.Log, files *photos.Store) *Service {
	return &Service{
		db: db, audit: log, files: files,
		settings:   store.NewTable[Settings](db, "settings"),
		formats:    store.NewTable[Format](db, "formats"),
		categories: store.NewTable[Category](db, "categories"),
		products:   store.NewTable[Product](db, "products"),
		items:      store.NewTable[Item](db, "items"),
		stores:     store.NewTable[Store](db, "stores"),
		displays:   store.NewTable[Display](db, "displays"),
		visits:     store.NewTable[Visit](db, "visits"),
		checks:     store.NewTable[Check](db, "checks"),
		spaces:     store.NewTable[Space](db, "spaces"),
		shown:      store.NewTable[DisplayCheck](db, "display_checks"),
		photos:     store.NewTable[Photo](db, "photos"),
		issues:     store.NewTable[Issue](db, "issues"),
	}
}

// Today is the start of the local day.
func Today() time.Time { return dayOf(time.Now()) }

func dayOf(t time.Time) time.Time {
	t = t.Local()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
}

func day(t time.Time) string { return t.Format("2 Jan 2006") }

func code(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

func has(text, q string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(strings.TrimSpace(q)))
}

func byLabel[T any](list []T, label func(T) string) []T {
	sort.SliceStable(list, func(a, b int) bool { return strings.ToLower(label(list[a])) < strings.ToLower(label(list[b])) })
	return list
}

// metres is the distance between two points on the earth (haversine formula).
func metres(lat1, lon1, lat2, lon2 float64) float64 {
	rad := math.Pi / 180
	a := math.Pow(math.Sin((lat2-lat1)*rad/2), 2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Pow(math.Sin((lon2-lon1)*rad/2), 2)
	return 2 * 6_371_000 * math.Asin(math.Min(1, math.Sqrt(a)))
}
