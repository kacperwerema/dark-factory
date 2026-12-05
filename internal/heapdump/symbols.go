package heapdump

import (
	"debug/elf"
	"debug/macho"
	"fmt"
	"sort"
	"strings"
)

// Symbols names data and bss addresses after the binary that wrote the dump,
// so a root reads "bss:…/tracker.issueCache+8" instead of an offset. The
// binary may load at another address than it was linked at (PIE): the dump's
// data segment start and the binary's runtime.data symbol give the slide.
type Symbols struct {
	syms  []symbol
	slide int64
}

type symbol struct {
	name string
	addr uint64
	size uint64
}

// LoadSymbols reads the symbol table of the binary at path (Mach-O or ELF)
// and lines it up with d.
func LoadSymbols(path string, d *Dump) (*Symbols, error) {
	syms, err := readSymbols(path)
	if err != nil {
		return nil, err
	}
	s := &Symbols{syms: syms}
	var data uint64
	for _, sym := range syms {
		if sym.name == "runtime.data" {
			data = sym.addr
			break
		}
	}
	if data == 0 {
		return nil, fmt.Errorf("%s: no runtime.data symbol (a stripped or non-Go binary?)", path)
	}
	s.slide = int64(d.DataAddr) - int64(data)
	sort.Slice(s.syms, func(i, j int) bool { return s.syms[i].addr < s.syms[j].addr })
	return s, nil
}

func readSymbols(path string) ([]symbol, error) {
	if f, err := macho.Open(path); err == nil {
		defer f.Close()
		if f.Symtab == nil {
			return nil, fmt.Errorf("%s: no symbol table", path)
		}
		var out []symbol
		for _, s := range f.Symtab.Syms {
			// Mach-O names carry a leading underscore when the external
			// linker wrote them.
			name := s.Name
			if strings.HasPrefix(name, "_") && strings.Contains(name, ".") {
				name = name[1:]
			}
			out = append(out, symbol{name: name, addr: s.Value})
		}
		return out, nil
	}
	f, err := elf.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%s: neither Mach-O nor ELF: %v", path, err)
	}
	defer f.Close()
	ss, err := f.Symbols()
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	out := make([]symbol, 0, len(ss))
	for _, s := range ss {
		out = append(out, symbol{name: s.Name, addr: s.Value, size: s.Size})
	}
	return out, nil
}

// Name is the symbol holding addr as "name+off", or "" without symbols.
func (s *Symbols) Name(addr uint64) string {
	if s == nil || len(s.syms) == 0 {
		return ""
	}
	a := uint64(int64(addr) - s.slide)
	i := sort.Search(len(s.syms), func(i int) bool { return s.syms[i].addr > a }) - 1
	if i < 0 {
		return ""
	}
	sym := s.syms[i]
	if sym.size > 0 && a >= sym.addr+sym.size {
		return ""
	}
	if a == sym.addr {
		return sym.name
	}
	return fmt.Sprintf("%s+%d", sym.name, a-sym.addr)
}
