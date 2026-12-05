package playtestruns

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// shotsStub is the part of Playwright shots.py imports, so the test needs
// neither Playwright nor a browser.
const shotsStub = `class Error(Exception): pass
def sync_playwright(): raise AssertionError("not used")
`

// shotsDriver calls shots.launch with a chromium that fails as argv[1] says
// and prints what it launched.
const shotsDriver = `import sys
import shots
class Chromium:
    def launch(self, executable_path=None):
        if executable_path is None and sys.argv[1] != "own":
            raise shots.PlaywrightError({
                "missing": "BrowserType.launch: Executable doesn't exist at /x/chrome\nrun playwright install",
                "crash": "BrowserType.launch: Target closed",
            }[sys.argv[1]])
        return executable_path or "own"
print(shots.launch(Chromium()))
`

// TestMockupShotsFindsTheRunnersChrome: tools/mockup-shots/shots.py drives
// Playwright's own browser, else the Chrome this package finds, else prints
// one line.
func TestMockupShotsFindsTheRunnersChrome(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	// Read here, not by python, so go test's cache sees a change to it.
	script, err := os.ReadFile("../../tools/mockup-shots/shots.py")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "shots.py"), string(script))
	write(filepath.Join(dir, "driver.py"), shotsDriver)
	write(filepath.Join(dir, "playwright", "__init__.py"), "")
	write(filepath.Join(dir, "playwright", "sync_api.py"), shotsStub)

	empty, full := t.TempDir(), t.TempDir()
	for _, n := range []string{"999", "1248", "1100", "beta"} {
		write(filepath.Join(full, "Library", "Caches", "ms-playwright", "chromium-"+n, "chrome-mac-arm64",
			"Google Chrome for Testing.app", "Contents", "MacOS", "Google Chrome for Testing"), "")
	}
	newest := PlaywrightChrome(full)
	if newest == "" {
		t.Fatal("the fixture cache has no Chrome")
	}

	const oneLine = "no browser found: run `uv run --with playwright playwright install chromium`, or set PLAYTEST_CHROME=/path/to/chrome"
	for _, c := range []struct {
		name, mode, home, chrome, want, wantErr string
	}{
		{name: "Playwright's own browser first", mode: "own", home: full, chrome: "/opt/chrome", want: "own"},
		{name: "the runner's Chrome for Testing", mode: "missing", home: full, want: newest},
		{name: "PLAYTEST_CHROME before the cache", mode: "missing", home: full, chrome: "/opt/chrome", want: "/opt/chrome"},
		{name: "nothing installed", mode: "missing", home: empty, wantErr: oneLine},
		{name: "PLAYTEST_CHROME=none", mode: "missing", home: full, chrome: "none", wantErr: oneLine},
		{name: "another launch error is not hidden", mode: "crash", home: full, wantErr: "Target closed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			cmd := exec.Command(python, "-B", filepath.Join(dir, "driver.py"), c.mode)
			cmd.Env = []string{"HOME=" + c.home, "PATH=" + empty, "PLAYTEST_CHROME=" + c.chrome}
			var stderr strings.Builder
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			got, gotErr := strings.TrimSpace(string(out)), strings.TrimSpace(stderr.String())
			switch {
			case c.wantErr == "":
				if err != nil || got != c.want {
					t.Fatalf("launched %q, %v; want %q\n%s", got, err, c.want, gotErr)
				}
			case err == nil:
				t.Fatalf("launched %q; want an error saying %q", got, c.wantErr)
			case c.wantErr == oneLine && gotErr != oneLine:
				t.Fatalf("stderr %q; want only %q", gotErr, oneLine)
			case !strings.Contains(gotErr, c.wantErr):
				t.Fatalf("stderr %q; want %q in it", gotErr, c.wantErr)
			}
		})
	}
}
