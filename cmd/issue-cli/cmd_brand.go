package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/kacperwerema/dark-factory/cmd/issue-cli/templates"
	"github.com/kacperwerema/dark-factory/internal/brandprofile"
)

var brandCommand = &Command{
	Name:      "brand",
	ShortHelp: "The project's brand profile, departments/brand.yaml: name, branding, voice, USP, ICP, legal lines (brand init|check|show)",
	LongHelp: `The brand profile is one checked file per project, departments/brand.yaml
under the project root: the brand's name and tagline, its look (colours,
fonts, logo), how it speaks (tone, style, do and don't, how each TTS voice
must be given a word), its USP, its ICP, the legal lines a piece carries
(for every department, or only the ones named) and the longer docs it rests
on (Marketing's brand.md and icp.md). Every department issue's briefing
carries it, Video's and Marketing's first among them. docs/brand-profile.md
names every field.

  brand init
      Write the empty profile (every field, a comment on each) to
      departments/brand.yaml. Never over an existing one.
  brand check
      Check the profile against the schema: ok, or one line per problem,
      the field named by its path (icp[0].who: missing), and exit 1.
      Required: version, name, voice.tone, usp, icp (each with who). An
      unknown key is refused, so a typo never drops a value.
  brand show [--department <key>]
      Print what a briefing carries: every set field, and the legal lines
      for <key> (default: every department's).`,
	Run: runBrand,
}

func init() {
	registerCommand(brandCommand)
}

func runBrand(ctx *Context, args []string) error {
	usage := &usageError{msg: "usage: issue-cli brand init|check|show [--department <key>] (issue-cli help brand)"}
	fset := newFlagSet("brand", ctx)
	dept := fset.String("department", "", "brand show: the department whose legal lines to show (its key)")
	if err := parseFlagsArgs(ctx, fset, args, exactArgs(1, usage)); err != nil {
		return err
	}
	sub := fset.Arg(0)
	if *dept != "" && sub != "show" {
		return &usageError{msg: "--department goes with brand show only"}
	}
	root, err := brandRoot(ctx)
	if err != nil {
		return err
	}
	switch sub {
	case "init":
		return runBrandInit(ctx, root)
	case "check":
		return runBrandCheck(ctx, root)
	case "show":
		return runBrandShow(ctx, root, *dept)
	}
	return &usageError{msg: fmt.Sprintf("unknown brand command %q: init, check or show", sub)}
}

// brandRoot is the project root the profile sits under: the project's, or
// the working directory with no project (bootstrap mode, run from a root).
func brandRoot(ctx *Context) (string, error) {
	if ctx.Project != nil && ctx.Project.Root() != "" {
		return ctx.Project.Root(), nil
	}
	return os.Getwd()
}

func runBrandInit(ctx *Context, root string) error {
	path := brandprofile.Path(root)
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("brand init never overwrites: %s is there already; edit it and run issue-cli brand check", brandprofile.File)
	}
	data, err := templates.FS.ReadFile("brand/brand.yaml")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Fprintf(ctx.Stdout, "✓ Wrote %s, the empty brand profile\n  Fill it in with the owner (docs/brand-profile.md names every field), then: issue-cli brand check\n", brandprofile.File)
	return nil
}

func runBrandCheck(ctx *Context, root string) error {
	_, ps, err := brandprofile.Load(root)
	if errors.Is(err, brandprofile.ErrNone) {
		fmt.Fprintf(ctx.Stdout, "brand: no profile (%s); issue-cli brand init writes the empty one\n", brandprofile.File)
		return &exitCodeError{Code: 1}
	}
	if err != nil {
		return err
	}
	if len(ps) == 0 {
		fmt.Fprintf(ctx.Stdout, "brand: ok (%s)\n", brandprofile.File)
		return nil
	}
	for _, p := range ps {
		fmt.Fprintf(ctx.Stdout, "✗ %s: %s\n", brandprofile.File, p)
	}
	fmt.Fprintf(ctx.Stdout, "brand: %d problem(s); docs/brand-profile.md names every field\n", len(ps))
	return &exitCodeError{Code: 1}
}

func runBrandShow(ctx *Context, root, dept string) error {
	p, ps, err := brandprofile.Load(root)
	if errors.Is(err, brandprofile.ErrNone) {
		return fmt.Errorf("no brand profile (%s): issue-cli brand init writes the empty one", brandprofile.File)
	}
	if err != nil {
		return err
	}
	if len(ps) > 0 {
		return fmt.Errorf("%w; issue-cli brand check lists each", brandprofile.Error(ps))
	}
	fmt.Fprintln(ctx.Stdout, brandprofile.Brief(p, dept))
	return nil
}
