// Package handlers connects the web pages and the API to the domain.
package handlers

import (
	"net/http"
	"slices"
	"strconv"

	"zenvosoft.com/retail-execution-app/internal/domain"
	"zenvosoft.com/retail-execution-app/internal/platform/auth"
	"zenvosoft.com/retail-execution-app/internal/platform/web"
)

type server struct {
	app *web.App
	svc *domain.Service
}

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	s := &server{app: app, svc: svc}

	app.Page("GET /dashboard", auth.Viewer, s.dashboard)

	app.Page("GET /stores", auth.Viewer, s.storeList)
	app.Page("GET /stores/new", auth.Supervisor, s.storeNew)
	app.Page("POST /stores/new", auth.Supervisor, s.storeCreate)
	app.Page("GET /stores/import", auth.Supervisor, s.storeImportPage)
	app.Page("POST /stores/import", auth.Supervisor, s.storeImport)
	app.Page("GET /stores/{id}", auth.Viewer, s.storeView)
	app.Page("GET /stores/{id}/edit", auth.Supervisor, s.storeEdit)
	app.Page("POST /stores/{id}/edit", auth.Supervisor, s.storeUpdate)
	app.Page("POST /stores/{id}/displays", auth.Supervisor, s.displayAdd)
	app.Page("POST /stores/{id}/displays/{display}/end", auth.Supervisor, s.displayEnd)
	app.Page("POST /stores/{id}/start", auth.Operator, s.visitStart)
	app.Page("POST /stores/{id}/issues", auth.Operator, s.issueReport)

	app.Page("GET /visits", auth.Viewer, s.visitList)
	app.Page("GET /visits/{id}", auth.Viewer, s.visitView)
	app.Page("POST /visits/{id}/save", auth.Operator, s.visitSave)
	app.Page("POST /visits/{id}/finish", auth.Operator, s.visitFinish)
	app.Page("POST /visits/{id}/void", auth.Operator, s.visitVoid)
	app.Page("POST /visits/{id}/position", auth.Supervisor, s.visitPosition)
	app.Page("POST /visits/{id}/photos", auth.Operator, s.photoAdd)
	app.Page("POST /visits/{id}/photos/{photo}/delete", auth.Operator, s.photoRemove)

	app.Page("GET /photos", auth.Viewer, s.photoReview)
	app.Page("GET /photos/{id}", auth.Viewer, s.photoFile)
	app.Page("POST /photos/{id}/accept", auth.Supervisor, s.photoAccept)

	app.Page("GET /issues", auth.Viewer, s.issueList)
	app.Page("GET /issues/export.csv", auth.Viewer, s.issueExport)
	app.Page("GET /issues/{id}", auth.Viewer, s.issueView)
	app.Page("POST /issues/{id}/fix", auth.Operator, s.issueFix)
	app.Page("POST /issues/{id}/solve", auth.Operator, s.issueSolve)
	app.Page("POST /issues/{id}/assign", auth.Supervisor, s.issueAssign)
	app.Page("POST /issues/{id}/drop", auth.Supervisor, s.issueDrop)

	app.Page("GET /reports/scores", auth.Viewer, s.scores)
	app.Page("GET /reports/scores.csv", auth.Viewer, s.scoreExport)
	app.Page("GET /reports/products", auth.Viewer, s.shelf)
	app.Page("GET /reports/products.csv", auth.Viewer, s.shelfExport)
	app.Page("GET /reports/answers.csv", auth.Viewer, s.answerExport)

	app.Page("GET /formats", auth.Viewer, s.formatList)
	app.Page("POST /formats", auth.Supervisor, s.formatCreate)
	app.Page("GET /formats/{id}", auth.Viewer, s.formatView)
	app.Page("POST /formats/{id}", auth.Supervisor, s.formatRename)
	app.Page("POST /formats/{id}/items", auth.Supervisor, s.itemSet)
	app.Page("POST /formats/{id}/items/{item}/delete", auth.Supervisor, s.itemRemove)

	app.Page("GET /products", auth.Viewer, s.productList)
	app.Page("GET /products/new", auth.Supervisor, s.productNew)
	app.Page("POST /products/new", auth.Supervisor, s.productCreate)
	app.Page("GET /products/{id}/edit", auth.Supervisor, s.productEdit)
	app.Page("POST /products/{id}/edit", auth.Supervisor, s.productUpdate)
	app.Page("GET /categories", auth.Viewer, s.categoryList)
	app.Page("POST /categories", auth.Supervisor, s.categoryCreate)
	app.Page("GET /categories/{id}/edit", auth.Supervisor, s.categoryEdit)
	app.Page("POST /categories/{id}/edit", auth.Supervisor, s.categoryUpdate)

	app.Page("GET /settings", auth.Supervisor, s.settings)
	app.Page("POST /settings", auth.Supervisor, s.settingsSave)

	app.API("POST /api/v1/stores", auth.Supervisor, s.apiStores)
	app.API("GET /api/v1/visits", auth.Viewer, s.apiVisits)
	app.API("GET /api/v1/visits/{id}", auth.Viewer, s.apiVisit)
	app.API("GET /api/v1/issues", auth.Viewer, s.apiIssues)
	app.API("GET /api/v1/products", auth.Viewer, s.apiShelf)
}

type formPage struct {
	F      *web.Form
	Title  string
	Action string
	Back   string
	Lists  map[string][]web.Option
}

type listPage[T any] struct {
	F      *web.Form
	Rows   []T
	Pager  web.Pager
	Export string
	Lists  map[string][]web.Option
}

func (s *server) dashboard(c *web.Ctx) error {
	d, err := s.svc.Overview(c.Actor())
	if err != nil {
		return err
	}
	return c.Render("dashboard", "Dashboard", d)
}

// partID reads the second ID of an address.
func partID(c *web.Ctx, name string) int64 {
	id, _ := strconv.ParseInt(c.R.PathValue(name), 10, 64)
	return id // 0 is never found
}

// with reads the ID of the address, checks the form and runs one step.
func with(c *web.Ctx, to func(id int64) string, message string, read func(f *web.Form) func(id int64) error) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	do := read(f)
	return act(c, f, to(id), message, func() error { return do(id) })
}

func at(format string) func(int64) string {
	return func(id int64) string { return path(format, id) }
}

// Photos

func (s *server) photoReview(c *web.Ctx) error {
	pairs, err := s.svc.Suspects()
	if err != nil {
		return err
	}
	d := listPage[domain.Pair]{}
	d.Rows, d.Pager = web.Paginate(c, pairs, 10)
	return c.Render("photos", "Photos to look at", d)
}

func (s *server) photoFile(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	p, raw, err := s.svc.PhotoFile(id)
	if err != nil {
		return err
	}
	h := c.W.Header()
	h.Set("Content-Type", p.Type)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("Content-Length", strconv.Itoa(len(raw)))
	c.W.WriteHeader(http.StatusOK)
	_, err = c.W.Write(raw)
	return err
}

func (s *server) photoAccept(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return act(c, c.Form(), "/photos", "The photo is fine.", func() error { return s.svc.AcceptPhoto(c.Actor(), id) })
}

func (s *server) photoAdd(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	raw, err := c.Upload("photo")
	if err != nil {
		return err
	}
	f := c.Form()
	kind := f.Get("kind")
	if !slices.Contains(domain.PhotoKinds, kind) {
		f.Fail("kind", "Choose what the photo shows.")
	}
	note := f.Text("note", "Note", 200, false)
	if err := formFault(f); err != nil {
		return err
	}
	same, err := s.svc.AddPhoto(c.Actor(), id, kind, note, raw)
	if err != nil {
		return err
	}
	message := "Photo added."
	if same {
		message = "Photo added. It looks like a photo of an earlier visit, so a manager will look at it."
	}
	return c.Redirect(path("/visits/%d", id)+"#photos", "ok", message)
}

func (s *server) photoRemove(c *web.Ctx) error {
	return with(c, at("/visits/%d"), "Photo removed.", func(*web.Form) func(int64) error {
		return func(id int64) error { return s.svc.RemovePhoto(c.Actor(), id, partID(c, "photo")) }
	})
}
