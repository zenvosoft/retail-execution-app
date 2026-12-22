// Command retail-execution-app audits stores: which products are on the
// shelf, at which price, with how much space and with which displays.
package main

import (
	"log"
	"os"
	"path/filepath"

	"zenvosoft.com/retail-execution-app/internal/domain"
	"zenvosoft.com/retail-execution-app/internal/handlers"
	"zenvosoft.com/retail-execution-app/internal/photos"
	"zenvosoft.com/retail-execution-app/internal/platform/auth"
	"zenvosoft.com/retail-execution-app/internal/platform/web"
	"zenvosoft.com/retail-execution-app/ui"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	app, err := web.New(web.Config{
		Name:      "Retail Execution",
		Tagline:   "See what shoppers really find in the store: products, prices, space and displays.",
		Accent:    "#be185d",
		Port:      8128,
		RoleNames: map[string]string{auth.Operator: "Store auditor", auth.Supervisor: "Field manager"},
		Nav: []web.NavItem{
			{Label: "Dashboard", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Stores", Path: "/stores", Role: auth.Viewer},
			{Label: "Visits", Path: "/visits", Role: auth.Viewer},
			{Label: "Problems", Path: "/issues", Role: auth.Viewer},
			{Label: "Photos to look at", Path: "/photos", Role: auth.Viewer},
			{Label: "Scores", Path: "/reports/scores", Role: auth.Viewer},
			{Label: "Products on the shelf", Path: "/reports/products", Role: auth.Viewer},
			{Label: "Store formats", Path: "/formats", Role: auth.Viewer},
			{Label: "Products", Path: "/products", Role: auth.Viewer},
			{Label: "Categories", Path: "/categories", Role: auth.Viewer},
			{Label: "Settings", Path: "/settings", Role: auth.Supervisor},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		return err
	}
	data := os.Getenv("DATA_DIR")
	if data == "" {
		data = "data"
	}
	handlers.Register(app, domain.New(app.DB, app.Audit, photos.New(filepath.Join(data, "photos"))))
	return app.Run()
}
