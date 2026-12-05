package viewer

import (
	"io"
	"net/http"
	"net/http/pprof"
	"os"
	"runtime/debug"
	"strings"
)

// The running viewer's goroutine, heap and CPU profiles, so an audit can read
// them without stopping it. Goroutine stacks and heap samples show the
// process's insides, so this is an O route that also stays on loopback: the
// owner's verified identity, enough elsewhere on a public name, doesn't open
// it (docs/API/security.md).

// pprofPublicRefused answers a public request, the owner's included.
const pprofPublicRefused = "refused: profiles answer only on loopback, from a browser signed in at /owner"

// handlePprof serves /debug/pprof/ and its profiles. Importing net/http/pprof
// also registers them on http.DefaultServeMux, which the viewer never serves.
func (s *Server) handlePprof(w http.ResponseWriter, r *http.Request) {
	if publicRequest(r) {
		http.Error(w, pprofPublicRefused, http.StatusForbidden)
		return
	}
	if !s.fromOwner(r) {
		refuseNonOwner(w, r, r.URL.Path)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switch strings.TrimPrefix(r.URL.Path, "/debug/pprof/") {
	case "cmdline":
		pprof.Cmdline(w, r)
	case "profile":
		pprof.Profile(w, r)
	case "symbol":
		pprof.Symbol(w, r)
	case "trace":
		pprof.Trace(w, r)
	case "heapdump":
		// Only a viewer built with -tags heapdump sets heapDump
		// (pprof_heapdump.go); in any other build it is pprof's
		// unknown-profile 404 below.
		if heapDump != nil {
			heapDump(w, r)
			return
		}
		pprof.Index(w, r)
	default:
		// The index, or a named profile (goroutine, heap, …).
		pprof.Index(w, r)
	}
}

// heapDump serves /debug/pprof/heapdump: nil unless the viewer was built
// with -tags heapdump, the sandbox build cmd/viewer-memory's replay makes
// (docs/testing.md#measuring-viewer-memory). The shipped binaries never
// set it.
var heapDump func(http.ResponseWriter, *http.Request)

// serveHeapDump writes debug.WriteHeapDump (the world stops while it
// writes: seconds on a large heap) to a temporary file and streams it.
func serveHeapDump(w http.ResponseWriter, r *http.Request) {
	f, err := os.CreateTemp("", "issue-viewer-heapdump-*")
	if err != nil {
		http.Error(w, "heap dump: "+err.Error(), http.StatusInternalServerError)
		return
	}
	defer os.Remove(f.Name())
	defer f.Close()
	debug.WriteHeapDump(f.Fd())
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		http.Error(w, "heap dump: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="issue-viewer.heapdump"`)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, f)
}
