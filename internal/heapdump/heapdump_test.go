package heapdump

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"github.com/kacperwerema/dark-factory/internal/tmuxguard"
)

// The walker is proven on a real dump: a child process of the test binary
// keeps one 64 KB buffer through a package variable, drops another, and
// writes debug.WriteHeapDump; the parent reads it.

const bufSize = 64 << 10

type holder struct{ buf []byte }

var keptHolder *holder

//go:noinline
func allocKept() []byte { return make([]byte, bufSize) }

//go:noinline
func allocDropped() []byte { return make([]byte, bufSize) }

// TestHeapDumpHelper is the child: it runs only when HEAPDUMP_HELPER names
// the file to write.
func TestHeapDumpHelper(t *testing.T) {
	out := os.Getenv("HEAPDUMP_HELPER")
	if out == "" {
		t.Skip("HEAPDUMP_HELPER unset: the child of TestWalkFindsTheKeptBuffer")
	}
	// Every allocation sampled, and no GC, so the dropped buffer is still
	// in the heap (as garbage) when the dump is written.
	runtime.MemProfileRate = 1
	debug.SetGCPercent(-1)
	keptHolder = &holder{buf: allocKept()}
	dropped := allocDropped()
	dropped[0] = 1
	dropped = nil
	_ = dropped
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	addr := strconv.FormatUint(uint64(uintptr(unsafe.Pointer(&keptHolder))), 10)
	if err := os.WriteFile(out+".addr", []byte(addr), 0o644); err != nil {
		t.Fatal(err)
	}
	debug.WriteHeapDump(f.Fd())
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	runtime.KeepAlive(keptHolder)
}

// TestMain removes the child's dump (a few MB) after the run.
func TestMain(m *testing.M) {
	cleanup := tmuxguard.Isolate()
	code := m.Run()
	if dumpOnce.path != "" {
		_ = os.RemoveAll(filepath.Dir(dumpOnce.path))
	}
	cleanup()
	os.Exit(code)
}

var dumpOnce struct {
	sync.Once
	path string
	err  error
	out  []byte
}

func childDump(t *testing.T) string {
	t.Helper()
	dumpOnce.Do(func() {
		dir, err := os.MkdirTemp("", "heapdump-test-")
		if err != nil {
			dumpOnce.err = err
			return
		}
		dumpOnce.path = filepath.Join(dir, "child.dump")
		cmd := exec.Command(os.Args[0], "-test.run=^TestHeapDumpHelper$", "-test.count=1")
		cmd.Env = append(os.Environ(), "HEAPDUMP_HELPER="+dumpOnce.path)
		dumpOnce.out, dumpOnce.err = cmd.CombinedOutput()
	})
	if dumpOnce.err != nil {
		t.Fatalf("child dump: %v\n%s", dumpOnce.err, dumpOnce.out)
	}
	return dumpOnce.path
}

func readChild(t *testing.T) *Dump {
	t.Helper()
	f, err := os.Open(childDump(t))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d, err := Read(f)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	return d
}

func TestReadParsesARealDump(t *testing.T) {
	d := readChild(t)
	if d.PtrSize != 8 && d.PtrSize != 4 {
		t.Errorf("PtrSize = %d", d.PtrSize)
	}
	if d.GoVersion != runtime.Version() || d.GoArch != runtime.GOARCH {
		t.Errorf("dump says %s/%s, this test runs %s/%s", d.GoVersion, d.GoArch, runtime.Version(), runtime.GOARCH)
	}
	if len(d.Objects) == 0 || len(d.Roots) == 0 || len(d.Buckets) == 0 || len(d.Samples) == 0 {
		t.Fatalf("objects %d, roots %d, buckets %d, samples %d: want all > 0", len(d.Objects), len(d.Roots), len(d.Buckets), len(d.Samples))
	}
	if d.MemStats.HeapAlloc == 0 {
		t.Error("MemStats.HeapAlloc = 0")
	}
	for i := 1; i < len(d.Objects); i++ {
		if d.Objects[i-1].Addr >= d.Objects[i].Addr {
			t.Fatalf("objects not sorted at %d", i)
		}
	}
}

// AC2: the kept buffer is reachable from its package variable, with
// allocKept as its site and the path variable -> holder -> buffer; the
// dropped one is garbage.
func TestWalkFindsTheKeptBuffer(t *testing.T) {
	d := readChild(t)
	// go test links its binary without a symbol table: then the root is
	// checked by the address the child wrote, and names stay offsets.
	syms, err := LoadSymbols(os.Args[0], d)
	if err != nil {
		t.Logf("no symbols, roots by offset: %v", err)
	}
	raw, err := os.ReadFile(childDump(t) + ".addr")
	if err != nil {
		t.Fatal(err)
	}
	varAddr, _ := strconv.ParseUint(string(raw), 10, 64)
	kept, dropped := -1, -1
	for i, o := range d.Objects {
		if o.Size < bufSize {
			continue
		}
		site := SiteString(d.Site(i), 1)
		switch {
		case strings.Contains(site, "heapdump.allocKept "):
			kept = i
		case strings.Contains(site, "heapdump.allocDropped "):
			dropped = i
		}
	}
	if kept < 0 || dropped < 0 {
		t.Fatalf("buffers by site: kept %d, dropped %d (want both found)", kept, dropped)
	}
	if !d.Reachable(kept) {
		t.Error("the kept buffer is not reachable")
	}
	if d.Reachable(dropped) {
		root, objs, _ := d.PathTo(dropped)
		t.Errorf("the dropped buffer is reachable from %s via %d objects", d.RootName(root, syms), len(objs))
	}
	root, objs, ok := d.PathTo(kept)
	if !ok {
		t.Fatal("no path to the kept buffer")
	}
	if root.Kind != "bss" || d.BSSAddr+root.Offset != varAddr {
		t.Errorf("root = %s at %#x, want bss at keptHolder's %#x", d.RootName(root, syms), d.BSSAddr+root.Offset, varAddr)
	}
	if name := d.RootName(root, syms); syms != nil && !strings.HasSuffix(name, "heapdump.keptHolder") {
		t.Errorf("root = %q, want bss:…heapdump.keptHolder", name)
	}
	if len(objs) != 2 || objs[1] != kept || d.Objects[objs[0]].Size < 8 {
		t.Errorf("path = %v, want [holder, buffer %d]", objs, kept)
	}

	hs := d.Holders("allocKept", syms)
	if len(hs) != 1 || hs[0].Root != d.RootName(root, syms) || hs[0].Objects != 1 {
		t.Errorf("Holders(allocKept) = %+v, want one held by keptHolder", hs)
	}
	if hs := d.Holders("allocDropped", syms); len(hs) != 0 {
		t.Errorf("Holders(allocDropped) = %+v, want none (garbage)", hs)
	}

	sites, sum := d.Sites(2)
	if sum.LiveBytes == 0 || sum.GarbageBytes < bufSize || sum.LiveObjects == 0 {
		t.Errorf("summary %+v: want live bytes and at least the dropped buffer as garbage", sum)
	}
	found := false
	for _, s := range sites {
		if strings.Contains(s.Site, "allocKept") && s.Bytes >= bufSize {
			found = true
		}
		if strings.Contains(s.Site, "allocDropped") {
			t.Errorf("site %q counted as live", s.Site)
		}
	}
	if !found {
		t.Error("Sites has no allocKept entry")
	}
}

func TestReadRefusesOtherFiles(t *testing.T) {
	for name, in := range map[string][]byte{
		"empty":     nil,
		"text":      []byte("hello\n"),
		"truncated": []byte(Header + "\x06"),
		"bad tag":   []byte(Header + "\x63"),
	} {
		if _, err := Read(bytes.NewReader(in)); err == nil {
			t.Errorf("%s: Read succeeded", name)
		}
	}
}
