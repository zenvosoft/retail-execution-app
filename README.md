# Retail Execution App

For brands whose products stand in other people's stores. An auditor visits a store with the phone and records which
products are on the shelf, how much space they have, what they cost and whether the paid displays are there. Every
visit gets a score, and every problem stays open until a later visit shows that it is solved.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run through its
pages, forms and API with test data, and by unit tests of the score, the distance and the photo comparison. The visit
page was also used in Microsoft Edge at phone size: a draft after a reload, a large photo, and a refused position. It was
not tested on real phones or with a real GPS signal, and has not been used in production: try it in one store first.

## Features

- **One sheet for each visit.** It lists the products that this type of store must have, with the agreed price and
  facings and what the last visit saw. Three large buttons: on the shelf, out of stock, no place in the store.
- **Out of stock or not listed** are two answers, because one needs a delivery and the other a talk with the buyer.
- **Shelf space** as our share of all facings of a category, against the agreed share.
- **Promised displays** per store with their dates. The visits of these days ask for them.
- **Score** from four parts with your own weights. Products, prices and rules are copied into the visit, so a later
  change does not alter old results.
- **Problems** are opened by the visit, one for each cause. If somebody reports a problem as fixed and the next visit
  still sees it, it opens again. If the visit finds it right, it is solved. Others can be reported by hand.
- **Honest visits:** distance between phone and store, a reason when it is too far, and photos that look like one of an
  earlier visit, even when they were scaled or saved again. A manager can declare a visit void. Its results and problems are
  taken back.
- **Weak connection:** typed answers stay in the browser until the server has them. Photos are scaled to 1600 pixels on
  the phone before they are sent.
- **Reports:** scores by format, store, auditor or month, products with availability, facings and price range, and an
  export with every single answer.

<!-- included -->
## Included in the application

- Setup page that creates the first administrator with a one-time code from the console
- Users with four roles, password change and an administrator page to manage them
- API tokens with their own role, which can be revoked at any time
- Audit trail of changes, with who, when and what
- Download of a backup of all records from the browser
- Pages that adapt to phones, tablets and wide screens, and a print layout
- One program file with all pages inside: no database server, no Node.js, no Docker, no third-party packages
<!-- /included -->

## Run

Needs Go 1.24 or later. There are no other dependencies.

    go run .

Open http://127.0.0.1:8128. On the first start, the console prints a setup code for creating the administrator.

| Variable | Default | Purpose |
| --- | --- | --- |
| `ADDR` | `127.0.0.1:8128` | Address to listen on. Use `0.0.0.0:8128` to reach it from other devices |
| `DATA_DIR` | `data` | Folder for the database and the photos |
| `TLS_CERT`, `TLS_KEY` | empty | Certificate files for HTTPS |
| `COOKIE_SECURE` | empty | Set to `true` behind an HTTPS proxy |

**Phones need HTTPS with a certificate they trust.** Browsers give the position only to pages that came over HTTPS (or
from the same computer). Over plain HTTP each visit counts as "position not known".

**Photos are files in `DATA_DIR/photos`** and are not part of the backup that is downloaded from the browser. Copy this
folder as well.

## Set up

1. Check the settings: weights, target, distance, days to solve a problem, days between visits.
2. Add categories with the agreed share of the facings, then products with their price range.
3. Add a format for each type of store and put products on its list, as must have or nice to have.
4. Add stores, or import them from a CSV file with the columns `code,name,address,format,latitude,longitude`.
5. Add the promised displays on the page of each store, and one user per auditor.

A store without a position is not checked for distance. A manager can take over the position of a visit with one button.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Dashboard | `/dashboard` | Viewer |
| Stores | `/stores` | Viewer |
| Visits | `/visits` | Viewer |
| Problems | `/issues` | Viewer |
| Photos to look at | `/photos` | Viewer |
| Scores | `/reports/scores` | Viewer |
| Products on the shelf | `/reports/products` | Viewer |
| Store formats | `/formats` | Viewer |
| Products | `/products` | Viewer |
| Categories | `/categories` | Viewer |
| Settings | `/settings` | Field manager |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
| --- | --- |
| Viewer | Read stores, visits, photos, problems and reports |
| Store auditor | Also visit stores, take photos, report problems and mark them as fixed |
| Field manager | Also declare visits void, decide about photos, assign and drop problems, manage stores, displays, formats, products and settings |
| Administrator | Also manage users, API tokens, the audit trail and backups |

## API

An administrator creates tokens under "API tokens". Reading needs the role "Viewer", sending stores "Field manager".

    curl -X POST http://127.0.0.1:8128/api/v1/stores -H "Authorization: Bearer TOKEN" \
      -d '{"stores":[{"code":"M-7","name":"Market Seven","address":"Main Street 7","format":"Supermarket","latitude":"50.1","longitude":"8.6"}]}'

    curl -H "Authorization: Bearer TOKEN" "http://127.0.0.1:8128/api/v1/visits?from=2026-12-01&to=2026-12-31&store=M-7"
    curl -H "Authorization: Bearer TOKEN" http://127.0.0.1:8128/api/v1/visits/1
    curl -H "Authorization: Bearer TOKEN" "http://127.0.0.1:8128/api/v1/issues?state=live"
    curl -H "Authorization: Bearer TOKEN" "http://127.0.0.1:8128/api/v1/products?latest=on"

Without `from` and `to`, visits and products cover the last 30 days. A known store code is updated. A refused request
answers 422 with an `error` text.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| POST | `/api/v1/stores` | Field manager |
| GET | `/api/v1/visits` | Viewer |
| GET | `/api/v1/visits/{id}` | Viewer |
| GET | `/api/v1/issues` | Viewer |
| GET | `/api/v1/products` | Viewer |
<!-- /endpoints -->

## How the numbers are worked out

- On the shelf = must-have products on the shelf ÷ must-have products × 100.
- Price = products with a price in the range ÷ products on the shelf that have a range × 100.
- Space = average over the categories of our share ÷ agreed share, where more than agreed counts as 100%. Our share =
  facings of our products on the list ÷ facings of all brands.
- Displays = average of in place 100%, not complete 50%, missing 0%.
- Score = weighted average of the parts. A part without anything to judge is left out and the others count for more.
- Too few facings of one product open a problem, but do not change the score by themselves.
- Not at the store = distance − accuracy of the phone is above the allowed distance. Accuracy is counted up to the allowed
  distance only. Distances are straight lines.

## Limits

- The pages need a connection to open, save and send. Only typed answers survive without one, not photos.
- A position from a phone can be faked, and a photo of a photo can pass. The checks make cheating harder, not impossible.
  Two honest photos of the same shelf can look alike, which is why a person decides.
- Photos are not analysed: the auditor counts. JPEG and PNG up to 10 MB are accepted. Files of removed photos stay on the disk.
- Photos can show people. Tell the auditors to avoid that, and check the rules on photos in stores and on recording the
  position of employees in your country.
- Suppliers may often recommend shelf prices, but not force them. Ask a lawyer how you may use the price check.
- No plan of routes, no orders and no messages by email. One currency, which is not named.
- One server process per data folder. The records are held in memory.

<!-- zenvosoft -->
## Data and security

- Data is stored in the data folder. Every change is written to disk before it is confirmed, and replayed after a crash.
- Passwords are stored as salted PBKDF2-SHA256 hashes with 600,000 rounds. API tokens are stored as hashes only.
- Sign-in is blocked for a few minutes after repeated wrong passwords, and sessions end after 12 hours.
- Forms are protected against cross-site requests, and pages are sent with a content security policy.
- The server listens on this computer only until you change `ADDR`. Turn on HTTPS before you use it over a network.
- To restore the records, save the backup as `snapshot.json` in an empty data folder and start the application. Files that the application keeps outside its records, where it has any, must be copied separately.

## Project layout

    main.go                 settings and start
    internal/domain/        records, business rules and calculations
    internal/handlers/      pages, forms, CSV exports and JSON API
    internal/platform/      storage, sign-in, audit trail and web server
    ui/templates/           HTML pages
    ui/static/              styles

Build one program file with `go build -trimpath -o bin/ .`

## About Zenvosoft

[Zenvosoft](https://www.zenvosoft.com) provides engineering and technology services for small and medium
businesses, with 20+ years of experience in software, automation and IT projects. We start with the work
your team does today, agree on a measurable result, and hand over code and documentation your team can maintain.

**What we do**

- [AI engineering](https://www.zenvosoft.com/services/ai-solutions)
- [Factory automation](https://www.zenvosoft.com/services/factory-automation)
- [Custom software](https://www.zenvosoft.com/services/custom-software-development)
- [Business automation](https://www.zenvosoft.com/services/business-process-automation)
- [Cloud and DevOps](https://www.zenvosoft.com/services/cloud-devops)
- [Data and analytics](https://www.zenvosoft.com/services/data-engineering-analytics)
- [Managed IT and security](https://www.zenvosoft.com/services/managed-it-cybersecurity)
- [Digital platforms](https://www.zenvosoft.com/services/commerce-digital-platforms)
- [SEO, technical SEO and AEO](https://www.zenvosoft.com/services/seo-technical-seo-aeo)

## Contact

Do you want this application adapted to your site, connected to your machines or ERP, or installed for you?

- Contact page: https://www.zenvosoft.com/contact
- Email: [hello@zenvosoft.com](mailto:hello@zenvosoft.com)
- Website: https://www.zenvosoft.com

## Contributors

Designed, written and maintained by **Zenvosoft**.

Copyright 2026 Zenvosoft.
<!-- /zenvosoft -->
