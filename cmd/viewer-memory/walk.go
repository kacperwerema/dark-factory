package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/kacperwerema/dark-factory/internal/heapdump"
)

func cmdWalk(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("walk", flag.ContinueOnError)
	bin := fs.String("bin", "", "the viewer binary that wrote the dump, to name data/bss roots by symbol")
	top := fs.Int("top", 25, "allocation sites to list")
	depth := fs.Int("depth", 3, "frames per allocation site")
	site := fs.String("site", "", "who holds the live objects allocated where a frame's function or file:line contains this")
	paths := fs.Int("paths", 3, "holders to show with -site")
	// The dump file may come before or after the flags.
	var file string
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		file, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if file == "" && fs.NArg() > 0 {
		file = fs.Arg(0)
	}
	if file == "" {
		return errors.New("name the dump file (viewer-memory dump -o FILE, or replay's SANDBOX/dumps/)")
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	d, err := heapdump.Read(f)
	if err != nil {
		return err
	}
	var syms *heapdump.Symbols
	if *bin != "" {
		if syms, err = heapdump.LoadSymbols(*bin, d); err != nil {
			return err
		}
	}
	report(out, d, syms, *top, *depth, *site, *paths)
	return nil
}

func report(out io.Writer, d *heapdump.Dump, syms *heapdump.Symbols, top, depth int, site string, paths int) {
	sites, sum := d.Sites(depth)
	fmt.Fprintf(out, "dump: %s %s, objects %d, roots %d; runtime HeapAlloc %.1f MB at the dump\n",
		d.GoVersion, d.GoArch, sum.Objects, sum.Roots, mb(d.MemStats.HeapAlloc))
	fmt.Fprintf(out, "live %.1f MB in %d objects, unreachable %.1f MB, live without an allocation site %.1f MB (replay -rate lower samples more)\n\n",
		mb(sum.LiveBytes), sum.LiveObjects, mb(sum.GarbageBytes), mb(sum.UnsampledLiveBytes))
	fmt.Fprintf(out, "== live bytes by allocation site (top %d) ==\n", top)
	for i, s := range sites {
		if i == top {
			break
		}
		fmt.Fprintf(out, "%9.2f MB %7d  %s\n", mb(s.Bytes), s.Objects, s.Site)
	}
	if site == "" {
		return
	}
	hs := d.Holders(site, syms)
	fmt.Fprintf(out, "\n== who holds the live objects allocated at %q ==\n", site)
	if len(hs) == 0 {
		fmt.Fprintln(out, "none reachable (none sampled, or all garbage)")
		return
	}
	for i, h := range hs {
		if i == paths {
			fmt.Fprintf(out, "… %d more roots\n", len(hs)-paths)
			break
		}
		fmt.Fprintf(out, "%d objects, %.2f MB, root %s\n", h.Objects, mb(h.Bytes), h.Root)
		for _, o := range h.Example {
			s := heapdump.SiteString(d.Site(o), depth)
			if s == "" {
				s = "(unsampled)"
			}
			fmt.Fprintf(out, "    -> [%d B] %s\n", d.Objects[o].Size, s)
		}
	}
	if syms == nil {
		fmt.Fprintln(out, "(roots by offset: pass -bin <the viewer binary> to name them)")
	}
}
