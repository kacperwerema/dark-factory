// Command viewer-memory measures a sandbox issue-viewer's memory: replay
// drives one under the board's usual load and samples it, sample takes one
// post-GC reading, dump fetches a heap dump, walk says who holds what in it.
// docs/testing.md#measuring-viewer-memory says when to use which.
//
// It never touches the live viewer: replay starts its own, and sample and
// dump refuse port 8090.
package main

import (
	"fmt"
	"io"
	"os"
)

const usage = `viewer-memory: measure a sandbox issue-viewer's memory (docs/testing.md#measuring-viewer-memory)

  replay -issues DIR [-docs DIR] [-for 2h] [-every 5m] [-dump-at 40m,...] [-dir SANDBOX] [-ref COMMIT] [-rate 4096]
         build a -tags heapdump viewer, run it on a copy of DIR under the board's
         usual load, write SANDBOX/samples.csv (and dumps), print the slope/swing summary
  sample -base URL -cookie IV_OWNER [-pid PID]
         one post-GC reading (heap?debug=1&gc=1, one request) as a CSV row
  dump   -base URL -cookie IV_OWNER -o FILE
         a heap dump from a -tags heapdump viewer
  walk   FILE [-bin VIEWER] [-top 25] [-depth 3] [-site TEXT] [-paths 3]
         live bytes by allocation site; with -site, who holds those objects

Never point sample or dump at the live viewer (port 8090): replay starts a sandbox one.
`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, out, errw io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(errw, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "replay":
		err = cmdReplay(args[1:], out, errw)
	case "sample":
		err = cmdSample(args[1:], out)
	case "dump":
		err = cmdDump(args[1:], out)
	case "walk":
		err = cmdWalk(args[1:], out)
	case "help", "-h", "-help", "--help":
		fmt.Fprint(out, usage)
		return 0
	default:
		fmt.Fprintf(errw, "viewer-memory: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	if err != nil {
		fmt.Fprintf(errw, "viewer-memory %s: %v\n", args[0], err)
		return 1
	}
	return 0
}
