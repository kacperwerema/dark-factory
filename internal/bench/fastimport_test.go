package bench

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// fastImport is a shared fixture's history written as one git fast-import
// stream: a whole board of branches and merges in one git process instead
// of an add, a commit and a rev-parse per step, which on a loaded machine
// cost the fixture's first test most of its time.
type fastImport struct {
	buf  strings.Builder
	mark int
}

// fiCommit is one commit of a fastImport stream.
type fiCommit struct {
	ref string // refs/heads/<name>
	at  time.Time
	msg string
	// from is the first parent's mark; 0 continues ref's own tip in this
	// stream (or makes a root commit on a ref the stream hasn't written).
	from int
	// merge is a second parent's mark (0: none). A merge commit's tree is
	// from's tree plus files: list the merged side's files in it.
	merge int
	files map[string]string // path: content
}

// commit adds c to the stream and returns its mark.
func (s *fastImport) commit(c fiCommit) int {
	s.mark++
	when := strconv.FormatInt(c.at.Unix(), 10) + " +0000"
	fmt.Fprintf(&s.buf, "commit %s\nmark :%d\n", c.ref, s.mark)
	fmt.Fprintf(&s.buf, "author bench <bench@localhost> %s\ncommitter bench <bench@localhost> %s\n", when, when)
	msg := c.msg + "\n" // as git commit -m stores it
	fmt.Fprintf(&s.buf, "data %d\n%s\n", len(msg), msg)
	if c.from != 0 {
		fmt.Fprintf(&s.buf, "from :%d\n", c.from)
	}
	if c.merge != 0 {
		fmt.Fprintf(&s.buf, "merge :%d\n", c.merge)
	}
	paths := make([]string, 0, len(c.files))
	for p := range c.files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		fmt.Fprintf(&s.buf, "M 100644 inline %s\ndata %d\n%s\n", p, len(c.files[p]), c.files[p])
	}
	s.buf.WriteString("\n")
	return s.mark
}

// fastImport writes the stream into the repo at dir (already made by git
// init) and checks HEAD's branch out, as a fixture built by hand ends.
// It returns each mark's commit SHA.
func (b *fxb) fastImport(dir string, s *fastImport) map[int]string {
	if b.err != nil {
		return nil
	}
	marks := filepath.Join(filepath.Dir(dir), filepath.Base(dir)+".marks")
	cmd := exec.Command("git", "fast-import", "--quiet", "--export-marks="+marks)
	cmd.Dir = dir
	cmd.Env = b.env
	if cmd.Env == nil {
		cmd.Env = gitEnv(os.Environ())
	}
	cmd.Stdin = strings.NewReader(s.buf.String() + "done\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		b.err = fmt.Errorf("git fast-import: %v\n%s", err, out)
		return nil
	}
	f, err := os.Open(marks)
	if err != nil {
		b.err = err
		return nil
	}
	defer f.Close()
	shas := map[int]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		mark, sha, ok := strings.Cut(sc.Text(), " ")
		n, err := strconv.Atoi(strings.TrimPrefix(mark, ":"))
		if !ok || err != nil {
			b.err = fmt.Errorf("fast-import marks: %q", sc.Text())
			return nil
		}
		shas[n] = sha
	}
	if len(shas) != s.mark {
		b.err = fmt.Errorf("fast-import wrote %d of %d commits", len(shas), s.mark)
		return nil
	}
	b.git(dir, "reset", "-q", "--hard")
	return shas
}
