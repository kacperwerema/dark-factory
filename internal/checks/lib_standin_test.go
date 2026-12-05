package checks

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLibStandInCheckFailsWhenItNeverRan(t *testing.T) {
	r := runMachine(t, "step S1 x\nstand_in claude\nexpect_stand_in_ran claude \"the stand-in claude ran, not the real one\" 1\nsummary\n")
	contains(t, r.out, "✗ the stand-in claude ran, not the real one")
}

// stand_in keeps each distinct script once in the cache and links it in:
// two runs with two sandboxes share one file, a link to the machine's cache
// (libEnv's, internal/standin's), and the records still land in the run's
// own $CHECKS_STAND_IN_DIR. On the machine's cache the scripts are checked
// once per machine, so the run passes with them cached or not; the cold
// path is TestLibStandInColdPathWarmsWithoutRunningTheBody's.
func TestLibStandInLinksOneCachedFilePerScript(t *testing.T) {
	script := `stand_in claude 'echo "hi $1"'
"$CHECKS_STAND_IN_DIR/bin/claude" one
echo "CALLS=$(wc -l < "$CHECKS_STAND_IN_DIR/claude.calls" | tr -d ' ')"
ino=$(ls -i "$CHECKS_STAND_IN_DIR/bin/claude" | awk '{print $1}')
echo "CACHED=$(ls -i "$CHECKS_STAND_IN_CACHE" | awk -v i="$ino" '$1 == i {print $2}')"
echo "INO=$ino"
`
	var inodes []string
	for i := 0; i < 2; i++ {
		r := runMachine(t, script)
		contains(t, r.out, "hi one", "CALLS=1")
		if strings.Contains(r.out, "CACHED=\n") {
			t.Errorf("the stand-in is no link to a file in the cache:\n%s", r.out)
		}
		_, ino, _ := strings.Cut(r.out, "INO=")
		inodes = append(inodes, strings.TrimSpace(ino))
	}
	if inodes[0] == "" || inodes[0] != inodes[1] {
		t.Errorf("two runs, two files: %q", inodes)
	}
}

// The cold path, in a cache of its own: a script the cache lacks is written
// aside, run once with STANDIN_WARM (which runs none of its body), renamed
// into place and linked in. One script, so the test pays macOS's first-exec
// check once.
func TestLibStandInColdPathWarmsWithoutRunningTheBody(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "cache")
	r := runMachine(t, `export RAN_LOG=$PWD/ran
s='#!/bin/sh
[ -n "${STANDIN_WARM:-}" ] && exit 0
echo ran >> "$RAN_LOG"
'
_ck_put_stand_in "$PWD/x" "$s"
[ -e "$RAN_LOG" ] && echo WARM-RAN-THE-BODY
./x
echo "RAN=$(cat "$RAN_LOG")"
echo "ENTRIES=$(ls -A "$CHECKS_STAND_IN_CACHE" | wc -l | tr -d ' ')"
[ "$(ls -i x | awk '{print $1}')" = "$(ls -i "$CHECKS_STAND_IN_CACHE" | awk '{print $1}')" ] && echo LINKED
`, "CHECKS_STAND_IN_CACHE="+cache)
	contains(t, r.out, "RAN=ran\n", "ENTRIES=1\n", "LINKED")
	if strings.Contains(r.out, "WARM-RAN-THE-BODY") {
		t.Errorf("the warm run ran the body:\n%s", r.out)
	}
}

// A cached stand-in whose check macOS no longer remembers is run as a no-op
// before stand_in returns, so the wait is never inside what the script times
// afterwards (a pane's poll, expect_stand_in_ran). The cache entry is planted
// without a run, and the fallback with no cache is covered too.
func TestLibStandInWarmsACachedFileAgain(t *testing.T) {
	for name, cache := range map[string]string{"cache hit": "cache", "no cache": "none/file"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if name == "no cache" { // a file where the cache folder should go
				os.WriteFile(filepath.Join(dir, "none"), nil, 0o644)
			}
			r := runMachine(t, `export RAN_LOG=$PWD/ran
s='#!/bin/sh
[ -n "${STANDIN_WARM:-}" ] && { echo warm >> "$RAN_LOG"; exit 0; }
echo body >> "$RAN_LOG"
'
sum=$(printf '%s' "$s" | { shasum -a 256 2> /dev/null || sha256sum; })
mkdir -p "$CHECKS_STAND_IN_CACHE" 2> /dev/null && printf '%s' "$s" > "$CHECKS_STAND_IN_CACHE/${sum%% *}" && chmod 555 "$CHECKS_STAND_IN_CACHE/${sum%% *}"
_ck_put_stand_in "$PWD/x" "$s"
echo "RAN=$(cat "$RAN_LOG")"
./x
echo "THEN=$(tr '\n' ' ' < "$RAN_LOG")"
`, "CHECKS_STAND_IN_CACHE="+filepath.Join(dir, cache))
			contains(t, r.out, "RAN=warm\n", "THEN=warm body")
		})
	}
}

func TestLibAgentStandInStaysAndLogsInput(t *testing.T) {
	r := runMachine(t, `
step S1 a
stand_in --agent claude
mkfifo "$CHECKS_STAND_IN_DIR/fifo"
background pid clean_shell sh -c 'claude --model x < "$CHECKS_STAND_IN_DIR/fifo"'
exec 3> "$CHECKS_STAND_IN_DIR/fifo"
echo "the brief" >&3
expect_stand_in_ran claude
expect_stand_in_got claude "the brief"
expect 'kill -0 $pid' "the stand-in is still alive"
exec 3>&-
summary
`)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.out)
	}
}

func TestLibStandInViewerServesFilesAndSetsViewerURL(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	r := runMachine(t, `
sandbox_project sbx
stand_in_viewer
mkdir -p "$STAND_IN_VIEWER_DIR/p/sbx"
echo '{"milestone":{"version":"0.9"}}' > "$STAND_IN_VIEWER_DIR/p/sbx/release.json"
curl -fsS "$VIEWER_URL/p/sbx/release.json"
echo
stand_in_viewer
grep -c '^viewer_url:' "$SANDBOX_CONFIG"
head -n 2 "$SANDBOX_CONFIG"
echo "URL=$VIEWER_URL"
`)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.out)
	}
	contains(t, r.out, `{"milestone":{"version":"0.9"}}`, "\n1\nviewer_url: \"http://127.0.0.1:", "\nprojects:\n")
	url := between(r.out, "URL=", "\n")
	if err := exec.Command("curl", "-fsS", "--max-time", "1", url+"/").Run(); err == nil {
		t.Fatalf("the stand-in viewer at %s outlived the script", url)
	}
}

func TestLibStandInClaudeBoxSwallowsTheFirstEnter(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	r := runMachine(t, `
step S1 box
private_tmux
stand_in_claude_box plain
stand_in_claude_box deaf --swallow-first-enter
for s in plain deaf; do
	ptmux send-keys -t "$s" -l 'approved: in progress'
	ptmux send-keys -t "$s" Enter
done
expect_box_submitted plain "approved: in progress"
expect_box_empty plain
sleep 0.5
expect '! grep -q approved "$CHECKS_BOX_DIR/deaf.submitted"' "the first Enter was swallowed"
expect 'ptmux capture-pane -p -t deaf | grep -q "^❯ approved: in progress"' "the text is still typed in the box"
ptmux send-keys -t deaf Enter
expect_box_submitted deaf "approved: in progress"
expect_box_empty deaf
summary
`)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.out)
	}
	contains(t, r.out, "S1 passed")
}
