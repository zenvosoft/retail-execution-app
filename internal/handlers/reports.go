package handlers

import (
	"net/http"
	"strconv"
	"time"

	"zenvosoft.com/retail-execution-app/internal/domain"
	"zenvosoft.com/retail-execution-app/internal/platform/web"
)

var scoreGroups = []web.Option{
	{Value: domain.ByFormat, Label: "Format"}, {Value: domain.ByStore, Label: "Store"}, {Value: domain.ByAuditor, Label: "Auditor"}, {Value: domain.ByMonth, Label: "Month"},
}

func scoreGroup(c *web.Ctx) web.Option {
	for _, g := range scoreGroups {
		if g.Value == c.Query("by") {
			return g
		}
	}
	return scoreGroups[0]
}

func (s *server) scores(c *web.Ctx) error {
	by := scoreGroup(c)
	from, to, until := period(c)
	rows, total, err := s.svc.Scores(by.Value, from, until)
	if err != nil {
		return err
	}
	d := struct {
		listPage[domain.ScoreRow]
		By    string
		Total domain.ScoreRow
	}{By: by.Label, Total: total}
	d.Export, d.Lists = exportLink(c, "/reports/scores.csv"), map[string][]web.Option{"groups": scoreGroups}
	d.F = web.NewForm(map[string]string{"by": by.Value, "from": web.FormatDate(from), "to": web.FormatDate(to)})
	d.Rows, d.Pager = web.Paginate(c, rows, 50)
	return c.Render("scores", "Scores", d)
}

func optional(p domain.Part) string {
	if !p.Used {
		return ""
	}
	return decimal(p.Value)
}

func (s *server) scoreExport(c *web.Ctx) error {
	by := scoreGroup(c)
	from, _, until := period(c)
	rows, _, err := s.svc.Scores(by.Value, from, until)
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, []string{r.Name, strconv.Itoa(r.Visits), strconv.Itoa(r.Stores), optional(r.Shelf()), optional(r.Price()), optional(r.Space()), optional(r.Display()), decimal(r.Total()), decimal(r.GoodRate())})
	}
	return c.CSV("scores.csv", []string{by.Value, "visits", "stores", "on_shelf_pct", "price_pct", "space_pct", "display_pct", "score_pct", "on_target_pct"}, out)
}

func (s *server) shelfRows(c *web.Ctx) (from, to time.Time, rows []domain.ShelfRow, err error) {
	from, to, until := period(c)
	rows, err = s.svc.Shelf(from, until, c.Query("latest") == "on")
	return from, to, rows, err
}

func (s *server) shelf(c *web.Ctx) error {
	from, to, rows, err := s.shelfRows(c)
	if err != nil {
		return err
	}
	d := listPage[domain.ShelfRow]{Export: exportLink(c, "/reports/products.csv")}
	d.F = web.NewForm(map[string]string{"from": web.FormatDate(from), "to": web.FormatDate(to), "latest": c.Query("latest")})
	d.Rows, d.Pager = web.Paginate(c, rows, 50)
	return c.Render("shelf", "Products on the shelf", d)
}

func (s *server) shelfExport(c *web.Ctx) error {
	_, _, rows, err := s.shelfRows(c)
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		line := []string{r.Product.Code, r.Product.Name, strconv.Itoa(r.Checked), strconv.Itoa(r.Have), strconv.Itoa(r.Out), strconv.Itoa(r.Missing), decimal(r.Rate()), decimal(r.Facings()), "", "", "", strconv.Itoa(r.Wrong)}
		if r.Priced > 0 {
			line[8], line[9], line[10] = r.Low.String(), r.Average().String(), r.High.String()
		}
		out = append(out, line)
	}
	return c.CSV("products-on-shelf.csv", []string{"code", "product", "checked", "on_shelf", "out_of_stock", "not_listed", "on_shelf_pct", "average_facings", "price_low", "price_average", "price_high", "prices_out_of_range"}, out)
}

func (s *server) answerExport(c *web.Ctx) error {
	from, _, until := period(c)
	rows, err := s.svc.Answers(from, until)
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		price, facings := "", ""
		if r.Check.State == domain.OnShelf {
			facings = whole(r.Check.Facings)
			if r.Check.Price > 0 {
				price = r.Check.Price.String()
			}
		}
		out = append(out, []string{r.Visit.Number(), stamp(r.Visit.CreatedAt), r.Visit.Auditor, r.Store.Code, r.Store.Name, r.Product.Code, r.Product.Name, strconv.FormatBool(r.Check.Must), r.Check.State, facings, price, decimal(r.Visit.Score.Total)})
	}
	return c.CSV("answers.csv", []string{"visit", "started_at", "auditor", "store_code", "store", "product_code", "product", "must_have", "state", "facings", "price", "visit_score_pct"}, out)
}

// API

// apiStores adds or updates stores by their code.
func (s *server) apiStores(c *web.Ctx) error {
	var in struct {
		Stores []domain.StoreLine `json:"stores"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	added, changed, err := s.svc.ImportStores(c.Actor(), in.Stores)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, map[string]int{"added": added, "updated": changed})
}

type apiVisitHead struct {
	ID       int64    `json:"id"`
	Number   string   `json:"number"`
	Store    string   `json:"store"`
	Auditor  string   `json:"auditor"`
	Status   string   `json:"status"`
	Started  string   `json:"started_at"`
	Ended    string   `json:"ended_at,omitempty"`
	AtStore  bool     `json:"at_store"`
	Shelf    *float64 `json:"on_shelf_pct"`
	Price    *float64 `json:"price_pct"`
	Space    *float64 `json:"space_pct"`
	Display  *float64 `json:"display_pct"`
	Score    float64  `json:"score_pct"`
	OnTarget bool     `json:"on_target"`
}

func visitJSON(v domain.VisitRow) apiVisitHead {
	value := func(p domain.Part) *float64 {
		if !p.Used {
			return nil
		}
		return &p.Value
	}
	return apiVisitHead{
		ID: v.ID, Number: v.Number(), Store: v.Store.Code, Auditor: v.Auditor, Status: v.Status, Started: stamp(v.CreatedAt), Ended: stamp(v.EndedAt), AtStore: !v.Away,
		Shelf: value(v.Score.Shelf), Price: value(v.Score.Price), Space: value(v.Score.Space), Display: value(v.Score.Display),
		Score: v.Score.Total, OnTarget: v.Status == domain.VisitDone && v.Good(),
	}
}

func (s *server) apiVisits(c *web.Ctx) error {
	from, _, until := period(c)
	rows, err := s.svc.Visits(domain.VisitFilter{State: c.Query("status"), From: from, Until: until})
	if err != nil {
		return err
	}
	out := []apiVisitHead{}
	for _, v := range rows {
		if x := c.Query("store"); x == "" || x == v.Store.Code {
			out = append(out, visitJSON(v))
		}
	}
	return c.JSON(http.StatusOK, map[string]any{"visits": out})
}

func (s *server) apiVisit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.VisitByID(id)
	if err != nil {
		return err
	}
	type line struct {
		Product string  `json:"product"`
		Must    bool    `json:"must_have"`
		State   string  `json:"state"`
		Facings int64   `json:"facings"`
		Price   float64 `json:"price"`
	}
	out := struct {
		apiVisitHead
		Lines []line `json:"lines"`
	}{visitJSON(v.VisitRow), []line{}}
	for _, p := range v.Products {
		out.Lines = append(out.Lines, line{p.Product.Code, p.Must, p.State, p.Facings, p.Price.Float()})
	}
	return c.JSON(http.StatusOK, out)
}

func (s *server) apiIssues(c *web.Ctx) error {
	rows, err := s.svc.Issues(issueFilter(c))
	if err != nil {
		return err
	}
	type issue struct {
		Number string `json:"number"`
		Store  string `json:"store"`
		Kind   string `json:"kind"`
		Text   string `json:"text"`
		Status string `json:"status"`
		Owner  string `json:"owner"`
		Due    string `json:"due"`
		Seen   int    `json:"seen"`
	}
	out := make([]issue, 0, len(rows))
	for _, i := range rows {
		out = append(out, issue{i.Number(), i.Store.Code, i.Kind, i.Text, i.Status, i.Owner, web.FormatDate(i.Due), i.Seen})
	}
	return c.JSON(http.StatusOK, map[string]any{"problems": out})
}

func (s *server) apiShelf(c *web.Ctx) error {
	_, _, rows, err := s.shelfRows(c)
	if err != nil {
		return err
	}
	type product struct {
		Code    string  `json:"code"`
		Checked int     `json:"checked"`
		OnShelf int     `json:"on_shelf"`
		Rate    float64 `json:"on_shelf_pct"`
		Price   float64 `json:"price_average"`
		Wrong   int     `json:"prices_out_of_range"`
	}
	out := make([]product, 0, len(rows))
	for _, r := range rows {
		out = append(out, product{r.Product.Code, r.Checked, r.Have, r.Rate(), r.Average().Float(), r.Wrong})
	}
	return c.JSON(http.StatusOK, map[string]any{"products": out})
}
