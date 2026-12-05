package outputs

import "testing"

// A report that cites a vendor price or an API field needs a source URL or
// an UNVERIFIED list; one that cites neither needs nothing.
func TestUnsourcedVendorFact(t *testing.T) {
	cases := []struct {
		name, text, want string
	}{
		{"price, nothing else", "# R\n\nThe Pro plan costs $29/mo.\n", "a price"},
		{"price as a code", "# R\n\nHosting is 12 EUR a month.\n", "a price"},
		{"price in zloty", "# R\n\nAbonament: 49 zł.\n", "a price"},
		{"api field", "# R\n\nThe API takes the `max_tokens` and `top_k` parameters.\n", "an API field"},
		{"parameter", "# R\n\nSet the API's `cursor` parameter to page.\n", "an API field"},
		{"webhook header", "# R\n\nThe webhook signs with the `X-Sig` header.\n", "an API field"},
		{"price with a URL", "# R\n\nThe Pro plan costs $29/mo (https://example.com/pricing).\n", ""},
		{"api with an UNVERIFIED heading", "# R\n\nThe API takes `max_tokens`.\n\n## UNVERIFIED\n\n- `max_tokens`: the docs page was unreachable\n", ""},
		{"UNVERIFIED lead-in saying none", "# R\n\nThe Pro plan costs $29/mo.\n\nUNVERIFIED: none.\n", ""},
		{"Unverified heading with a number", "# R\n\nCosts $5.\n\n### Unverified facts\n\n- the price\n", ""},
		{"field word alone", "# R\n\nThe `status` field shows each issue.\n", ""},
		{"api word alone", "# R\n\nMove guidance to `prompt_append:` (API, Factory).\n", ""},
		{"no vendor facts", "# R\n\nThe board shows the `status` of each issue.\n", ""},
		{"price only in a code block", "# R\n\n```\necho $5\n```\n", ""},
		{"unverified mid-sentence is no list", "# R\n\nCosts $5, which stays unverified.\n", "a price"},
		{"indented unverified line is no list", "# R\n\nCosts $5.\n\n  UNVERIFIED: none\n", "a price"},
	}
	for _, c := range cases {
		got, _ := UnsourcedVendorFact(c.text)
		if got != c.want {
			t.Errorf("%s: UnsourcedVendorFact = %q, want %q", c.name, got, c.want)
		}
	}
}

// What our own agents' tokens cost is no vendor price, so it needs no
// source; a vendor's price or rate beside it still does. The lines are those
// of the six reports lint warned on in queue item 574.
func TestUnsourcedVendorFactInternalTokenCost(t *testing.T) {
	measured := "# Token cost\n\nMeasured from Claude Code transcripts on this Mac.\n\n"
	cases := []struct {
		name, text, want, line string
	}{
		{"tokens counted on the line", "# R\n\nThe 92 sessions made 4,983 turns, about 138M tokens. At the Opus cache-read price (0.50 per M) that is about $70.\n", "", ""},
		{"by kind of session", measured + "dark-factory workers $1,400 (33.6%); Project B lead $237.\n", "", ""},
		{"by model", measured + "By model: Opus 6.04B tokens; Sonnet 39M ($28); Haiku 2M ($1).\n", "", ""},
		{"a saving a week", measured + "Moving tweak workers saves about **$460 a week**.\n", "", ""},
		{"lever table", measured + "| 4 | Rotate leads earlier (150k) | ~0.24B, ~$120 | 30% of 806M |\n", "", ""},
		{"star table", "# R\n\n| Candidate | Licence | Stars |\n|---|---|---|\n| Mixpost Lite | MIT | 3.9k |\n| Postiz | AGPL | 42k stars |\n", "", ""},
		{"a rate in a measured report", measured + "Workers cost $1,400.\n\nBasis: 37.5k worker turns a week; cache-read price 0.50 USD per million.\n", "a price", "Basis: 37.5k worker turns a week; cache-read price 0.50 USD per million."},
		{"a price in a star table", "# R\n\n| Candidate | Stars | Fit |\n|---|---|---|\n| Mixpost Lite | 3.9k | Pro ($299 one-time per mixpost.app) |\n", "a price", "| Mixpost Lite | 3.9k | Pro ($299 one-time per mixpost.app) |"},
		{"a vendor price in a measured report", measured + "Browserbase costs $39.\n", "a price", "Browserbase costs $39."},
		{"a price per million tokens", "# R\n\nOpus reads 138M tokens at $5 per million tokens.\n", "a price", ""},
		{"a price per MTok", "# R\n\nOpus is $5/MTok.\n", "a price", ""},
		{"a price for tokens", "# R\n\nOpus costs $5 for 1M tokens.\n", "a price", ""},
		{"input and output rates", "# R\n\nSonnet input is $3, output $15 (per 1M tokens).\n", "a price", ""},
		{"a model's prices in a measured report", measured + "Opus input is $5, output $25.\n", "a price", ""},
		{"token prices in a measured report", measured + "Opus input tokens are $5 and output tokens $25.\n", "a price", ""},
		{"what 1M tokens cost", "# R\n\n1M tokens costs $5.\n", "a price", ""},
		{"what 1M output tokens cost", "# R\n\n1M output tokens: $25 on Opus.\n", "a price", ""},
		{"a plan that includes tokens", "# R\n\nThe Pro plan is $20 and includes 5M tokens.\n", "a price", ""},
		{"a monthly price on a worker line", measured + "Cloudflare Workers costs $5/mo.\n", "a price", ""},
		{"a session vendor", "# R\n\nBrowserbase: $20 for 100 sessions.\n", "a price", ""},
		{"own cost and a vendor price on one line", measured + "The workers cost $1,400, and hosting is $29 a month.\n", "a price", ""},
	}
	for _, c := range cases {
		got, line := UnsourcedVendorFact(c.text)
		if got != c.want {
			t.Errorf("%s: UnsourcedVendorFact = %q (%q), want %q", c.name, got, line, c.want)
		}
		if c.line != "" && line != c.line {
			t.Errorf("%s: line = %q, want %q", c.name, line, c.line)
		}
	}
}

// A token-cost report's est. USD per issue column is what our own agents'
// tokens cost, measured from the transcripts: no vendor price, so no finding
// (retro 20261124-010601; the shape of the column that report flagged).
func TestUnsourcedVendorFactIgnoresMeasuredTokenCosts(t *testing.T) {
	text := "# Token cost re-measure\n\nMeasured from Claude Code transcripts on this Mac.\n\n" +
		"| Issue type | Done issues | Tokens per issue | est. USD per issue |\n|---|---|---|---|\n" +
		"| bugfix | 41 | 18.2M tokens | ~$9.10 |\n| feature | 23 | 52M tokens | ~$26 |\n"
	if what, line := UnsourcedVendorFact(text); what != "" {
		t.Errorf("UnsourcedVendorFact = %q (%q), want no finding", what, line)
	}
}

// A plan's price is a vendor's, measured report or not: it still needs a
// source URL or an UNVERIFIED list.
func TestUnsourcedVendorFactStillFlagsAPlanPrice(t *testing.T) {
	for _, text := range []string{
		"# R\n\nPro plan costs $20/month.\n",
		"# Token cost\n\nMeasured from Claude Code transcripts on this Mac.\n\nPro plan costs $20/month.\n",
	} {
		what, line := UnsourcedVendorFact(text)
		if what != "a price" || line != "Pro plan costs $20/month." {
			t.Errorf("UnsourcedVendorFact(%q) = %q (%q), want a price on the plan line", text, what, line)
		}
	}
}
