# Tis The Season KC — Hugo + Go Site

Professional holiday-lighting website for [tistheseasonkc.com](https://tistheseasonkc.com/).

The site is rendered and built with **Hugo**. A small **Go** server serves the built site and owns the runtime features: contact intake, payments, operational automations, email, analytics proxying, and observability. Styling follows **CUBE CSS**. It is deployed on an exe.dev VM.

## Prerequisites

- [Hugo Extended](https://gohugo.io/installation/)
- GNU Make
- Go 1.26+
- Node.js (only for browser-attribution tests)

## Quick Start

```bash
make dev          # Hugo development server only: http://localhost:1313
make build        # Hugo development build → public/
make build-prod   # Production Hugo build → public/
go test ./...     # Go backend tests
node --test assets/js/attribution_test.js # Browser-attribution tests
go run server.go  # Go server: public/ plus backend routes on :8000
make clean        # Remove generated Hugo artifacts
```

> `make dev` is for frontend/content work only. It does not run backend routes such as `/contact`, `/pay`, `/analytics/*`, or the internal tools.

For runtime configuration and backend operations, see `SERVICES.md`. Environment-variable names are documented in `.env.example`; the Go server reads environment variables directly and does **not** load a `.env` file itself.

## Project Structure

```text
TTS/
├── AGENTS.md             # Working map and conventions for coding agents
├── README.md             # This site/application overview
├── SERVICES.md           # Backend architecture and operations runbook
├── Makefile              # Hugo dev/build/clean commands
├── hugo.toml             # Hugo configuration, menus, params, outputs
├── server.go             # Go server, routes, middleware, static serving
├── services/             # Backend handlers and third-party integrations
├── content/              # Markdown pages with front matter
├── layouts/              # Hugo layouts, partials, SEO/schema output
├── assets/css/           # CUBE CSS entry point, layers, and component styles
├── assets/js/            # Progressive enhancement for forms and UI behavior
├── assets/images/        # Hugo-managed image source assets
├── static/               # Passthrough assets: favicons, logos, llms.txt, etc.
├── data/                 # YAML data for site content
├── business-logos/       # Approved logo SVGs
├── .agents/              # Static business/domain facts used for templates
└── public/               # Generated Hugo output, served by the Go server
```

## Responsibilities

- **Hugo** — page content, page rendering, templates, SEO/meta tags, schema, generated `robots.txt`, and asset bundling.
- **Go** — contact form intake, Stripe checkout/webhooks, email and internal automation endpoints, staged-photo hosting, first-party analytics proxy, markdown content negotiation for AI agents (AEO), bot-crawl tracking, redirects, caching, security headers, and custom 404 handling.
- **`services/`** — focused backend integrations for Airtable, Stripe, Gmail, CompanyCam, TextMagic, Sentry, Umami, and bot tracking.

## Workflow Conventions

- Use Hugo for content, rendering, and frontend asset changes; use Go only for server/runtime behavior. Hugo outputs both HTML and Markdown for every page.
- Use `make dev`, `make build`, `make build-prod`, and `make clean` for Hugo tasks. The Makefile does not build or run the Go backend.
- There is no Node/npm build step. Hugo Pipes builds CSS and JavaScript from `assets/`.
- Keep secrets out of the repository. Runtime configuration is supplied by environment variables; see `.env.example` and `SERVICES.md`.
- Before changing a subsystem, read its source and the relevant documentation. `AGENTS.md` is the starting point for agents.

### Service-area content structure

City service-area pages are Hugo branch bundles at `content/service-areas/<city>/_index.md`. Neighborhood pages live beneath their city at `content/service-areas/<city>/<neighborhood>/index.md`, which preserves the city relationship in URLs, breadcrumbs, and the sitemap. `data/service-areas.yaml` supplies city display data and neighborhood lists; a neighborhood entry with a `slug` links to its published detail page.

## CSS Architecture (CUBE CSS)

| Path | Purpose |
|---|---|
| `assets/css/main.css` | CSS entry point that imports the layers below |
| `assets/css/global.css` | Reset, custom properties, and base element styles |
| `assets/css/composition.css` | Layout primitives such as flow, wrapper, grid, and cluster |
| `assets/css/utilities.css` | Utility classes for colors, spacing, and typography |
| `assets/css/blocks/*.css` | Component-level styles such as header, hero, cards, forms, and footer |
| `assets/css/exceptions.css` | State-specific and data-attribute overrides |

## Frontend Behavior

Frontend JavaScript is progressively enhanced through Hugo-bundled files in `assets/js/`:

- form validation and asynchronous contact submission
- session attribution capture for Google/Meta click IDs and UTM parameters (`attribution.js`): retained in memory for the current page and carried from landing page to contact form through `sessionStorage` when available
- Meta Pixel PageView on public marketing pages and a deduplicated browser Lead after an Airtable-confirmed save
- phone-number formatting
- address autocomplete
- theme toggle

Shared Hugo partials also provide canonical URLs, Open Graph/Twitter metadata, schema.org JSON-LD, analytics markup, and the CSS/JS bundles.

## Special-Purpose Pages

- `/free-estimate/` — focused paid-campaign landing page with a minimal header, estimate form above the fold, paid-click attribution capture, and noindex metadata while it is used as an ad destination.
- `/jobs/` — static seasonal-installer job posting (`content/jobs/`, `layouts/jobs/single.html`). Information only: applications are collected via Indeed (the page's Apply button links to the public Indeed posting), so there is no form or backend handler; the page reuses gallery photos and standard site chrome. The site footer carries a "We're Hiring" badge linking here, and the page has its own OG share image (`static/images/og/jobs.jpg`) instead of the site default.
- `/thank-you/` — post-contact confirmation with next steps (`content/thank-you/`, custom layout).
- `/create-fix-request/` — native fix-request form (name, phone, fix type, description, camera/library photos) posting to `POST /fix-request`; `noindex`, excluded from the sitemap (`layouts/create-fix-request/`, `assets/js/fix-request.js`).
- `/new-customers/` — info page linked from the schedule-date text/email to new customers (what we need on install day, payment, contact, fix requests, trees/flags). Mirrors `services/email_templates/confirmation.html`; keep the two in sync. `noindex`, excluded from the sitemap, no Meta Pixel (`content/new-customers/index.md`, `layouts/new-customers/single.html`).
- **Contact form closed switch** — `params.contactFormClosed` in `hugo.toml`. When `true`, `/contact/` shows a "fully booked" notice and renders the form disabled (`layouts/contact/single.html`). It is a front-end switch only: the `/contact` POST handler and `/free-estimate/` are unaffected. Set to `false` and run `make build` to reopen.
- **Fix banner** — a strip above the header linking to `/create-fix-request/` on main pages. `baseof.html` renders `partials/fix-banner.html` using `[params.fixBanner]` in `hugo.toml` (`variant`: `classic` | `slim` | `twinkle` | `flicker`; `excludePaths` lists pages that omit it, e.g. contact, about, landing/utility pages). Styles: `assets/css/blocks/fix-banner.css`; animations respect `prefers-reduced-motion`. Active variant: `flicker` with a yellow deadline ribbon (`deadline`/`deadlineDate` in `[params.fixBanner]`; delete `deadline` to hide it).
- `/review/ — customer-facing Google review solicitation page for the annual review drawing (5 winners, $75 off install). Linked from the Fillout signup form; `noindex` and excluded from the sitemap since it is not organic-search content (`content/review/`, custom layout).

## Running the Production Server

```bash
make build-prod
go build -o tts-server .
./tts-server
```

The public Go listener runs on port `8000`. It serves `public/` and backend routes. When enabled, a second owner-only internal listener runs on `INTERNAL_PORT` (default `3001`). Deployment/service management details are in `SERVICES.md`.

### Server Features

- **Contact intake** (`/contact`) — accepts HTML form and JSON POSTs; validates fields, applies anti-spam checks, writes accepted leads to Airtable before acknowledging success, exposes an Airtable-confirmed signal (plus a shared Meta event ID) for browser conversion tracking, and sends a server-side Meta Conversions API Lead.
- **Payments** (`/pay`, `/stripe/webhook`) — Stripe Checkout and signed webhook handling.
- **Operational automations** (`/estimate/send`, `/confirmation/send`, `/oos/send`, `/full`, `/booked-season`, `/sold/sync`, `/invoice/create`) — authenticated email, CRM, CompanyCam, and invoicing workflows.
- **Analytics and observability** — first-party Umami proxy (`/analytics/*`), Meta Conversions API delivery (`services/meta.go`), Sentry error reporting, a bot/crawler dashboard (`/internal/bots`), and a synthetic Meta test-event tool (`/internal/meta-test`, internal listener).
- **Photo hosting** (`/photos/*`) — permanent serving of staged photos used in estimate emails.
- **Static-site middleware** — canonical `www` and legacy URL redirects, security headers, a Hugo-styled 404 response, and cache headers: one year immutable for CSS/JS/fonts, 30 days for images, and one hour for other responses.
