package tracker

import (
	"regexp"
	"strings"
)

// NABoardDataOnly is the N/A form for the code-only boxes of a tweak whose
// branch changes no file outside the issues tree.
const NABoardDataOnly = "board data only, no file changed"

// codeOnlyBoxRe is, by section, the boxes that only fit a change with
// files. The tests: comment, the commit, the merge with its full check and
// the fast-forward are not among them: those hold for every tweak.
var codeOnlyBoxRe = map[string]*regexp.Regexp{
	"Testing":  regexp.MustCompile(`(?i)\btests for (the )?changed code\b|\bknown unrelated failures\b|\bmake ux-test\b`),
	"Shipping": regexp.MustCompile(`(?i)\bchangelog\b`),
}

// IsCodeOnlyBox reports whether a Testing or Shipping box only fits a
// change with files. The owner's boxes never count.
func IsCodeOnlyBox(it CheckboxItem) bool {
	re := codeOnlyBoxRe[strings.TrimSpace(it.Section)]
	return re != nil && !IsOwnerMarked(it.Label()) && re.MatchString(it.Label())
}

// IsNABoardDataOnly reports whether an N/A reason is the board-data form.
func IsNABoardDataOnly(reason string) bool {
	return strings.EqualFold(strings.TrimSpace(reason), NABoardDataOnly)
}

// TickBoardDataBoxes ticks, in body, each open code-only box with
// "(N/A: board data only, no file changed)" and returns the new body and
// the boxes it ticked; the caller has read the branch's changes.
func TickBoardDataBoxes(body string) (string, []CheckboxItem) {
	return tickNABoxes(body, NABoardDataOnly, IsCodeOnlyBox)
}

// BoardDataClaims is the ticked Testing and Shipping boxes that carry the
// board-data N/A: they hold only while the branch changes no file.
func BoardDataClaims(body string) []CheckboxItem {
	var out []CheckboxItem
	for _, it := range ListCheckboxes(body) {
		if reason, ok := NAClaim(it.Text); ok && it.Checked && IsNABoardDataOnly(reason) && IsCodeOnlyBox(it) {
			out = append(out, it)
		}
	}
	return out
}

// tickNABoxes ticks each open box match picks, its text carrying the N/A
// reason, and returns the new body and the boxes as they read now.
func tickNABoxes(body, reason string, match func(CheckboxItem) bool) (string, []CheckboxItem) {
	var ids []string
	for _, it := range ListCheckboxes(body) {
		if !it.Checked && it.ID != "" && match(it) {
			ids = append(ids, it.ID)
		}
	}
	var ticked []CheckboxItem
	for _, id := range ids {
		it, st := ResolveCheckboxRef(ListCheckboxes(body), id)
		if st != RefFound {
			continue
		}
		next, edited, err := EditCheckboxText(body, id, WithNA(it.Label(), reason))
		if err != nil {
			continue
		}
		body = CheckLines(next, []int{edited.Line})
		edited.Checked = true
		ticked = append(ticked, edited)
	}
	return body, ticked
}
