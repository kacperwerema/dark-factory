//go:build heapdump

package viewer

import (
	"os"
	"runtime"
	"strconv"
)

// A sandbox viewer built with -tags heapdump serves /debug/pprof/heapdump
// (same gate as the other profiles: the owner, on loopback) and samples
// allocations at ISSUE_VIEWER_MEMPROFILERATE bytes, so more heap objects in
// a dump carry their allocation site. cmd/viewer-memory's replay builds it;
// a release never does (docs/testing.md#measuring-viewer-memory).
func init() {
	if n, err := strconv.Atoi(os.Getenv("ISSUE_VIEWER_MEMPROFILERATE")); err == nil && n > 0 {
		runtime.MemProfileRate = n
	}
	heapDump = serveHeapDump
}
