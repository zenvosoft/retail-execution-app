package handlers

import (
	"errors"
	"fmt"

	"zenvosoft.com/retail-execution-app/internal/domain"
	"zenvosoft.com/retail-execution-app/internal/platform/fault"
	"zenvosoft.com/retail-execution-app/internal/platform/web"
)

func (s *server) formatOptions() ([]web.Option, error) {
	list, err := s.svc.Formats()
	out := make([]web.Option, 0, len(list))
	for _, x := range list {
		out = append(out, web.Option{Value: web.IDString(x.ID), Label: x.Name})
	}
	return out, err
}

func (s *server) categoryOptions() ([]web.Option, error) {
	list, err := s.svc.Categories()
	out := make([]web.Option, 0, len(list))
	for _, x := range list {
		out = append(out, web.Option{Value: web.IDString(x.ID), Label: x.Name})
	}
	return out, err
}

// Stores

func (s *server) storeList(c *web.Ctx) error {
	rows, err := s.svc.Stores(domain.StoreFilter{Q: c.Query("q"), Format: queryID(c, "format"), Due: c.Query("due") == "on"})
	if err != nil {
		return err
	}
	formats, err := s.formatOptions()
	if err != nil {
		return err
	}
	d := listPage[domain.StoreRow]{Lists: map[string][]web.Option{"formats": formats}}
	d.F = web.NewForm(map[string]string{"q": c.Query("q"), "format": c.Query("format"), "due": c.Query("due")})
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("stores", "Stores", d)
}

func (s *server) storeView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.StoreByID(id)
	if err != nil {
		return err
	}
	rules, err := s.svc.Rules()
	if err != nil {
		return err
	}
	today := domain.Today()
	d := struct {
		domain.StoreView
		Today, Month, Due string
	}{v, web.FormatDate(today), web.FormatDate(today.AddDate(0, 1, 0)), web.FormatDate(today.AddDate(0, 0, int(rules.DueDays)))}
	return c.Render("store", v.Name, d)
}

func (s *server) storePage(f *web.Form, id int64) (formPage, error) {
	d := formPage{F: f, Title: "Add store", Action: "/stores/new", Back: "/stores"}
	if id != 0 {
		d.Title, d.Action, d.Back = "Edit store", path("/stores/%d/edit", id), path("/stores/%d", id)
	}
	formats, err := s.formatOptions()
	d.Lists = map[string][]web.Option{"formats": formats}
	return d, err
}

func (s *server) storeNew(c *web.Ctx) error {
	d, err := s.storePage(web.NewForm(map[string]string{"active": "on"}), 0)
	if err != nil {
		return err
	}
	return c.Render("store_form", d.Title, d)
}

func (s *server) storeEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, err := s.svc.StoreByID(id)
	if err != nil {
		return err
	}
	values := map[string]string{"code": x.Code, "name": x.Name, "address": x.Address, "format_id": web.IDString(x.FormatID), "active": web.Checked(x.Active)}
	if x.Located {
		values["lat"], values["lon"] = web.FormatFloat(x.Lat), web.FormatFloat(x.Lon)
	}
	d, err := s.storePage(web.NewForm(values), id)
	if err != nil {
		return err
	}
	return c.Render("store_form", d.Title, d)
}

func (s *server) storeCreate(c *web.Ctx) error { return s.storeSave(c, 0) }

func (s *server) storeUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.storeSave(c, id)
}

func (s *server) storeSave(c *web.Ctx, id int64) error {
	f := c.Form()
	d, err := s.storePage(f, id)
	if err != nil {
		return err
	}
	f.Choice("format_id", "Format", d.Lists["formats"], true)
	in := domain.Store{
		Code: f.Text("code", "Code", 30, true), Name: f.Text("name", "Name", 100, true), Address: f.Text("address", "Address", 200, false),
		FormatID: f.ID("format_id", "Format", true), Active: f.Bool("active"),
	}
	if f.Get("lat") != "" || f.Get("lon") != "" {
		in.Located, in.Lat, in.Lon = true, f.Float("lat", "Latitude", -90, 90, true), f.Float("lon", "Longitude", -180, 180, true)
	}
	return finish(c, f, "store_form", d.Title, d, func() (string, string, error) {
		id, err := s.svc.SaveStore(c.Actor(), id, in)
		return path("/stores/%d", id), "Store saved.", err
	})
}

func (s *server) storeImportPage(c *web.Ctx) error {
	return c.Render("store_import", "Import stores", formPage{F: web.NewForm(nil)})
}

func (s *server) storeImport(c *web.Ctx) error {
	f := c.Form()
	raw := []byte(f.Get("text"))
	if len(raw) == 0 {
		var err error
		if raw, err = c.Upload("file"); err != nil {
			var bad *fault.Error
			if !errors.As(err, &bad) {
				return err
			}
			f.Fail("file", "Choose a file or paste the lines.")
		}
	}
	return finish(c, f, "store_import", "Import stores", formPage{F: f}, func() (string, string, error) {
		lines, err := domain.ParseStores(raw)
		if err != nil {
			return "", "", err
		}
		added, changed, err := s.svc.ImportStores(c.Actor(), lines)
		return "/stores", fmt.Sprintf("%d stores added, %d updated.", added, changed), err
	})
}

func (s *server) displayAdd(c *web.Ctx) error {
	return with(c, at("/stores/%d"), "Display added. The next visits will ask for it.", func(f *web.Form) func(int64) error {
		in := domain.Display{Name: f.Text("name", "Display", 100, true), From: f.Date("from", "First day", true), To: f.Date("to", "Last day", true)}
		return func(id int64) error {
			in.StoreID = id
			return s.svc.AddDisplay(c.Actor(), in)
		}
	})
}

func (s *server) displayEnd(c *web.Ctx) error {
	return with(c, at("/stores/%d"), "Display ended.", func(*web.Form) func(int64) error {
		return func(id int64) error { return s.svc.EndDisplay(c.Actor(), id, partID(c, "display")) }
	})
}

// Formats

type formatsPage struct {
	F    *web.Form
	Rows []domain.FormatView
}

func (s *server) formatPage(f *web.Form) (formatsPage, error) {
	rows, err := s.svc.Formats()
	return formatsPage{f, rows}, err
}

func (s *server) formatList(c *web.Ctx) error {
	d, err := s.formatPage(web.NewForm(nil))
	if err != nil {
		return err
	}
	return c.Render("formats", "Store formats", d)
}

func (s *server) formatCreate(c *web.Ctx) error {
	f := c.Form()
	d, err := s.formatPage(f)
	if err != nil {
		return err
	}
	in := domain.Format{Name: f.Text("name", "Name", 60, true)}
	return finish(c, f, "formats", "Store formats", d, func() (string, string, error) {
		id, err := s.svc.SaveFormat(c.Actor(), 0, in)
		return path("/formats/%d", id), "Format added. Now put products on its list.", err
	})
}

func (s *server) formatView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.FormatByID(id)
	if err != nil {
		return err
	}
	products, err := s.svc.Products("", true)
	if err != nil {
		return err
	}
	d := struct {
		domain.FormatView
		Products []web.Option
	}{FormatView: v}
	for _, p := range products {
		d.Products = append(d.Products, web.Option{Value: web.IDString(p.ID), Label: p.Label()})
	}
	return c.Render("format", v.Name, d)
}

func (s *server) formatRename(c *web.Ctx) error {
	return with(c, at("/formats/%d"), "Format saved.", func(f *web.Form) func(int64) error {
		in := domain.Format{Name: f.Text("name", "Name", 60, true)}
		return func(id int64) error {
			_, err := s.svc.SaveFormat(c.Actor(), id, in)
			return err
		}
	})
}

func (s *server) itemSet(c *web.Ctx) error {
	return with(c, at("/formats/%d"), "Product saved.", func(f *web.Form) func(int64) error {
		in := domain.Item{ProductID: f.ID("product_id", "Product", true), Must: f.Bool("must"), Facings: f.Int("facings", "Fewest facings", 0, 999, false)}
		return func(id int64) error {
			in.FormatID = id
			return s.svc.SetItem(c.Actor(), in)
		}
	})
}

func (s *server) itemRemove(c *web.Ctx) error {
	return with(c, at("/formats/%d"), "Product removed.", func(*web.Form) func(int64) error {
		return func(id int64) error { return s.svc.RemoveItem(c.Actor(), id, partID(c, "item")) }
	})
}

// Products and categories

func (s *server) productList(c *web.Ctx) error {
	rows, err := s.svc.Products(c.Query("q"), false)
	if err != nil {
		return err
	}
	d := listPage[domain.ProductRow]{F: web.NewForm(map[string]string{"q": c.Query("q")})}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("products", "Products", d)
}

func (s *server) productPage(f *web.Form, id int64) (formPage, error) {
	d := formPage{F: f, Title: "Add product", Action: "/products/new", Back: "/products"}
	if id != 0 {
		d.Title, d.Action = "Edit product", path("/products/%d/edit", id)
	}
	categories, err := s.categoryOptions()
	d.Lists = map[string][]web.Option{"categories": categories}
	return d, err
}

func (s *server) productNew(c *web.Ctx) error {
	d, err := s.productPage(web.NewForm(map[string]string{"active": "on"}), 0)
	if err != nil {
		return err
	}
	return c.Render("product_form", d.Title, d)
}

func (s *server) productEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, err := s.svc.ProductByID(id)
	if err != nil {
		return err
	}
	values := map[string]string{"code": x.Code, "name": x.Name, "category_id": web.IDString(x.CategoryID), "active": web.Checked(x.Active)}
	if x.PriceMax > 0 {
		values["price_min"], values["price_max"] = x.PriceMin.String(), x.PriceMax.String()
	}
	d, err := s.productPage(web.NewForm(values), id)
	if err != nil {
		return err
	}
	return c.Render("product_form", d.Title, d)
}

func (s *server) productCreate(c *web.Ctx) error { return s.productSave(c, 0) }

func (s *server) productUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.productSave(c, id)
}

func (s *server) productSave(c *web.Ctx, id int64) error {
	f := c.Form()
	d, err := s.productPage(f, id)
	if err != nil {
		return err
	}
	f.Choice("category_id", "Category", d.Lists["categories"], true)
	in := domain.Product{
		Code: f.Text("code", "Code", 30, true), Name: f.Text("name", "Name", 100, true), CategoryID: f.ID("category_id", "Category", true),
		PriceMin: domain.ToMoney(f.Float("price_min", "Lowest price", 0, 1_000_000, false)),
		PriceMax: domain.ToMoney(f.Float("price_max", "Highest price", 0, 1_000_000, false)), Active: f.Bool("active"),
	}
	return finish(c, f, "product_form", d.Title, d, func() (string, string, error) {
		return "/products", "Product saved.", s.svc.SaveProduct(c.Actor(), id, in)
	})
}

type categoriesPage struct {
	F     *web.Form
	Rows  []domain.Category
	ID    int64
	Title string
}

func (s *server) categoryPage(f *web.Form, id int64) (categoriesPage, error) {
	rows, err := s.svc.Categories()
	d := categoriesPage{F: f, Rows: rows, ID: id, Title: "Add category"}
	if id != 0 {
		d.Title = "Edit category"
	}
	return d, err
}

func (s *server) categoryList(c *web.Ctx) error {
	d, err := s.categoryPage(web.NewForm(nil), 0)
	if err != nil {
		return err
	}
	return c.Render("categories", "Categories", d)
}

func (s *server) categoryEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	x, err := s.svc.CategoryByID(id)
	if err != nil {
		return err
	}
	d, err := s.categoryPage(web.NewForm(map[string]string{"name": x.Name, "share": web.FormatFloat(x.Share)}), id)
	if err != nil {
		return err
	}
	return c.Render("categories", d.Title, d)
}

func (s *server) categoryCreate(c *web.Ctx) error { return s.categorySave(c, 0) }

func (s *server) categoryUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.categorySave(c, id)
}

func (s *server) categorySave(c *web.Ctx, id int64) error {
	f := c.Form()
	d, err := s.categoryPage(f, id)
	if err != nil {
		return err
	}
	in := domain.Category{Name: f.Text("name", "Name", 60, true), Share: f.Float("share", "Agreed share", 0, 100, false)}
	return finish(c, f, "categories", d.Title, d, func() (string, string, error) {
		return "/categories", "Category saved.", s.svc.SaveCategory(c.Actor(), id, in)
	})
}

// Settings

func (s *server) settings(c *web.Ctx) error {
	x, err := s.svc.Rules()
	if err != nil {
		return err
	}
	return c.Render("settings", "Settings", formPage{F: web.NewForm(map[string]string{
		"weight_shelf": whole(x.WeightShelf), "weight_price": whole(x.WeightPrice), "weight_space": whole(x.WeightSpace), "weight_display": whole(x.WeightDisplay),
		"target": web.FormatFloat(x.Target), "radius": whole(x.Radius), "need_photo": web.Checked(x.NeedPhoto), "due_days": whole(x.DueDays), "every_days": whole(x.EveryDays),
	})})
}

func (s *server) settingsSave(c *web.Ctx) error {
	f := c.Form()
	x := domain.Settings{
		WeightShelf: f.Int("weight_shelf", "Weight", 0, 100, false), WeightPrice: f.Int("weight_price", "Weight", 0, 100, false),
		WeightSpace: f.Int("weight_space", "Weight", 0, 100, false), WeightDisplay: f.Int("weight_display", "Weight", 0, 100, false),
		Target: f.Float("target", "Target", 1, 100, true), Radius: f.Int("radius", "Distance", 20, 100_000, true), NeedPhoto: f.Bool("need_photo"),
		DueDays: f.Int("due_days", "Days", 0, 365, true), EveryDays: f.Int("every_days", "Days", 1, 730, true),
	}
	return finish(c, f, "settings", "Settings", formPage{F: f}, func() (string, string, error) {
		return "/settings", "Settings saved.", s.svc.SaveRules(c.Actor(), x)
	})
}
