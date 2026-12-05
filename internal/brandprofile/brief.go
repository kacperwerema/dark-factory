package brandprofile

import (
	"errors"
	"fmt"
	"strings"
)

// BriefMax is how much of a rendered profile a briefing carries; the rest is
// one command away (issue-cli brand show).
const BriefMax = 4 << 10

// Section is the "### Brand profile" part of a department issue's briefing
// for department key dept: the profile, or one line saying there is none
// (and the command that writes one) or that it is broken (and each field).
// root is the project root.
func Section(root, dept string) string {
	p, ps, err := Load(root)
	switch {
	case errors.Is(err, ErrNone):
		return fmt.Sprintf("\n- No brand profile yet (%s): issue-cli brand init writes the empty example; fill it in with the owner (docs/brand-profile.md).\n", File)
	case err != nil:
		return fmt.Sprintf("\n- Brand profile %s can't be read: %v.\n", File, err)
	case len(ps) > 0:
		parts := make([]string, len(ps))
		for i, pr := range ps {
			parts[i] = pr.String()
		}
		return fmt.Sprintf("\n- Brand profile %s is invalid, so none of it is carried here: %s. Fix it and run issue-cli brand check.\n", File, strings.Join(parts, "; "))
	}
	text := Brief(p, dept)
	if len(text) > BriefMax {
		text = strings.TrimSpace(text[:BriefMax]) + fmt.Sprintf("\n\n[cut at %d KB: issue-cli brand show --department %s prints all of it]", BriefMax>>10, dept)
	}
	return fmt.Sprintf("\n### Brand profile (%s)\n\n%s\n", File, text)
}

// Brief renders p as a department's briefing reads it: every set field,
// and only the legal lines for dept (or for every department); dept ""
// takes them all.
func Brief(p Profile, dept string) string {
	var b strings.Builder
	line := func(label, v string) {
		if v = strings.TrimSpace(v); v != "" {
			fmt.Fprintf(&b, "- %s: %s\n", label, v)
		}
	}
	list := func(label string, ls []string) {
		var kept []string
		for _, l := range ls {
			if l = strings.TrimSpace(l); l != "" {
				kept = append(kept, l)
			}
		}
		if len(kept) > 0 {
			fmt.Fprintf(&b, "- %s: %s\n", label, strings.Join(kept, "; "))
		}
	}
	line("Brand", p.Name)
	line("Tagline", p.Tagline)
	c := p.Branding.Colors
	var colors []string
	for _, kv := range [][2]string{{"primary", c.Primary}, {"accent", c.Accent}, {"text", c.Text}, {"background", c.Background}} {
		if v := strings.TrimSpace(kv[1]); v != "" {
			colors = append(colors, kv[0]+" "+v)
		}
	}
	line("Colours", strings.Join(colors, ", "))
	var fonts []string
	for _, kv := range [][2]string{{"heading", p.Branding.Fonts.Heading}, {"body", p.Branding.Fonts.Body}} {
		if v := strings.TrimSpace(kv[1]); v != "" {
			fonts = append(fonts, kv[0]+" "+v)
		}
	}
	line("Fonts", strings.Join(fonts, ", "))
	line("Logo", p.Branding.Logo)
	line("Voice", p.Voice.Tone)
	line("Style", p.Voice.Style)
	list("Do", p.Voice.Do)
	list("Don't", p.Voice.Dont)
	if len(p.Voice.Pronunciation) > 0 {
		b.WriteString("- Pronunciation (put `say` in the TTS text only; captions and copy keep the word):\n")
		for _, pr := range p.Voice.Pronunciation {
			voice := "every voice"
			if v := strings.TrimSpace(pr.Voice); v != "" {
				voice = v
			}
			fmt.Fprintf(&b, "  - %s → %q (%s", strings.TrimSpace(pr.Word), strings.TrimSpace(pr.Say), voice)
			if ch := strings.TrimSpace(pr.Checked); ch != "" {
				fmt.Fprintf(&b, ", checked %s", ch)
			}
			b.WriteString(")\n")
		}
	}
	list("USP", p.USP)
	if len(p.ICP) > 0 {
		b.WriteString("- ICP:\n")
		for _, s := range p.ICP {
			fmt.Fprintf(&b, "  - %s", strings.TrimSpace(s.Who))
			if v := strings.TrimSpace(s.Problem); v != "" {
				fmt.Fprintf(&b, "; problem: %s", v)
			}
			if v := strings.TrimSpace(s.Where); v != "" {
				fmt.Fprintf(&b, "; where: %s", v)
			}
			b.WriteString("\n")
		}
	}
	var legal []string
	for _, d := range p.Legal.Disclaimers {
		if appliesTo(d.For, dept) {
			legal = append(legal, strings.TrimSpace(d.Text))
		}
	}
	if len(legal) > 0 {
		b.WriteString("- Legal lines every piece carries, word for word:\n")
		for _, l := range legal {
			fmt.Fprintf(&b, "  - %s\n", l)
		}
	}
	list("Longer docs", p.Sources)
	return strings.TrimRight(b.String(), "\n")
}

// appliesTo reports whether a disclaimer for keys reaches department dept:
// an empty list reaches every department, "all" too; dept "" takes every
// line (issue-cli brand show with no --department).
func appliesTo(keys []string, dept string) bool {
	if len(keys) == 0 || dept == "" {
		return true
	}
	for _, k := range keys {
		k = strings.ToLower(strings.TrimSpace(k))
		if k == "all" || k == strings.ToLower(dept) {
			return true
		}
	}
	return false
}
