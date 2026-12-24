# Tis The Season KC — Backend Services Runbook

This document describes the Go backend that serves the public Hugo build and powers customer-facing and operational workflows. It covers the implemented routes, configuration, integrations, and deployment expectations.

For the site structure and local build workflow, see `README.md`. For agent working conventions, see `AGENTS.md`.

> This repository does **not** version a systemd unit or production secrets. The commands and paths below describe the expected VM deployment, which must be verified on the target host.

---

## Architecture and Code Map

The public Go server starts in `server.go`. It serves Hugo's generated `public/` directory, registers backend handlers from `services/`, and applies redirects, security headers, caching, markdown content negotiation for AI agents, bot tracking, Sentry recovery, and custom 404 handling.

```text
TTS/
├── server.go                       # Public server, middleware, route registration, internal listener
├── go.mod                          # Go module; includes Sentry SDK dependencies
├── .env.example                    # Environment-variable reference; never contains real secrets
├── services/
│   ├── config.go                   # Runtime config, bearer auth, status, error-email helper
│   ├── airtable.go                 # Customers and yearly-invoicing Airtable client
│   ├── airtable_retry.go           # Retry/backoff for Airtable proxy dial failures
│   ├── leads.go                    # Leads Airtable client and patch helpers
│   ├── checkout.go                 # GET /pay
│   ├── webhook.go                  # POST /stripe/webhook
│   ├── estimate.go                 # POST /estimate/send and GET /photos/*
│   ├── fix.go                      # POST /fix-request (Fix Tickets intake + photo staging)
│   ├── confirmation.go             # POST /confirmation/send
│   ├── oos.go                      # POST /oos/send
│   ├── full_area.go                # POST /full
│   ├── emailtest.go                # EMAIL_TEST_TO recipient override for customer emails
│   ├── sold_sync.go                # POST /sold/sync
│   ├── invoice.go                  # POST /invoice/create
│   ├── bottrack.go                 # Crawler logging and /internal/bots dashboard
│   ├── umamiproxy.go               # First-party /analytics/* proxy
│   ├── sentry.go                   # Sentry initialization and recovery middleware
│   └── email_templates/
│       ├── estimate.html
│       ├── confirmation.html
│       └── tts-logo.png
├── public/                         # Hugo build output served by the Go server
└── SERVICES.md                     # This runbook
```

## Listeners

- **Public listener:** `:8000`. Serves the static site and all public/backend routes.
- **Internal listener:** `INTERNAL_PORT`, default `:3001`; set `INTERNAL_PORT=0` to disable it. It exposes owner-only tools through the exe.dev VM proxy. Currently it offers `/internal/bots` without a bearer token; access is gated by exe.dev login.

The internal listener is not a replacement for route-level authorization on the public listener.

---

## Environment and Configuration

All runtime configuration comes from environment variables. Never hardcode secrets or commit an environment file containing real credentials.

`.env.example` is the versioned reference for variable names. The Go server reads its process environment directly; it does not parse `.env` files.

On the production VM, a typical systemd deployment uses an external root-readable-only `EnvironmentFile=`, for example `/etc/tts/secrets.env`, referenced by an externally managed `tts.service` unit. Verify the actual unit and paths before changing production configuration.

### Modes

`APP_ENV` selects Stripe mode:

| Value | Behavior |
|---|---|
| `dev` (default) | Uses the sandbox Stripe proxy and `*_DEV` configuration |
| `prod` | Uses the live Stripe proxy and `*_PROD` configuration |

Startup logs identify the selected mode. Do not switch modes casually: validate required webhook/product configuration first.

### Environment-variable Reference

| Variable | Purpose |
|---|---|
| `APP_ENV` | `dev` or `prod`; selects Stripe proxy and environment-specific values |
| `STRIPE_WEBHOOK_SECRET_DEV` / `STRIPE_WEBHOOK_SECRET_PROD` | Inbound Stripe webhook signature verification |
| `STRIPE_REVIEW_COUPON_ID` | Optional coupon applied for eligible review discounts |
| `STRIPE_INVOICE_PRODUCT_ID_DEV` / `STRIPE_INVOICE_PRODUCT_ID_PROD` | Stripe product used for invoice creation; the product's default price determines per-foot cost |
| `WEBHOOK_AUTH_KEY` | Required bearer token for internal automation routes and the public bot dashboard |
| `COMPANYCAM_BASE_URL` | Optional CompanyCam API base URL override; defaults to the exe.dev CompanyCam proxy |
| `COMPANYCAM_API_TOKEN` | Optional direct CompanyCam token for local/non-proxy development |
| `COMPANYCAM_USER_EMAIL` | Optional CompanyCam user identity header for direct/non-proxy development |
| `TEXTMAGIC_BASE_URL` | Optional TextMagic API base URL override; defaults to the exe.dev TextMagic proxy (`https://textmagic.int.exe.xyz/api/v2`), which injects credentials |
| `GMAIL_USER` | Optional SMTP authentication account; defaults to `GMAIL_SEND_AS` when unset |
| `GMAIL_SEND_AS` | SMTP envelope/from address and visible sender alias |
| `GMAIL_APP_PASSWORD` | Gmail App Password used for SMTP |
| `EMAIL_TEST_TO` | Optional test-recipient override; when set, all automated customer emails (estimate, confirmation, out-of-service, full-area) go to this address instead of the lead's email |
| `ERROR_EMAIL_TO` | Recipient for backend error alerts; defaults to `stetson@tts.lighting` |
| `SENTRY_DSN` | Optional Sentry DSN; unset disables Sentry reporting |
| `INTERNAL_PORT` | Internal owner-only listener port; defaults to `3001`, or `0` disables it |
| `META_PIXEL_ID` | Meta dataset / Pixel ID for the Conversions API (`1737341487496114`, "TTS Website"). Must match `params.metaPixelId` in `hugo.toml`, which embeds the public Pixel |
| `META_CAPI_ACCESS_TOKEN` | Server-only Meta Conversions API system-user token. Never placed in Hugo assets, Git, or logs. Both this and `META_PIXEL_ID` are required or CAPI stays disabled |
| `META_GRAPH_API_VERSION` | Optional explicit Graph API version for CAPI; defaults to `v25.0` |
| `META_TEST_EVENT_CODE` | Optional Events Manager test code applied to every CAPI event. Honored only when `APP_ENV` is not `prod`; in prod it is logged and ignored so real visitors are never tagged as test events. Use `/internal/meta-test` for production checks instead |
| `UMIAMI_URL` | Umami upstream URL; intentionally matches the spelling used by the code, defaults to `http://127.0.0.1:3000` |

Outbound Stripe and Airtable calls use exe.dev proxy integrations in the deployed environment, so Stripe API keys and Airtable PATs are not stored in this repository or expected as normal backend environment variables.

### Changing Configuration on a VM

1. Confirm the active systemd unit and environment-file path with `systemctl cat tts.service`.
2. Edit the external secret/config source, never this repository's `.env.example` with real values.
3. Restart the service and inspect logs:

```bash
sudo systemctl daemon-reload
sudo systemctl restart tts.service
journalctl -u tts.service -n 50 --no-pager
```

---

## Services

### Contact Intake

**Routes:** `GET|HEAD /contact`, `POST /contact`
**Code:** `server.go`

- `GET` and `HEAD` redirect to the canonical Hugo page at `/contact/`.
- `POST` accepts HTML form submissions and JSON submissions.
- The handler validates data, rate-limits by IP, rejects implausibly fast submissions, checks non-US traffic, records outcomes, and writes accepted leads to Airtable before acknowledging them as saved.
- Airtable-confirmed saves set `X-Lead-Saved: true` and `X-Meta-Event-Id: <id>`; `assets/js/form-submit.js` fires the Google Ads, Meta Pixel, and Umami conversion events only when the saved signal is present. Neutral responses for spam rejections intentionally omit both headers, and Airtable failures return a retryable error without a thank-you redirect.
- After the Airtable save the handler also sends a server-side Meta `Lead` through the Conversions API (see [Meta Pixel and Conversions API](#meta-pixel-and-conversions-api)). It runs in the background and never changes the form response.
- Both forms submit an allow-listed `_attribution` JSON snapshot (Google click IDs, Meta `fbclid`/`_fbc`/`_fbp`, UTMs, landing page). Opaque click and browser identifiers are retained in full; the human-readable UTM/path summary is capped separately. The handler stores those values plus the Meta event ID in the lead's Airtable `Tracking Metrics` field (`fldqlM7utGqqVnVa7`); the `Comments` field carries only the customer's own form notes. The paid landing page (`/free-estimate/`) additionally sets the Lead record's `Which Form` single select to `/free-estimate/ ads lander`. This enables later reconciliation of paid traffic with qualified and sold jobs.
- Lead source labeling: the exact printed van-QR combination (`utm_source=van`, `utm_medium=qr`, `utm_campaign=van_wrap` carried in the session attribution) maps the `Which Form` field to the literal option `QR Code` (`server.go` `leadSource`/`isVanQR`). The original UTMs remain in the lead's `Tracking Metrics` field via the attribution summary, so van leads stay distinguishable from future QR campaigns. Missing or mismatched tags never produce `QR Code`; ordinary, Google Ads, Meta, and non-van free-estimate leads keep their existing values.
- Standard HTML form posts redirect to `/thank-you/`; JavaScript-enhanced HTML requests receive a thank-you fragment; JSON clients receive JSON.

### Fix Request Intake

**Route:** `POST /fix-request` (multipart/form-data) — **Code:** `services/fix.go`; page: `layouts/create-fix-request/single.html`, `assets/js/fix-request.js`, `assets/css/blocks/fix-request.css`

- Replaces the old embedded Fillout form on `/create-fix-request/`. Creates a row in the Master Customer DB **Fix Tickets** table (`tblVqvNWOelGUyGII`): `Full Name`, `Type of Fix` (existing multi-select options only), `Phone`, `description`, `Photo`. `Status` defaults to `New Fix` in Airtable.
- Required: name, 10-digit phone, at least one fix type, description. Photos optional: up to 6, 10 MB each, sniffed as JPEG/PNG/WebP/HEIC (not trusted by extension).
- The exe.dev Airtable proxy cannot reach Airtable's `uploadAttachment` endpoint, so photos are written to `/var/lib/tts/photos/fix-<random>.<ext>` and attached by public URL (`https://tistheseasonkc.com/photos/...`); Airtable copies them into its own storage on save.
- **Photo cleanup:** a background job re-reads the ticket (immediately, then at 5 s, 30 s, 2 min, 5 min) and deletes the staged files once every attachment URL is Airtable-hosted. Files are deleted at once if validation or the Airtable save fails, and each submission sweeps any `fix-*` file older than 24 h as a safety net.
- **Customer link:** the handler looks up Customers by the 10-digit `non-formatted phone` formula field. One match → linked. Several (multiple properties on one phone) → narrowed by last name appearing in the submitted name, then by `Active Status = Active`. No phone match → exact first+last name match. Anything still ambiguous or a lookup error → ticket is saved **unlinked** for manual linking (the handler never guesses between customers). Name-only matches do not consider Active Status.
- **Spam controls:** hidden `website` honeypot, non-US IP rejection (fail-open, same ip-api lookup as `/contact`), and 5 submissions/IP/hour. Rejections return a neutral success response.
- The browser downsizes photos (2000 px, JPEG) before upload so phone-camera shots are fast on cellular. The file input uses `accept="image/*"` without `capture`, so phones offer both camera and library.
- fetch clients (`Accept: application/json`) get JSON and the page shows its `#fix-received` success panel; plain form posts redirect to `/create-fix-request/#fix-received`. Airtable save failures return 503 and email `ERROR_EMAIL_TO` with the submitted details.

### Airtable Clients

**Code:** `services/airtable.go`, `services/leads.go`

The backend has separate typed clients for the customer/yearly-invoicing data and the leads data. They support checkout/webhook state changes, lead lookups, photo metadata, sold-job sync, invoice-link updates, and coupon catalog lookups. Airtable requests use the exe.dev proxy integration in the deployed environment.

**Retry on proxy outages:** `services/airtable_retry.go` (`DoAirtable`) retries up to 3 times (250ms, 750ms, 1.5s backoff) when the proxy can't be dialed (e.g. `connect: connection refused` to 169.254.169.254, seen briefly on 2026-11-10). A failed dial means the request never left, so this is safe for POST/PATCH too; GETs also retry on 502/503/504. Used by the customer/leads clients, fix-ticket creation, and contact-form lead creation in `server.go`. Other failures are not retried.

The customer `Discount/Coupon` link points to a coupon catalog record in the Services table. Coupon catalog records use `Catalog Type = Coupon`, `Stripe TEST Coupon ID`, and `Stripe Coupon ID`; they are intentionally separate from the customer's `Products/Services` line-item links. The 2026 Google Review Drawing coupon is configured as a one-time $75 discount with a five-redemption cap in both Stripe modes. The payment handler selects the sandbox or live coupon based on `APP_ENV` and only applies it when `Review Discount?` is checked.

### Stripe Checkout
**Code:** `services/checkout.go`

The handler loads the customer and the Yearly Invoicing rows linked directly from that customer whose raw `Year` matches the customer’s raw `Invoice Build Year`. This deliberately avoids mutable view/formula/lookup filters and avoids scanning the full Yearly Invoicing table; Airtable list pagination is still followed for correctness. It prevents duplicate payment when the customer is already paid, creates a Stripe Checkout Session through the selected exe.dev proxy, and redirects to Stripe. Checkout prices and Adaptive Pricing are explicitly set to USD/off for every session, so a Stripe Dashboard default cannot localize the amount into a customer’s currency. If the customer's `Review Discount?` checkbox is set, the handler applies the linked environment-specific coupon from the customer's `Discount/Coupon` Services link. The legacy `STRIPE_REVIEW_COUPON_ID` remains an optional fallback when no linked coupon is configured. A coupon is applied once to the Checkout Session, not as a Yearly Invoicing line item.

### Stripe Webhook

**Route:** `POST /stripe/webhook`
**Code:** `services/webhook.go`

Receives `checkout.session.completed` for website Checkout payments and `payment_intent.succeeded` for successful manually-entered phone payments. It also receives `invoice.paid` (must be enabled on the Stripe endpoint) for hosted-invoice payments on Sold leads: the handler finds the 2026 Leads row by `stripeID` and sets `Paid?` = `Paid`. If several leads share the Stripe ID it narrows to Sold, unpaid leads with an invoice link; if that is still not exactly one, it changes nothing and sends an alert email so the right property is marked manually. Customers with no lead are ignored by `invoice.paid`. A `payment_intent.succeeded` for a Stripe customer that exists only in Leads (no Master Customers row) is logged and skipped rather than alerted, since `invoice.paid` covers it. It verifies the `Stripe-Signature` header with the mode-specific webhook secret, finds the customer through the Stripe customer ID, and marks the customer paid in Airtable. Both events can be emitted for a Checkout payment; applying the same paid update twice is safe.

The Stripe Dashboard endpoint must subscribe to both event types in the applicable mode.

Configure Stripe Dashboard endpoints for the actual deployed public hostname and mode. This is deployment state, not a repository guarantee.

### Payment Policy and Unexpected-charge Investigation

Customer payments must remain customer-initiated: customers open their payment link and confirm payment on Stripe's hosted page. Signup and reminder delivery are not authorization to charge a saved payment method.

- `services/checkout.go` explicitly uses `mode=payment` with one-time line items; it does not create subscriptions or request `setup_future_usage` for later off-session charges. Creating a Checkout Session is not itself payment confirmation.
- `services/invoice.go` explicitly uses `collection_method=send_invoice` and `auto_advance=false`, then finalizes the invoice to obtain the customer-facing payment URL. Do not change this to `charge_automatically`.
- Do not introduce subscription renewals, off-session payment confirmation, or automation that charges a saved card without an explicit change to this business policy. Dashboard actions and external automations are separate from this repository and must be audited separately if suspected.

For a reported unexpected charge, investigate read-only before changing billing or CRM state:

1. Retrieve the exact PaymentIntent from the appropriate Stripe mode, expanding `latest_charge`. Confirm its actual `customer`, amount/currency, creation time, status, invoice relationship, billing name, and wallet type. Do not assume the supplied customer ID owns the supplied payment ID.
2. Look up Checkout Sessions with `GET /v1/checkout/sessions?payment_intent=<id>`. Inspect the session's customer, mode, payment status, line items, and any subscription/invoice relationship. If there is an invoice or subscription, inspect its collection settings and event history rather than assuming Checkout initiated it.
3. Find the Airtable Customers record by the PaymentIntent's actual Stripe customer ID. Compare it with the reported Airtable record and invoice amount. Stripe display names can be stale, especially when properties or contacts change; distinguish customer identity from the charge's billing name. A billing name alone does not prove who authorized payment.
4. Correlate the Checkout Session and PaymentIntent IDs with `journalctl -u tts.service` and Stripe events. Server timestamps are UTC; convert explicitly to `America/Chicago` for customer discussions. Look for both `[checkout] session ... created` and `[webhook] marked paid` on the actual record. An unpaid *different* record does not establish that the webhook failed.
5. Separately list charges, invoices, and subscriptions (`status=all`) for the reported customer, following pagination. This distinguishes a misidentified payment from a real unexpected renewal or another payment. A missing Stripe `payment_link` object does not mean the customer never opened our `/pay` link, which creates a Checkout Session directly.
6. State what the evidence establishes and what remains unknown (for example, how the person obtained the link). Confirm property ownership/contact details before proposing customer renames, refunds, payment reassignment, or CRM paid-state changes. Keep private API responses and customer identifiers out of Git.

#### Periodic duplicate and contact audit

Run this read-only; obtaining an audit is not authorization to rename, unlink, detach payment methods, or delete customers.

- Page through live Stripe Customers and compare them with both Master Customers and the 2026 Leads table. Group exact case-insensitive emails and normalized names, then corroborate with phone, address, payment history, and the Airtable property. Shared family or business email addresses can legitimately represent several properties; an email match alone is not a duplicate to delete.
- Check both directions of the relationship: multiple Stripe customers for one person/property, and multiple Master Customers records sharing one Stripe customer ID. **The current webhook resolves a Stripe ID using `GetCustomerByStripeID` and takes the first Airtable match.** Shared IDs are therefore ambiguous for marking a particular property paid, even when the payer legitimately owns both properties. Preserve this finding for a separately authorized mapping/code fix; do not merge property records to hide it.
- Compare Stripe's name/email with the currently linked Airtable contact, including records whose property changed owners. Inspect the charge's billing name and `receipt_email` separately from the customer profile. A correct payment and paid flag can coexist with a receipt addressed to an outdated contact.
- For flagged records, inspect attached payment methods and defaults. Distinguish the saved method from the method used for a particular payment. A missing billing name does not prove card ownership; verify before detaching anything, and never relabel a previous owner's bank/card as the new owner's.
- Check subscription schedules, subscriptions (`status=all`), and invoice status/collection settings separately. A duplicate profile or saved card is not evidence of automatic billing. Historical paid/void automatic-collection invoices must not be reported as future scheduled charges.
- Reconcile this season's successful, non-fully-refunded charges to the linked paid flags; identify internal tests explicitly. Missing Stripe IDs or unpaid CRM rows need context before declaring a lost webhook or a duplicate charge.
- Keep raw exports and customer-specific reports outside the repository and the public web root, with owner-only filesystem permissions. Record snapshot time, pagination completeness, matching rules, and audit scope. Do not publish private customer reports through the public listener.

### Estimate Email and Photo Hosting

**Routes:** `POST /estimate/send`, `GET /photos/{filename}`
**Code:** `services/estimate.go`, `services/email_templates/estimate.html`

The authenticated estimate endpoint accepts `{"recordId":"rec..."}`, loads a lead from Airtable, downloads its photo attachments before their Airtable CDN URLs expire, writes permanent copies under `/var/lib/tts/photos/`, renders the estimate template, and sends it by Gmail SMTP. The photo route serves those staged copies at the public site hostname for use in the email.

### Booked-for-Season Email

**Route:** `POST /booked-season`
**Code:** `services/booked_season.go`

Authenticated (`WEBHOOK_AUTH_KEY` bearer) endpoint for an Airtable automation. Accepts `{"email":"…"}` and sends a fixed plain-text Gmail SMTP email (subject `Bad news......`: "We're booked for this season…", asking the lead to reach out in September/October next year, signed `🎄 'Tis the Season`). Replies with `data.recipient` and `data.subject`. Uses `resolveRecipient` (`EMAIL_TEST_TO`) and alerts on failure like the other email handlers. Airtable script: same as the `/full` script below but POST to `https://tistheseasonkc.com/booked-season` with body `{ email }`.

### Confirmation, Out-of-Service, and Full-Area Emails

**Routes:** `POST /confirmation/send`, `POST /oos/send`, `POST /full`
**Code:** `services/confirmation.go`, `services/oos.go`, `services/full_area.go`

The confirmation and out-of-service endpoints accept an Airtable record ID, fetch the lead, and send Gmail SMTP communication. The confirmation flow renders `services/email_templates/confirmation.html`; the out-of-service flow sends its existing plain-text notice. On success, `/oos/send` returns `{"success":true,"data":{"recipient":"…","subject":"Thanks for Contacting Us!"}}`, matching the Airtable script's recipient/subject logging. The separate `/full` endpoint accepts `firstName` and `email` from the “Full for This Area” Airtable automation and sends the full-area plain-text email.

Map the Airtable automation's first-name and email values to Run script inputs named `firstName` and `email`, and add `WEBHOOK_AUTH_KEY` as an Airtable secret. Use this script:

```js
const { firstName, email } = input.config();
const WEBHOOK_URL = "https://tistheseasonkc.com/full";
const WEBHOOK_AUTH_KEY = input.secret("WEBHOOK_AUTH_KEY");

if (!firstName || !email) {
    throw new Error("Missing firstName or email input");
}

const response = await fetch(WEBHOOK_URL, {
    method: "POST",
    headers: {
        "Content-Type": "application/json",
        "Authorization": `Bearer ${WEBHOOK_AUTH_KEY}`
    },
    body: JSON.stringify({ firstName, email })
});

const result = await response.json().catch(() => ({}));
if (!response.ok) {
    throw new Error(result.error || `Email request failed: HTTP ${response.status}`);
}

console.log("Full-area email sent successfully");
console.log(`Recipient: ${result.data.recipient}`);
console.log(`Subject: ${result.data.subject}`);
```

The handler sends the supplied full-area wording as `text/plain` and replies with `data.recipient` and `data.subject`. SMTP does not provide a message ID here.

All customer-facing email handlers (estimate, confirmation, oos, full-area) route the recipient through `resolveRecipient` (`services/emailtest.go`): when `EMAIL_TEST_TO` is set, mail is delivered to that address instead of the lead's email and the redirect is logged. Unset/empty means normal delivery.

These handlers alert on failures through `cfg.sendErrorEmail` (which wraps `CaptureMessage`) — the same alert path used by checkout/webhook/invoice/sold-sync. Photo-staging failures on estimates are non-fatal but still trigger an alert. Successful sends are logged with the recipient.

Because requests arrive through the exe.dev edge proxy (which can return transient `503 Service Unavailable` before the request reaches this VM — that response body carries a `trace:` id and `x-trace-id` header, and never appears in `journalctl`), the calling Airtable automation should retry on 5xx/network errors with a short backoff (e.g. 3 attempts, ~5 s apart) and surface the final `trace:` id if it still fails.

### Sold Sync

**Route:** `POST /sold/sync`
**Code:** `services/sold_sync.go`

An authenticated Airtable automation calls this after a lead is marked sold. The handler creates a CompanyCam project and uploads lead photos when a project ID is missing, creates a Stripe customer when needed, and writes resulting IDs back to Airtable. It then creates a TextMagic contact (first/last name, normalized US phone, email; not added to any list) via the `textmagic` proxy integration. TextMagic enforces unique phone numbers, and it auto-creates a contact named after the phone number when a customer texts in (or is texted) first. When the phone already has a contact, the handler looks it up: if it has no real name (blank or just the phone number) it is updated with first/last name and email (`textMagic: "updated"`); a contact that already has a name (retry, or entered by hand) is left alone (`"exists"`). The response reports `created`, `updated`, `exists`, `failed`, or `skipped: no phone`. TextMagic failures are non-fatal (an alert email is sent and CompanyCam/Stripe results are still returned). No Airtable field stores a TextMagic ID. Sync was added Nov 2026 and does not backfill earlier sold leads. It is designed to be idempotent: existing IDs are not recreated.

### Google booked installations

**Routes:** `POST /ads/google/booked`, `GET /ads/google/booked?recordId=rec...` (both require `Authorization: Bearer WEBHOOK_AUTH_KEY`).
**Code:** `services/google_bookings.go`.

A separate Airtable automation on `2026 Leads (forward)` triggers when Status is exactly Sold, Booked At is nonempty, and Google Booking Upload is empty. Pass the trigger record's Airtable record ID as Run script input `recordId`. Use the same protected webhook secret as the sold automation, named `exe-webhookAuthKey`; never put it in the URL or script text.

POST body is only `{"recordId":"rec..."}`. `{"recordId":"rec...","checkOnly":true}` performs a read-only local eligibility check (no queue, Google request, CRM write, invoices or messages). The server reads current Status, Booked At (`fldI4XfUgt8DxXzOl`) and Tracking Metrics (`fldqlM7utGqqVnVa7`). A non-Sold lead or missing standard Google click ID is Skipped. A missing/invalid booking date returns 422; no Created date/current-time fallback is invented. Existing matched rows are not automatically backfilled.

The callback saves a private 0600 outbox record before returning 202. It keeps `tts-booked-2026-<recordId>`, the immutable booking date, and the same retained GCLID across retries. Repeated callbacks return the existing delivery state. Google target is fixed to customer 8159232231, Secondary UPLOAD_CLICKS action 7883540386 (`TTS - Booked installation`). No customer contact information or conversion value is submitted. An absent value uses the action's configured $0 default; the acquisition target is not revenue.

The background minute worker submits queued jobs only when `GOOGLE_ADS_BOOKING_ENABLED=true`; false (default) accepts callbacks and updates Airtable delivery status but pauses all Google sends. Configuration also requires `GOOGLE_ADS_BOOKING_CREDENTIALS_FILE` (private authorized-user JSON with Data Manager refresh grant) and `GOOGLE_ADS_BOOKING_STATE_FILE` (default `/var/lib/tts/google-bookings.json`). These must remain outside the repository and public web root. One server process owns the outbox; do not run two production uploaders against this file. The process must have read/write access to its private state directory and read access to its credential file. Never remove the outbox to force a retry.

A successful ingestion response means Processing, not Processed. Diagnostics begin after 30 minutes and continue at 30-minute intervals. Final SUCCESS with one processed row becomes Processed; final errors become Failed with a Google reason. A destination-too-recent failure is requeued after six hours. Network errors, 401/429/5xx and CRM-read failures retry after 15 minutes with the same transaction/event. Other ingestion HTTP failures stop as Failed. A queued lead no longer Sold is Cancelled before any upload. Cancellation after successful upload requires manual review/retraction; it does not silently modify Google's existing record. BRAID-only leads are skipped because the current one-per-click action does not support them.

Airtable fields `Google Booking Upload` (`fldy9hhY3H0e3Ti9c`) and `Google Booking Upload Details` (`fldDLczv541bIHAiH`) receive Queued, Processing, Processed, Failed or Cancelled plus safe diagnostic codes/request ID/check timestamp. CRM status-write failure does not resend a Google conversion; the worker retries the status write separately. Only these two CRM fields are patched. Booked At, customer Status, invoice/payment fields and existing email workflows are untouched. The GET route exposes delivery status without GCLIDs or credentials. Processed confirms Google's ingestion result; conversion reporting may update later and should be independently checked before using bookings for bidding.

Deployment (Nov 2026): rollback binary `/home/exedev/tts-server.before-google-booking-9735ce7`; env lines live in `/etc/tts/secrets.env` (pre-change copy `secrets.env.before-google-booking-20261105`). Credentials go in `/etc/tts/google-ads-booking-oauth.json` (root, 0600, only `client_id`, `client_secret`, `refresh_token`). The Airtable single-record endpoint ignores `fields[]`, so the uploader reads the lead through a one-row filtered list query.

Operational checks: with sending paused, test authentication and `checkOnly`, enqueue a reviewed eligible lead only if desired, and verify 202 plus Queued/paused CRM state. After explicit approval, enable the flag and restart the existing service, then inspect `journalctl -u tts.service` and the two CRM fields. Do not change a customer's Status to test; existing Sold automations create invoices and send messages. Test the independent callback instead. Check failures before retrying terminal jobs; state files are private and include click IDs, so do not copy them into support logs or Git.

### Invoice Creation

**Route:** `POST /invoice/create`
**Code:** `services/invoice.go`

An authenticated Airtable automation calls this after sold sync. The handler verifies the lead has a Stripe customer and valid feet amount, gets the configured environment-specific Stripe product's default price, creates/finalizes a Stripe invoice, and stores the hosted invoice URL in Airtable. The Stripe product controls the unit price. Live (`STRIPE_INVOICE_PRODUCT_ID_PROD`) must be the first-year product `prod_Oo4XKQCqb6vKCY` ("1st Year Lighting Install - LED", $4.25/ft); it was previously misconfigured as the Re-Installation product ($2.25/ft) and Sold leads invoiced that way were voided and re-issued in Nov 2026.

### Bot Crawl Tracking

**Route:** `GET /internal/bots`
**Code:** `services/bottrack.go`

Middleware records known AI, search, and other crawler requests to `~/.local/share/tts/bot-crawls.jsonl`, including status code and requested path. The public route requires `Authorization: Bearer WEBHOOK_AUTH_KEY`. The internal listener exposes the same dashboard without bearer auth, relying on exe.dev VM-owner access control.

### Umami Analytics Proxy

**Routes:** `GET /analytics/script.js`, `POST /analytics/send`, `POST /analytics/api/send`
**Code:** `services/umamiproxy.go`

The public Go server proxies the self-hosted Umami tracker and collection endpoint to the configured local Umami upstream. This keeps browser tracking first-party while leaving the Umami dashboard itself private. The tracker script builds its collect URL from `data-host-url` + `/api/send`, producing `/analytics/api/send`; both that and the legacy `/analytics/send` path are proxied to Umami's `/api/send`. Unknown `/analytics/*` paths return 404.

**Google Ads conversion tracking:** The global Google tag (`AW-17686347200`) is loaded once in `layouts/partials/head.html`. `assets/js/form-submit.js` fires the Google Ads `Submit lead form` conversion (`AW-17686347200/utHpCODyheocEMD7wPFB`) only when `/contact` returns `X-Lead-Saved: true`, which the server sets after Airtable confirms lead creation. Phone calls from Google Ads are tracked separately through the Google Ads call asset/conversion action and do not use this website event.

#### Ad performance reviews

Reporting access is separate from website conversion tracking. Discover the VM's current integrations through `https://reflection.int.exe.xyz/integrations` rather than assuming an old integration name still works. The `google-ads` service-account integration mints a short-lived token with an empty-body `POST https://google-ads.int.exe.xyz/token`; use that token directly against Google's API, never print or persist it.

- **Access check, October 13, 2026:** token minting succeeded, but the token carried only `https://www.googleapis.com/auth/cloud-platform`. Google Ads returned HTTP 403 `ACCESS_TOKEN_SCOPE_INSUFFICIENT`. The required OAuth scope is `https://www.googleapis.com/auth/adwords`. The owner must correct the integration's mint scope before retrying; account/project authorization may need separate verification afterward. Do not claim current campaign metrics were retrieved when token minting alone succeeds.
- OAuth scopes are requested when a **new token is minted**, not enabled by adding Cloud IAM roles or changing the OAuth consent screen. The exe.dev mint endpoint ignores request bodies, so adding a `scope` parameter to its `POST /token` does not repair this connection. A separately scoped Cloud Shell token can test Google access, but does not change the VM integration. Scope configurability in the current exe.dev integration UI has not been verified; do not invent a field or CLI flag.
- Verify current Google API access requirements and supported versions against official documentation; historical developer-token application notes are not evidence of current access.
- Meta Pixel/CAPI configuration delivers conversion events; it does **not** provide Ads Manager reporting access. Use owner-supplied Meta exports unless a reporting integration is explicitly available.
- Use completed days in the ad account's reporting timezone. Request daily ad-set and period-total ad exports for Meta, with spend, results/result type, website leads, cost per result, reach, impressions, frequency, CPM, link clicks/CTR/CPC, landing-page views, attribution settings, and current budgets. Also verify the objective/performance goal, geography, and recent setting changes.
- Inspect the actual dates, included campaigns, scheduled end dates, and zero-delivery days before interpreting an export as current account performance. Delivery/status and last-edit fields may be current metadata repeated on historical daily rows, not a daily change log. Recalculate period CPL/CPC/CTR from additive totals; never average daily costs or sum daily reach to estimate unique period reach/frequency. `Using campaign budget` is not the budget amount, and a completed campaign's results do not establish that a separate current campaign is off.
- For Google, review campaign daily spend/conversions/CPL, budget, bidding, Search impression share, Search lost impression share (budget/rank), search terms, keywords, locations, and conversion actions before recommending more spend.
- Reconcile accepted leads against Airtable `Tracking Metrics`, creation time, and current `Status`. The form/page label alone does not establish the channel. Meta click IDs or CAPI delivery alone do not establish **paid** attribution, and platform-attributed conversions need not equal CRM leads created in the same period. Compare close rates only with the denominator and cohort age made explicit.
- Preserve private campaign history and reporting outside Git in `/home/exedev/google-ads-context.md`, `/home/exedev/google-ads-2026-data/`, and `/home/exedev/meta-ads-2026-data/`. Never put raw CRM exports, customer details, click IDs, or credentials in Git or the public web root. A review does not authorize campaign, budget, targeting, tracking, or CRM changes.

**Umami conversion tracking:** The contact form fires a sequence of Umami custom events so conversion goals and the Funnel report can measure engagement and drop-off:

| Event | Fired from | When |
|---|---|---|
| `free_estimate_view` | `assets/js/landing-tracking.js` | A visit to the paid `/free-estimate/` landing page; records UTM source when available. |
| `free_estimate_cta` (property: `placement`) | `assets/js/landing-tracking.js` | Clicks on the paid landing page's header or final estimate CTA. |
| `contact_form_start` | `assets/js/form-tracking.js` | First field focus |
| `contact_form_field` (property: `field`) | `assets/js/form-tracking.js` | Each field's first focus (once per field) |
| `contact_form_submit` | `assets/js/form-submit.js` | Airtable-confirmed lead creation (`X-Lead-Saved: true`) |

In the Umami dashboard, a goal of type "Custom event" with name `contact_form_submit` measures conversions. The Funnel report can chain `/free-estimate/` → `free_estimate_view` → `contact_form_start` → `contact_form_submit` to measure paid-landing engagement and conversion; the existing `/contact/` funnel remains useful for general site traffic. The Events → Properties tab and Breakdown report show which specific fields people reach.

The landing page sets the existing Airtable `Which Form` single-select field to `/free-estimate/ ads lander`. Session attribution (`assets/js/attribution.js`) runs on every page and holds the allow-listed `gclid`, `gbraid`, `wbraid`, `fbclid`, and standard UTM values in memory for the current page; it also writes them to `sessionStorage` for cross-page handoff when available. A URL that carries any of those keys **replaces** the stored/current attribution (never merges), so a new campaign visit cannot inherit identifiers from an earlier one. Pages without campaign parameters carry stored session values forward, so a visitor who lands on `/free-estimate/` and submits on `/contact/` keeps the landing attribution when storage works. If browser storage is unavailable, the landing-page submission still has its current-page attribution but it intentionally cannot persist through a navigation. At submit time the Pixel's complete `_fbc`/`_fbp` cookies (when present) and the form page path are added. Opaque identifiers are never clipped; only the human-readable UTM/path CRM summary is length-limited. The server writes the allow-listed values and the Meta event ID into the lead's Airtable `Tracking Metrics` field. This supports manual campaign/lead-quality reconciliation now and preserves identifiers needed for later offline-conversion import workflows.

### Meta Pixel and Conversions API

**Code:** `services/meta.go`, `server.go` (`metaLeadEvent`, `deliverMetaLead`), `layouts/partials/meta-pixel.html`, `assets/js/form-submit.js`, `assets/js/attribution.js`
**Dataset:** `1737341487496114` ("TTS Website"), ad account `1432154495518650`

Browser side:

- `layouts/partials/meta-pixel.html` (included by `analytics.html`) loads the Pixel and fires `PageView` when `params.metaPixelId` is set in `hugo.toml`. It is omitted on the 404 page and on pages whose front matter sets `tracking.metaPixel: false` (`/payment-success/`, `/create-fix-request/`, `/review/`, `/new-customers/`). Internal tools on the Go listeners never include it.
- `form-submit.js` fires `fbq('track', 'Lead', {}, { eventID })` only when `/contact` returned `X-Lead-Saved: true`, using the server's `X-Meta-Event-Id`. No customer data is attached to the browser event. Loading `/thank-you/` never fires a Lead.
- If the Pixel script is blocked, the form still works and the server event is the only one Meta receives.

Server side (`POST /contact`, after Airtable confirms the save):

- One `Lead` event with `event_id` (the same ID returned to the browser), the actual save time, `event_source_url` (canonical host + referring page path, falling back to the attribution's `page`, then `/contact/`), and `action_source: website`.
- `user_data`: email and phone normalized per Meta's rules (trimmed/lowercased email; digits-only phone with `1` country code) and SHA-256 hashed; `client_ip_address`, `client_user_agent`, `fbc`, `fbp` unhashed. `fbc`/`fbp` come from the request's `_fbc`/`_fbp` cookies first, then the complete attribution snapshot, then — for `fbc` only — `fb.1.<landingMs>.<fbclid>` built from a real `fbclid` the visitor arrived with. No click ID is ever synthesized. Inquiry text, quote details, and addresses are never sent (no `custom_data`).
- Delivery uses a 5 s HTTP timeout with one retry on transport/5xx errors (same event ID), a 12 s overall bound, and logs only `event_id` plus a sanitized Meta error (token redacted). Failures never affect the saved lead or the form response. There is no persistent queue: an event that fails both attempts is lost from Meta reporting but remains reconcilable via the `Meta event ID` line in the Airtable `Tracking Metrics` field.
- Missing `META_PIXEL_ID`/`META_CAPI_ACCESS_TOKEN` disables CAPI; lead intake is unaffected.

Deduplication: Meta matches browser and server events on `event_name` + `event_id`. Both channels send `Lead` with the same `tts-lead-…` ID.

Verification without real leads: on the internal listener, `GET /internal/meta-test` (no bearer token; exe.dev-gated) sends one synthetic server Lead tagged with a required `TEST…` code from Events Manager → Test events and renders a page that fires the matching browser Lead with the same ID. Expect a Server row and a Browser row with one marked deduplicated. Keep the Events Manager Test events tab open in the same browser so the browser event is labelled as a test. Booking/status conversions and offline conversion uploads are not implemented.

### AEO / Markdown Content Negotiation

**Routes:** all page paths (e.g., `/about/`, `/faq/`, `/service-areas/lees-summit/northpark-village/`)
**Code:** `server.go` (`markdownNegotiationMiddleware`), `layouts/partials/markdown-page.html`, `layouts/_default/*.md`

Hugo generates both HTML and Markdown versions of every page. The Go server's `markdownNegotiationMiddleware` serves the markdown version when a client sends `Accept: text/markdown`, enabling AI agents that support content negotiation to pull clean markdown instead of parsing HTML. Markdown files are also accessible directly at `{path}/index.md`.

Every response includes a `Link: </llms.txt>; rel="describedby"; type="text/markdown"` header advertising the site's `llms.txt` file. Each HTML page also includes `<link rel="alternate" type="text/markdown">` in its `<head>` pointing to the corresponding markdown file.

The `llms.txt` file at `/llms.txt` (served from `static/llms.txt`) provides a human- and machine-readable summary of the site's content, services, service areas, and important page URLs.

### Sentry and Status

**Routes:** `GET /status`
**Code:** `services/sentry.go`, `services/config.go`

`SENTRY_DSN` enables panic recovery and backend error reporting; unset means the Sentry integration is a no-op. `/status` returns a simple health response and selected Stripe mode/proxy information. Treat it as operational metadata, not a public customer page.

---

## Route Map

| Method | Path | Authentication / audience |
|---|---|---|
| `GET`, `HEAD` | `/contact` | Public; redirects to `/contact/` |
| `POST` | `/contact` | Public contact intake |
| `POST` | `/fix-request` | Public fix-request intake (multipart) |
| `GET` | `/pay` | Public customer checkout |
| `POST` | `/stripe/webhook` | Stripe signature required |
| `GET` | `/status` | Public operational status |
| `POST` | `/estimate/send` | Bearer token required |
| `POST` | `/confirmation/send` | Bearer token required |
| `POST` | `/oos/send` | Bearer token required |
| `POST` | `/full` | Bearer token required |
| `POST` | `/sold/sync` | Bearer token required |
| `POST` | `/invoice/create` | Bearer token required |
| `POST`, `GET` | `/ads/google/booked` | Bearer token required; queue/check delivery status |
| `GET` | `/photos/{filename}` | Public permanent email-photo URLs |
| `GET` | `/internal/bots` | Bearer token on public listener; no bearer token on internal listener |
| `GET` | `/internal/meta-test` | Internal listener only; synthetic Meta Lead test (requires `?code=TEST…`) |
| `GET` | `/analytics/script.js` | Public Umami script proxy |
| `POST` | `/analytics/send` | Public Umami collection proxy (legacy path) |
| `POST` | `/analytics/api/send` | Public Umami collection proxy (tracker default) |

The static Hugo site is the public catch-all and must remain registered after specific routes.

---

## Build, Test, and Service Management

The Makefile runs Hugo tasks only:

```bash
make dev          # Hugo development server on :1313
make build        # Hugo build to public/
make build-prod   # Minified production Hugo build to public/
make clean        # Removes Hugo generated artifacts
```

Build and test the backend separately:

```bash
go test ./...
node --test assets/js/attribution_test.js
go build -o tts-server .
```

Typical VM commands, after verifying the service name:

```bash
sudo systemctl status tts.service
sudo journalctl -u tts.service -f
make build-prod && go build -o tts-server .
sudo systemctl restart tts.service
```

## Seasonal Startup Checklist

```text
□ Confirm the Hugo build and Go binary are current
□ Confirm the service is running and logs are clean
□ Verify APP_ENV is correct before customer traffic
□ Verify the matching Stripe webhook secret and invoice product are configured
□ Confirm the Stripe webhook endpoint subscribes to `checkout.session.completed` and `payment_intent.succeeded`
□ Make a controlled payment/webhook test in the intended mode
□ Check Airtable schemas and automations for seasonal changes
□ Verify Gmail sender/authentication and CompanyCam integration
□ Verify Sentry, Umami, and the internal bot dashboard as applicable
□ Rotate credentials that are due for rotation
```

## Deployment Notes and Follow-up Work

Live operational status belongs in deployment tickets or the VM's runbook, not as permanent implementation claims in this file. Before a season or release, verify:

- Stripe Dashboard webhook URLs for the actual public hostname.
- Airtable automations that call estimate, confirmation, out-of-service, sold-sync, and invoice endpoints.
- Gmail sender/account configuration (`GMAIL_USER`, `GMAIL_SEND_AS`, and app password).
- CompanyCam proxy/direct credentials as applicable.
- DNS and any external payment hostname configuration.

## Holiday close (fix requests)

`params.fixFormClosed = true` in `hugo.toml` shows a "closed for the holidays" card on `/create-fix-request/` with the form disabled,
turns the site banner into "Merry Christmas", and makes `POST /fix-request` return 503 (the handler looks for `data-fix-closed` in the built page).
Reopen: set it to `false` and run `make build`.
