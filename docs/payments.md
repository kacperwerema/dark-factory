---
title: "Payments kit"
order: 46
---

# Payments kit

A project that sells something uses the **payments kit**: one provider-neutral interface for checkouts (one-off and subscription), webhooks turned into neutral events, refunds, payment lookups and an invoice hook. It has two providers: the **stand-in**, which takes no money and needs no account, and [**Przelewy24**](#przelewy24), on its sandbox only. Another one (Stripe, Paddle, Tpay; research report o-20261120-193a) is one adapter plus config, and the app doesn't change.

## Where it lives and why

The kit is a **small service the project runs beside its app**, `payments-kit serve`. The app talks to it over local HTTP with JSON. The projects are built on different stacks (a TypeScript/Node PWA, a Godot game, others), so:

- **A service, not a library per stack.** Any stack can call HTTP, so each provider adapter is written and tested once, not once per language. Provider keys stay in the kit's process, and the app never reads a provider's webhook format: it gets one event shape, signed one way.
- **Not code copied into each project.** A copy per project would miss every later fix.
- **The code:** `internal/payments` (the interface, the types, the service), `internal/payments/standin` (the stand-in provider), `internal/payments/przelewy24` (the Przelewy24 adapter), `internal/payments/paymentstest` (the contract every adapter passes) and `cmd/payments-kit` (the binary). It uses the standard library, yaml and one leaf helper (`internal/jsonfile`, the repo's atomic JSON write), so it can move to a repository of its own with that helper copied along. The owner picks its licence before any live payment.

**Per project, never in the kit:** products, prices (VAT-inclusive per country), the orders and what a payment unlocks (entitlements), terms (regulamin), the privacy text, the success and cancel pages, and the invoice text. The kit only reports what happened. The 14-day withdrawal *flow* (waiver record, confirmation message, withdrawal and cancel pages) is in the kit; its *wording* is the project's reviewed text pack ([Consent, withdrawal and cancel](#consent-withdrawal-and-cancel)).

Store purchases (App Store, Google Play) are outside the kit: the store is the merchant there.

## Enable it in a project

1. Build it: `go install github.com/kacperwerema/dark-factory/cmd/payments-kit@latest`, or `go build -o payments-kit ./cmd/payments-kit` in this repo (`make install` builds only issue-cli and issue-viewer).
2. Write `payments.yaml` in the project (shape below) with `provider: standin`.
3. Create the secrets the config names (`env:` variables, or Keychain items: `security add-generic-password -s <service> -a <account> -w`, typed by the owner).
4. `payments-kit check -config payments.yaml` lists each problem and each secret as set or missing, never its value.
5. `payments-kit serve -config payments.yaml`, and the app calls it.

A project with a Sales department reaches the kit through two connectors (below, [From a department](#from-a-department)); the Sales template's [When you start charging](departments.md#when-you-start-charging) block is the process: every checkout, price change and refund passes an `owner_only` gate. Installing the kit into a project's own tree is a later step.

### Config

```yaml
provider: standin          # an adapter's registered name: payments-kit providers
mode: sandbox              # live is the owner's switch; the stand-in refuses it
listen: 127.0.0.1:8787     # the default
public_url: http://127.0.0.1:8787     # where buyers and the provider's webhooks reach the kit
events_url: http://127.0.0.1:3000/api/payments/events   # the app's endpoint for events
state_dir: .payments       # handled.jsonl and invoices/, relative to this file
invoice: record            # none (default) | record
secrets:                   # references only: env:<VAR> or keychain:<service>[/<account>]
  api_token: env:PAYMENTS_API_TOKEN            # the app's bearer token for the kit
  read_token: keychain:orchard-payments-read   # optional: a bearer for the read routes only
  events_secret: keychain:orchard-payments-events   # signs every event the kit sends the app
provider_settings:
  webhook_secret: keychain:orchard-standin-webhook  # the provider's webhook signing secret
  decline_amount: "666"    # stand-in only: a checkout of exactly this total is declined
  renewals: app            # stand-in only: provider (default) or app (the kit renews)
renewals:                  # only when the kit renews (see Renewals)
  retry_days: [3, 6]       # days after the first try
  grace_days: 9            # days after the first try it becomes unpaid; 27 at most
```

A value where a reference belongs is refused (`not env:<VAR> or keychain:<service>: it looks like a secret value`), with the same rule as [connectors](departments.md#secrets). An unknown key is refused too, so a typo doesn't pass silently as a default.

**`mode:` is the sandbox/live switch**, and only the owner flips it. `payments-kit check` prints it on its first line (`mode: sandbox (no money moves)` or `mode: live (real money)`). `mode: live` wants:

- `https` for `public_url` and `events_url` off this machine;
- every secret, the kit's and the provider's, as a `keychain:` reference: an `env:` one is refused in live ("live keys are Keychain items the owner created, separate from the sandbox ones"), since an environment variable is whatever the shell that started the kit says;
- an adapter with a live side: the stand-in has none and refuses live, and Przelewy24 refuses it until the owner's step.

In any mode `read_token`, when set, must be a different reference from `api_token`.

## The API

Every `/v1/` route except the webhook needs `Authorization: Bearer <api_token>`; the read routes, `GET /v1/payments/<id>`, `GET /v1/subscriptions/<id>` and `GET /v1/provider`, also take the `read_token`. The read token on any other route gets 403 (`this is the read token: checkouts, refunds and cancels need the api token`). Bodies are JSON, and an unknown field is refused, so no card number can be passed in.

| Route | Does |
|---|---|
| `POST /v1/checkouts` | opens a hosted checkout and answers `{id, url, payment_id, subscription_id?, expires_at}`: send the buyer to `url`. A total over 100 000 000 minor units (1 000 000.00 PLN) is refused |
| `GET /v1/payments/<id>` | a payment's state: `pending`, `paid`, `failed`, `refunded`, `partially_refunded` |
| `POST /v1/payments/<id>/refunds` | `{amount?, reason?, idempotency_key?}`: all that is left (no `amount`) or part. A refund over what is left is refused (422) |
| `GET /v1/subscriptions/<id>` | a subscription the kit renews: state, `paid_until`, `next_charge_at`, `grace_until`, `mandate`, `consent_id`, `end_reason` (404 when the provider renews) |
| `POST /v1/subscriptions/<id>/cancel` | stops a subscription: the kit's own schedule first when it renews, then at the provider |
| `GET /v1/provider` | the adapter's name and capabilities (methods, modes, currencies, refunds, merchant of record) |
| `POST /v1/webhooks/<provider>` | the provider's webhooks (no bearer token, the provider's signature instead) |
| `GET /healthz` | `{"status":"ok"}` |

A checkout request:

```json
{
  "mode": "one_off",
  "items": [{"name": "Meal plan, 1 month", "quantity": 1, "unit_price": {"amount": 2900, "currency": "PLN"}}],
  "methods": ["blik", "card", "pay_by_link"],
  "customer": {"email": "buyer@example.com", "country": "PL"},
  "reference": "order-1042",
  "success_url": "https://app.example/paid",
  "cancel_url": "https://app.example/cart",
  "idempotency_key": "order-1042-try-1"
}
```

- **Amounts** are integers in minor units (2900 = 29.00 PLN) with an ISO 4217 currency. There is no float anywhere. One checkout has one currency.
- **Methods** have the same names for every provider: `card`, `blik`, `pay_by_link`, `bank_transfer`, `wallet` (Apple Pay, Google Pay). Leave the list out to offer every method the provider has. A method, mode or currency the provider doesn't offer is refused (422), never dropped silently.
- **Subscriptions:** `"mode": "subscription", "interval": "month" | "year"`. The provider holds the schedule, or the kit does ([Renewals](#renewals)); either way the app gets `subscription.renewed`.
- **`reference`** is the app's own order id, and every event carries it back.

## From a department

The kit's own commands call a running kit, so an agent never builds HTTP by hand. The bearer comes from `$PAYMENTS_TOKEN`, the kit from `-url`, `$PAYMENTS_KIT_URL` or `http://127.0.0.1:8787`; the answer is the kit's JSON, and a refusal prints the kit's message and exits 1:

| Command | Token | Does |
|---|---|---|
| `payments-kit payment <payment-id>` | read | a payment's state, amount and what is refunded |
| `payments-kit subscription <subscription-id>` | read | a subscription the kit renews: state, next charge, mandate |
| `payments-kit provider` | read | the provider's name and capabilities |
| `payments-kit refund <payment-id> --idempotency-key <key> [--amount <minor units>] [--reason "..."]` | api | refunds all that is left, or `--amount` of it; the key is required, and the same key never refunds twice |

The Sales template ([Sales (B2C)](departments.md#sales-b2c)) writes two connectors that run them into the department's entry, commented out, beside its other examples:

- **`payments`**: `kind: tool`, `command: payments-kit`, `PAYMENTS_TOKEN: keychain:payments-read-token`, `check: payments-kit check -config payments.yaml`, `sends: false`. Lookups: `issue-cli connector exec sales/payments -- payment <payment-id>`.
- **`payments-refund`**: the same with `PAYMENTS_TOKEN: keychain:payments-api-token`, `sends: true` and `needs_approved_output: true`, so `connector exec` refuses it until the owner approved the refund issue's newest output, on top of the `owner_only` gate into publish. Only a refund's publish step uses it: `issue-cli connector exec sales/payments-refund -- refund <payment-id> --amount <approved> --idempotency-key <slug>`.

To turn them on: install the kit, write the product's `payments.yaml` with `api_token: keychain:payments-api-token` and `read_token: keychain:payments-read-token`, create both Keychain items (`security add-generic-password -s payments-api-token -a "$USER" -w`, the value typed by the owner), edit `-config` in each `check:` to the file's path, and uncomment the two entries with the [When you start charging](departments.md#when-you-start-charging) block. A command run without `$PAYMENTS_TOKEN` names the connector to run it through; a refund with the read token names `sales/payments-refund`.

The partners catalog lists the kit as the `payments` slot's default (`issue-cli department partners --slot payments`), with its licence: the kit is in this repository under its PolyForm Noncommercial licence until it moves to a repository of its own under a licence the owner picks before any live payment.

## The events

The kit POSTs each event to `events_url` as JSON, once:

| `type` | When | Carries |
|---|---|---|
| `payment.paid` | a one-off payment, or a subscription's first payment, succeeded | `payment` (with `method`), `subscription` for a subscription, `invoice` when the hook issued one |
| `payment.failed` | the payment was declined or failed | `payment` with `failure_reason` |
| `payment.refunded` | a refund went through, in part or in full | `payment` (state `partially_refunded` or `refunded`), `refund`; `confirmation` (a refund receipt) with the consent flow on |
| `subscription.renewed` | the next period was charged, by the provider or the kit | the new `payment`, `subscription`, `invoice` |
| `subscription.cancelled` | the subscription stopped (the app cancelled it, the buyer did on the kit's cancel page or at the provider) | `subscription`, `confirmation` (a cancellation receipt) with the consent flow on |
| `subscription.past_due` | a renewal the kit started failed (kit renewals only) | `payment` with `failure_reason`; `subscription` with `next_charge_at` (the retry, absent after the last or when it would fall past the grace) and `grace_until` |
| `subscription.unresolved` | a renewal the kit started is still neither paid nor failed at the provider 72 hours after it was sent; nothing more is charged for its period (kit renewals only) | `payment` (state `pending`, when the provider gave it an id); `subscription` (state `past_due`) with `unresolved_since` (when the charge was sent) and `grace_until` |
| `subscription.unpaid` | the retries and grace ran out (a charge still unresolved at the grace's end too), or the mandate expired; never charged again (kit renewals only) | `subscription` with `end_reason` `payment_failed`, `payment_unresolved` or `mandate_expired` |
| `withdrawal.requested` | the buyer confirmed a withdrawal on the kit's page (consent flow only; sent by the kit, not the provider) | `payment`, `withdrawal`, `confirmation` (the receipt) |

Every event has `id` (the provider's event id, or the kit's own, starting `kit-`), `provider`, `occurred` and `reference`. Treat the event as the fact: grant or remove access when it arrives, not when the buyer comes back to `success_url`.

**Answer 2xx only once the event is stored.** The kit acknowledges the provider's webhook only after the app answered 2xx. If the app is down or answers 500, the provider retries and the kit sends the event again. Once the app has accepted an event, a repeated webhook (a retry, a duplicate, the same webhook ten times at once, or one arriving after a restart of the kit) is not sent again (`<state_dir>/handled.jsonl`).

### Checking the kit's signature

Each delivery has `Payments-Kit-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256(events_secret, "<t>.<raw body>")>` and `Payments-Kit-Event-Id: <provider>/<id>`. Refuse a delivery whose signature doesn't match, whose `t` is more than 5 minutes from now, or that you already took: the same event (`provider` and `id` from the signed body; the `Payments-Kit-Event-Id` header is not signed) with the same `t`. The 5-minute window alone lets a captured request be sent again inside it. Each attempt the kit makes is signed at a later `t` than the one before, so its retry after a non-2xx is never taken for a replay. In TypeScript (Node):

```ts
import { createHmac, timingSafeEqual } from "node:crypto";

const seen = new Map<string, number>(); // "<provider>/<id>@<t>" -> t, for the window only

export function verifyKitEvent(secret: string, header: string, rawBody: string, now = Date.now()): boolean {
  const parts = Object.fromEntries(header.split(",").map((p) => p.trim().split("=", 2)));
  const t = Number(parts.t);
  if (!parts.v1 || !Number.isFinite(t) || Math.abs(now / 1000 - t) > 300) return false;
  const want = createHmac("sha256", secret).update(`${parts.t}.${rawBody}`).digest();
  const got = Buffer.from(parts.v1, "hex");
  if (got.length !== want.length || !timingSafeEqual(got, want)) return false;
  const { id, provider } = JSON.parse(rawBody);
  if (!id) return false;
  for (const [k, at] of seen) if (at < now / 1000 - 300) seen.delete(k);
  const key = `${provider}/${id}@${parts.t}`;
  if (seen.has(key)) return false; // a replay inside the window
  seen.set(key, t);
  return true;
}
```

Hash the raw body as it arrived, before parsing it. In Go: one `v := payments.NewVerifier(secret)` for the app, then `v.Verify(header, body, time.Now())` on each delivery; a replay is `payments.ErrReplay`, which is also `payments.ErrSignature`. It remembers at most 65536 deliveries from the last 5 minutes and refuses more (the kit retries them). `payments.Verify(secret, header, body, now)` is the check without the memory.

**What the app still does:** the replay memory is the process's (a restart forgets it, and two app processes each have their own), and the kit sends an event again when it didn't see your 2xx, under a new `t`. So store each event by its `id` and handle one `id` once, which the 2xx rule above already asks.

## Consent, withdrawal and cancel

**Placeholder wording, pending the owner's lawyer's review: no live use until then.** The kit's built-in text pack says `placeholder: true`, every page built from it shows a placeholder banner, every message carries `"placeholder": true`, and `mode: live` refuses it.

The consent flow is the consumer-law part of a checkout for digital content, built once so every project selling to consumers reuses it. Turn it on with a `consent:` block in `payments.yaml`; without one the kit behaves as before.

```yaml
consent:
  required: true              # a checkout without a consent record is refused (422)
  texts: consent-texts.yaml   # the project's reviewed pack; the built-in placeholder pack if left out
  lang: pl                    # default language: pl or en (the pack's langs)
  withdrawal_days: 14         # 14 or more
  timezone: Europe/Warsaw     # where the buyer's times are shown; by lang if left out (pl: Europe/Warsaw, else UTC)
```

1. **Waiver checkbox.** `GET /v1/consent/texts?lang=pl` (the read token is enough) answers the pack's `version`, `placeholder`, `waiver_checkbox`, `withdraw_button` and `cancel_button`. The app's checkout page shows `waiver_checkbox` **unticked** and sends what the buyer chose with the checkout: `"consent": {"waiver": true, "text_version": "<version>", "lang": "pl"}`. With `required: true` a checkout without `consent`, or with another `text_version`, is refused (422, naming the texts route), and so is a `consent` sent to a kit with no `consent:` block. The kit keeps the record, the exact text shown, the answer and the time, in `<state_dir>/consents/` (0600), and the checkout answers `withdraw_url` (and `cancel_subscription_url` for a subscription): the buyer's signed links, for the app's account page. A buyer who leaves it unticked keeps the 14-day right (Directive 2011/83, art. 16(m)).
2. **Confirmation email.** On `payment.paid` for such a checkout the event carries `consent` (with `paid_at` and the `deadline`) and `confirmation: {kind: "order_confirmation", to, subject, text, lang, placeholder}`: the order, amount and date, the confirmation of the waiver (or the 14-day right with its deadline), the withdrawal link and, for a subscription, the cancel link (the confirmation on a durable medium, art. 8(7)). **The kit has no mailer: the app sends it.** A copy of every message is kept in `<state_dir>/messages/`.
3. **Withdrawal button, two steps** (Directive 2023/2673, art. 11a). `withdraw_url` opens a page with the order and one button, **"Odstąp od umowy tutaj"** ("Withdraw from contract here"). It leads to a form (name, email, the contract filled in) whose only button is **"Potwierdź odstąpienie od umowy"** ("Confirm withdrawal"). The two GET steps record nothing; only the form's POST records the statement (`<state_dir>/withdrawals/`), with its time, and sends `withdrawal.requested` once, carrying `withdrawal: {requested_at, name, email, deadline, waiver}` and the receipt the trader sends without undue delay (art. 11a(4)) as `confirmation`. A second press shows the first receipt; if the app is down the statement's time is kept and the next press delivers it. After the deadline the page says the period ended and the POST is refused (410). A buyer who ticked the waiver can still submit: `waiver: true` is on the event and the app decides, by its lawyer's rule. **The kit never refunds by itself**: the app refunds through `POST /v1/payments/<id>/refunds`, or Sales through `sales/payments-refund` and its owner gate.
. **Refund receipt.** Every `payment.refunded` for a payment with a consent record (a renewal's payment finds its subscription's) carries `confirmation: {kind: "refund_receipt", ...}`: the amount refunded, the order, its date and amount, when the refund was made, and that the money goes back the way the buyer paid. The app sends it; without it a buyer whose subscription the app cancels after a refund gets only the cancellation receipt. The keys `refund_receipt_subject` and `refund_receipt_body` (placeholders `{refund_amount}`, `{refunded_at}`) came after the first packs were reviewed, so a pack may leave them out: its refund receipt then uses the built-in wording and says `"placeholder": true`, and `payments-kit check` prints `consent: texts lack <lang>.<key>`. Add them to the reviewed pack.

**Times are the buyer's.** Every time and day in the messages and pages (`{requested_at}`, `{refunded_at}`, `{date}`, `{deadline}`) is shown in `consent: timezone:` (an IANA name; `check` prints `times in <zone>`), Europe/Warsaw for `lang: pl` when left out, UTC for other languages: "2026-12-05 14:54 CET", not "13:54 UTC". The records under `<state_dir>` stay in UTC.

The links are signed with a key derived from `events_secret`; a wrong or missing signature is 404, so payment ids can't be walked.

**The text pack.** The built-in one is `internal/payments/consent_texts.yaml` (Polish and English). A project copies it, has the lawyer review it, and names its copy in `consent: texts:` with a version of its own, `placeholder: false`, `reviewed_by` and `reviewed_on` (a pack with `placeholder: false` and no reviewer is refused). Every language needs every key; `payments-kit check` prints `consent: on, texts <version> (…)` with the pack's placeholder or review state. One lawyer pass on one reusable pack serves every project (report o-20261120-193a, owner choice 6).

**The law, as of 2026-11-22.** The EU withdrawal button (Directive 2023/2673, art. 11a) applies from 2026-06-19. Poland has not transposed it: the bill is UC169 (Ministry of Finance, amending the consumer-rights act; RCL 12414453), open and not yet adopted by the Council of Ministers. It went to consultation in September 2026; Poland's start date is not fixed yet, mid-2027 at the earliest. Sejm print 2799 is **not** the bill: it is the greenwashing act (Dz.U. 2026 poz. 1353), unrelated to withdrawal (corrects report o-20261121-cc40; see o-20261121-bd2c). The kit builds the two-step button now anyway: it is cheap and the law is coming. A separate "cancel subscription button" rule was not verified. **Re-check on 2027-04-01**: the RCL page and the Sejm API for a UC169 print, whether it passed, its button wording, and whether it changes any step here.

**The app's duty: the link in the purchase interface.** Under the draft the withdraw link must be shown in the app's purchase interface (the order page or account view), always and clearly visible, for the whole withdrawal period. The kit can't do that: it answers `withdraw_url`, and the app shows it. The signed link in the account and in the confirmation mail alone is not enough under the draft.

**Not built: partial withdrawal.** Partial withdrawal (chosen items of a basket) is not built. A withdrawal covers the whole contract; the form's contract field is fixed and read-only.

**The form names the receipt channel.** The withdraw form's intro says the receipt confirmation goes to the email the buyer gives (`withdraw_form_intro`), and `TestWithdrawalTwoStep` checks it. A pack the project's lawyer reviews must keep this sentence: the receipt-confirmation channel is the email.

## Renewals

Who starts a subscription's next charge differs per provider (`capabilities.renewals` in `GET /v1/provider`; `payments-kit check` prints it). Read 2026-11-24:

| Provider | Who starts a renewal | Source |
|---|---|---|
| Przelewy24, recurring BLIK | the merchant ("Merchant is the payment initiator"): the kit | [P24 extended docs](https://developers.przelewy24.pl/extended/index.php?en=), "What is BLIK recurring payment?" |
| Przelewy24, card | the merchant (`card/charge`, no customer participation): the kit | [P24 docs](https://developers.przelewy24.pl/index.php?en=), "How to handle payments without customer participation" |
| Tpay, recurring BLIK | the merchant ("a separate transaction each time"): the kit | [Tpay BLIK](https://docs-api.tpay.com/en/payment-methods/blik/) |
| `standin` | either: the `renewals` setting | this page |

Tpay has no adapter yet: its row says what one will declare. P24's adapter renews cards only (`recurring: card`, below).

**BLIK's models** ([blik.com](https://www.blik.com/lp/reccuring-payments/Introduction.html)): **A**, fixed amount and frequency, with an end date, no confirmation ([one charge per period](https://www.blik.com/lp/reccuring-payments/Model_A.html): a second one needs the buyer in the bank app); **M**, variable, the buyer confirms each charge; **O**, variable, no confirmation, and the merchant must be configured and certified with BLIK. So under A a retry asks the buyer. A charge that needs approval can stay pending 72 hours at P24, then ends as `USER_TIMEOUT`.

**Left to the provider:** the mandate and the buyer's consent to it, its limits and expiry, the bank's approval, each charge's settlement. **The kit's:** due dates, starting each charge, retries, grace, stopping. **The app's:** access, and mails to the buyer.

**Not confirmed:** a P24 call that removes a BLIK alias (its API lists none; the buyer cancels in the bank app); what P24 does with a repeated `sessionId`; Tpay's `POST /recurring` engine (its page answered 404 and 522); whether either provider retries by itself. P24 turns recurring BLIK on only on request to its support.

**What the kit does** (`renewals: app`):

- **Due dates** count from the first payment, in UTC, on the month's last day when it is shorter: 31 January, 28 February, 31 March.
- **A failed charge** makes the subscription `past_due`, with retries after `retry_days` and `unpaid` after `grace_days`. Once the grace has ended no new charge is sent, a retry planned before it included (a kit that was down). While a charge is pending nothing else is sent. A retry whose day passed meanwhile waits one more day.
- **A charge whose outcome is unknown** at the provider (sent, neither paid nor failed) is never followed by another charge for the same period, however long it takes. After 72 hours (`UnresolvedAfter`) the subscription is `past_due` with `unresolved_since` and the app gets `subscription.unresolved`; the grace counts from the period's first try as for a failed one. At the grace's end it is `unpaid` with end reason `payment_unresolved`, and the mandate is ended at the provider. Only the provider ends the wait: a paid one is `subscription.renewed`, once, also after the grace (with state `unpaid`: the app decides on a refund, as after a cancel); a failed one retries on the plan, while the grace lasts. The cost is a longer wait for the retry.
- **Cancel** is written down before the provider is told, and no charge is sent after it. A charge that was already taken is reported as `subscription.renewed` with state `cancelled`: the app decides on a refund. A buyer's cancel in the bank app ends it too (`cancelled_at_provider`).
- **A restart** neither loses nor doubles a charge: each attempt is in `<state_dir>/subscriptions/<id>.json` before it is sent, with a key made of the subscription, the period and the attempt. An unknown outcome is looked up by that key, and sent again under it only if the provider never got it. The app's events wait in the same file until the app takes them.
- **Periods missed while the kit was down** are not charged afterwards: one charge for the current period, the skipped ones logged.

Run one kit per `state_dir`, and keep that folder: it is the schedule.

## Przelewy24

`provider: przelewy24` is an adapter for [Przelewy24](https://developers.przelewy24.pl/index.php?en=) (P24), written from its public REST documentation (1.0.18) and its [extended documentation](https://developers.przelewy24.pl/extended/index.php?en=), both read 2026-11-24. **It calls P24's sandbox only:** the host is a constant in the code, no setting changes it, and `mode: live` is refused. It has never been run against P24: its tests use a stub of P24 written from the same documents.

```yaml
provider: przelewy24
mode: sandbox
public_url: https://pay-sandbox.example   # P24 and the buyer's browser must reach it
provider_settings:
  merchant_id: "12345"                    # from the sandbox panel
  # pos_id: "12345"                       # the shop, when it isn't the merchant id
  api_key: keychain:orchard-p24-sandbox-key   # the report key ("secretId")
  crc: keychain:orchard-p24-sandbox-crc       # the CRC key
  # time_limit: "30"                      # minutes to pay, 1 to 99
  # language: pl                          # the panel's language
  # recurring: card                       # subscriptions by card; P24 must turn the card services on
```

### What the owner does

1. **Open a P24 account.** P24's documents: "A sandbox account can be enabled only after access to the production service has been granted." Registration is at panel.przelewy24.pl.
2. **Turn on the sandbox:** in the panel, My account, SANDBOX account.
3. **Copy three values from the sandbox panel** (My account, My details, API data and configuration): the account id (`merchant_id`), the report key (`api_key`) and the CRC key (`crc`). Never the production ones.
4. **Put the two keys in Keychain**, the value typed by the owner: `security add-generic-password -s orchard-p24-sandbox-key -a "$USER" -w`, the same for the CRC key.
5. **Enter the IP address** of the machine the kit calls from, in the same panel page.
6. **Give the kit a public https address** (`public_url`): P24 posts notifications to `<public_url>/v1/webhooks/przelewy24` and the buyer comes back through `<public_url>/przelewy24/return/<id>`. P24 recommends letting only its [server IP addresses](https://developers.przelewy24.pl/index.php?en=#section/API-guidelines/Server-IP-addresses) reach the webhook; that is a rule of the proxy in front of the kit, which the kit doesn't have.
7. `payments-kit check -config payments.yaml`, then a checkout of a small amount in the sandbox.
8. **For subscriptions:** ask P24 to turn on the card services (`card/info`, `card/charge`) for the sandbox account, then set `recurring: card`.

Live is a later step of the owner's: the go-live decision, live keys in new Keychain items, and a change to the adapter (`Live`, the host).

### How it works

- **Pay:** the buyer is sent to P24's panel, so no card number and no BLIK code reaches the kit. Methods: `card`, `blik`, `pay_by_link`, `bank_transfer`, in PLN. A buyer's email is required. `wallet` is not offered.
- **Paid means verified.** A notification's sign is checked, its amount and original amount must be the registered one, and P24's `transaction/verify` must succeed before the app gets `payment.paid`. P24 stops re-sending once a payment is verified, so the adapter keeps the event until the app took it, over a restart too.
- **Routed by the sign.** A notification goes to the handler (transaction result, refund result, card notification) whose sign it carries; keys the sign doesn't cover never choose it, so a paid notification with an extra key is still a payment.
- **Not paid:** P24 reports only paid transactions. Ten minutes after `time_limit` the kit asks P24 and sends `payment.failed`. A payment that arrives later is still `payment.paid`: the app must take `payment.paid` after `payment.failed`.
- **The same `idempotency_key` again** gives the same checkout while it is open and once it is paid. Past `expires_at` the kit asks P24 first: paid there, the same checkout comes back and `payment.paid` follows; not paid, `payment.failed` for the first one goes out at once and a new checkout (new `payment_id`) opens under the key; no answer from P24, the request fails and nothing is opened, so ask again. P24 can still take a late payment for the first one, and both are then reported: tell them apart by `payment_id`, not by `reference`. A key reused with another total, `reference`, `mode` or `interval` is refused. The buyer's email isn't compared: an open checkout keeps the one it was registered with.
- **Back from P24:** there is one return address, also for a cancel. The kit's return page asks P24 and redirects to `success_url` or `cancel_url`.
- **Refunds** are accepted first and done later: `payment.refunded` comes when P24 says it is done. A refund P24 rejects afterwards is not an event; it is in the kit's log, and the payment is `paid` again. Two refunds of the same amount made in the panel without an id count as one event: the app gets `payment.refunded` once, and the second is lost (`GET /v1/payments/<id>` is right: it asks P24). [Why](#panel-refunds-of-one-amount).
- **Card subscriptions** (`recurring: card`): the first payment is by card on P24's panel, and the kit [renews](#renewals) with the card's reference, which stays in `<state_dir>/przelewy24/` (0600) and is deleted on cancel (the adapter then answers `cancelled`, a second time too; a subscription it has no checkout for is not found). A renewal whose answer is lost is looked up and never sent twice. One P24 still shows as unpaid (status 0) is never counted as failed by the clock: after 72 hours the subscription shows it as [unresolved](#renewals), and no second charge is sent for the period. What ends the wait, from P24's documents (REST 1.0.18: the statuses of `transaction/by/sessionId`, `CardNotificationExt`): a card notification with an `errorCode` (failed), status 3, returned to the buyer (failed), a `card/charge` refused with 400 (failed), status 1 or 2 (paid, once verified).
- `<state_dir>/przelewy24/` has one file per transaction with the buyer's email. Keep it: without it a notification is refused as unknown.

### Left out

- **Recurring BLIK.** P24 makes its alias with `chargeByCode`: the buyer types the BLIK code on the merchant's own page and the merchant sends the buyer's IP address and browser. That isn't the hosted page, P24 turns it on only on request, and [BLIK's certification checklist](https://www.blik.com/lp/reccuring-payments/BLIK_Recurring_Payments_-_Certification_Checklist.html) applies. `recurring: blik` is refused with this reason.
- BLIK and card forms in the shop, instalments, PayPo, PayPal, Apple Pay and Google Pay, split payment.

### Panel refunds of one amount

Read in P24's documents 2026-11-25 (REST 1.0.18 and the extended ones, `TransactionRefundResult`, which say the same): a refund notification has no field that tells two panel refunds of one amount on one order apart and can be trusted.

- `timestamp` is the "Time when the notification was sent", so the same refund sent again has another one, and it isn't in the sign's field list (`orderId`, `sessionId`, `refundsUuid`, `merchantId`, `amount`, `currency`, `status`, `crc`): with it in the id, a replay would be a second refund.
- `refundsUuid` and `requestId` are the ones "provided in transaction/refund", a call a panel refund doesn't make; `requestId` isn't signed either.
- The refund list (`refund/by/orderId`) has `requestId`, `batchId` and `date` without a description, and nothing ties a notification to an entry.

So the id is made from the order and the amount. An app that must know every panel refund asks `GET /v1/payments/<id>`, or the refunds are made through the kit, which gives each its own id.

### Not confirmed by P24's documents

Each is a question for P24 or a check in the sandbox; the code fails closed on it or doesn't depend on it, except where it says so.

- The address of the sandbox payment panel: the documents print only `https://secure.przelewy24.pl/trnRequest/{TOKEN}`. The adapter uses the same path on the sandbox host.
- A worked sign with its result. The signs follow the documents' field lists.
- What P24 does with a repeated `sessionId` (the adapter never repeats one), or with a second `card/charge` of one token (it is sent again only when P24 answered 401 or 403).
- When a notification's `amount` differs from its `originAmount`. The adapter refuses it.
- Whether a notification's numbers ever come as strings. The adapter refuses it.
- What the `channel` values show when added, how `2` (bank transfers) and `64` (pay-by-link) differ, and that `4096` leaves Apple Pay and Google Pay out.
- Whether P24 sends a refund notification again. The adapter also asks P24 every hour.
- Whether a panel refund's notification has a `refundsUuid`.
- How a failed `card/charge` is reported when no card notification comes, and whether a registered card transaction expires or is cancelled at P24: the statuses of `transaction/by/sessionId` are 0 (no payment), 1 (advance payment), 2 (payment made) and 3 (payment returned), and none says "can no longer be paid". So a charge with no answer stays unresolved until the grace ends the subscription; it is never charged again, and it is still looked up, so a late payment is reported once.
- How long a card reference lasts, and whether P24 retries a charge by itself.
- A call that ends a card reference or a BLIK alias. Cancel deletes the reference here.
- Whether the sandbox account has the card services and recurring BLIK, and which addresses it sends notifications from.

## The invoice hook

On each `payment.paid` and `subscription.renewed` the kit calls the invoice hook (`Invoicer`) before it sends the event, and the event carries the result as `invoice`:

- `none`: issues nothing. Use it when the provider is the merchant of record (Paddle), which invoices the buyer itself.
- `record`: writes the invoice request (payment, amount, method, reference, date) as `<state_dir>/invoices/<payment id>.json`. It stands in for our own PDF invoice or a KSeF FA(3) invoice, which a later adapter of `Invoicer` adds without changing the events.

## Testing with the stand-in

The stand-in is a full provider inside the kit, with no outside party:

- **Hosted page:** a checkout's `url` is `<public_url>/standin/checkout/<id>`, a page with **Pay** (pick a method) and **Decline**. Pay sends the buyer to `success_url`, Decline to `cancel_url`.
- **Signed webhooks:** each event goes to the kit's `/v1/webhooks/standin` with `Standin-Signature` (the same `t=,v1=` form under `webhook_secret`), as a real provider's would.
- **Failure modes:** Decline gives `payment.failed`. `decline_amount:` declines every checkout of that total, for a scripted run. An over-refund is refused.
- **Controls for scripts and tests** (no token; stand-in only): `POST /standin/checkouts/<id>/pay` (form `method=blik`), `POST /standin/checkouts/<id>/decline`, `POST /standin/subscriptions/<id>/renew`, `POST /standin/subscriptions/<id>/cancel`, `GET /standin/events` (each webhook sent and whether the kit took it), `POST /standin/events/<id>/redeliver` (send one again, as a provider retrying would).
- **Kit renewals** (`renewals: app`): `POST /standin/charges/next` (form `outcome=paid|declined|pending|lost|down`) sets what the next charge does, `POST /standin/charges/<payment id>/approve` or `/timeout` answers a pending one, and `POST /standin/subscriptions/<id>/cancel` is the buyer ending the mandate; `renew` is refused.
- Its state is in memory, so a restart of the kit forgets its checkouts (and a subscription kept from before is declined); ids differ per run. `handled.jsonl` is kept.

A local run end to end:

```sh
export PAYMENTS_API_TOKEN=dev-token PK_EVENTS=dev-events PK_WEBHOOK=dev-webhook
# payments.yaml: secrets as env:PAYMENTS_API_TOKEN, env:PK_EVENTS; webhook_secret: env:PK_WEBHOOK
payments-kit serve -config payments.yaml &
curl -s -H "Authorization: Bearer $PAYMENTS_API_TOKEN" -d @checkout.json http://127.0.0.1:8787/v1/checkouts
# open the url it prints, press Pay: the app's events_url gets payment.paid
```

In Go tests, `internal/payments/standin`'s tests show the whole flow on `httptest` servers (`TestKitFlowEndToEnd`), with repeated webhooks (`TestWebhookOnce`) and refused ones (`TestWebhookRefused`).

`internal/standin` is a different package: it writes executable stand-ins for tests and has nothing to do with payments.

## Adding a provider

A real provider is one package plus config. The checklist:

1. **Package** `internal/payments/<name>` implements `payments.Provider`: `Name`, `Capabilities` (only the methods, modes and currencies it really offers, and `MerchantOfRecord`), `CreateCheckout` (a **hosted** page or redirect only, never fields that take card data: PCI SAQ A; pass `IdempotencyKey` to the provider), `ParseWebhook` (verify the provider's signature **first**, against the raw body, with its timestamp tolerance; return `payments.ErrSignature` on any failure, then map to the neutral events with the provider's event id as `ID`), `Payment`, `Refund` (refuse more than what is left; pass the idempotency key), `CancelSubscription`.
2. **Register** it from `init` with `payments.Register(payments.Registration{Name, Secrets, Required, Live, New})`. Name every `provider_settings:` key that holds a key or a signing secret in `Secrets`, so a pasted value is refused. Import it in `cmd/payments-kit/main.go` and update `TestRegisteredProviders`.
3. **Contract:** a test calls `paymentstest.Contract(t, setup)` with a `Driver` that pays, declines and renews as the buyer and the provider would. In `make validate` it runs on a stub of the provider's HTTP (`internal/payments/przelewy24`'s `stub_test.go` is one), never against the network. No test runs against a provider's sandbox: that run is the owner's later step, with the owner's keys. A driver whose provider signs inside the body implements `paymentstest.Unsigner`.
4. **Map every status** the provider sends to one neutral event, or ignore it on purpose with a comment. Map its method names to `card`, `blik`, `pay_by_link`, `bank_transfer` or `wallet`.
5. **Subscriptions:** use the provider's own billing if it has one and report `subscription.renewed` with the new payment. If the merchant starts each charge, say `Renewals: payments.RenewalsApp` (and `RenewedBy` in the registration) and implement `payments.MandateCharger`: `ChargeMandate` charges once per `Key` (an error means the outcome is unknown, a decline is a `failed` payment), `ChargeByKey` looks it up, and the charge's webhook is `payment.paid` or `payment.failed` with the payment's `ChargeKey`. Put the mandate on the first `payment.paid`'s subscription (else its id is the subscription's), and map a mandate the buyer ended or that expired to `subscription.cancelled`. `Provider` itself has no new method.
   A provider that stops re-sending a webhook, or doesn't report an unpaid checkout, also implements `payments.PendingEvents`: the kit asks for what it holds on every tick. State goes in `Settings.StateDir`, in a folder of the adapter's name. `Registration.Check` lists what is wrong with the settings that aren't keys.
6. **Docs:** a row in this page's provider list (below), with the provider's sandbox and live settings and its webhook URL (`<public_url>/v1/webhooks/<name>`).
7. **Going live** is the owner's: a merchant account, live keys in new Keychain items (separate from the sandbox ones), `mode: live`, and the Legal word on checkout texts. A worker never does any of it.

### Providers

| Name | Kind | Status |
|---|---|---|
| `standin` | in-process stand-in, no money | built in; sandbox only |
| `przelewy24` | Przelewy24's hosted panel (card, BLIK, transfers; PLN), webhook `<public_url>/v1/webhooks/przelewy24` | built in; sandbox only, tested on a stub, never run against P24 ([Przelewy24](#przelewy24)) |
