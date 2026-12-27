// Command migrasafe checks PostgreSQL migrations before they reach production.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ashswin-git/migrasafe/internal/lint"
)

const usage = "Usage: migrasafe [options] [file-or-directory ...]\n\n" +
	"Checks PostgreSQL migrations for data loss, blocking locks and security gaps.\n" +
	"Without a path it uses supabase/migrations, migrations or db/migrations.\n" +
	"Use - to read SQL from standard input.\n\nOptions:\n"

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("migrasafe", flag.ContinueOnError)
	fl.SetOutput(stderr)
	fl.Usage = func() {
		fmt.Fprint(fl.Output(), usage)
		fl.PrintDefaults()
	}
	format := fl.String("format", "text", "output format: text, json or github")
	strict := fl.Bool("strict", false, "exit 1 on warnings too")
	inTx := fl.Bool("in-transaction", false, "assume the migration runner wraps each file in a transaction")
	supabase := fl.String("supabase", "auto", "Supabase security rules: auto, on or off")
	ignore := fl.String("ignore", "", "comma-separated rule ids to turn off")
	since := fl.String("since", "", "report only files whose name sorts at or after this, such as 20261201")
	down := fl.Bool("include-down", false, "also check *.down.sql files found in directories")
	rules := fl.Bool("rules", false, "list the rules and exit")

	var paths []string
	for rest := args; ; {
		if err := fl.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if fl.NArg() == 0 {
			break
		}
		paths = append(paths, fl.Arg(0))
		rest = fl.Args()[1:]
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "migrasafe:", err)
		return 2
	}

	if *rules {
		for _, r := range lint.Rules {
			fmt.Fprintf(stdout, "%-20s %-8s %s\n", r.ID, r.Severity, r.Summary)
		}
		return 0
	}
	if *format != "text" && *format != "json" && *format != "github" {
		return fail(fmt.Errorf("unknown format %q", *format))
	}
	if *supabase != "auto" && *supabase != "on" && *supabase != "off" {
		return fail(fmt.Errorf("--supabase must be auto, on or off"))
	}
	var off []string
	if *ignore != "" {
		off = strings.Split(*ignore, ",")
		for _, id := range off {
			if _, ok := lint.Lookup(id); !ok {
				return fail(fmt.Errorf("unknown rule %q; see --rules", id))
			}
		}
	}

	files, err := load(paths, *down, stdin)
	if err != nil {
		return fail(err)
	}
	findings := lint.Run(files, lint.Options{
		Supabase:      *supabase == "on" || *supabase == "auto" && looksLikeSupabase(files),
		InTransaction: *inTx,
		Ignore:        off,
		Since:         *since,
	})
	nErr, nWarn := 0, 0
	for _, f := range findings {
		if f.Severity == lint.Error {
			nErr++
		} else {
			nWarn++
		}
	}
	switch *format {
	case "json":
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		if err := enc.Encode(map[string]any{"files": len(files), "errors": nErr, "warnings": nWarn, "findings": findings}); err != nil {
			return fail(err)
		}
	case "github":
		for _, f := range findings {
			fmt.Fprintf(stdout, "::%s file=%s,line=%d,title=%s::%s\n", f.Severity, escapeProp(filepath.ToSlash(f.File)), f.Line, f.Rule, escapeData(f.Message+". Fix: "+f.Fix))
		}
	default:
		last := ""
		for _, f := range findings {
			if f.File != last {
				fmt.Fprintln(stdout, f.File)
				last = f.File
			}
			fmt.Fprintf(stdout, "  %4d  %-7s  %s: %s\n                 fix: %s\n", f.Line, f.Severity, f.Rule, f.Message, f.Fix)
		}
		if len(findings) > 0 {
			fmt.Fprintln(stdout)
		}
		fmt.Fprintf(stdout, "%d file(s) checked: %d error(s), %d warning(s)\n", len(files), nErr, nWarn)
	}
	if nErr > 0 || *strict && nWarn > 0 {
		return 1
	}
	return 0
}

func escapeData(s string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(s)
}

func escapeProp(s string) string {
	return strings.NewReplacer(":", "%3A", ",", "%2C").Replace(escapeData(s))
}

func load(paths []string, down bool, stdin io.Reader) ([]lint.File, error) {
	if len(paths) == 0 {
		for _, d := range []string{"supabase/migrations", "migrations", "db/migrations"} {
			if info, err := os.Stat(d); err == nil && info.IsDir() {
				paths = []string{d}
				break
			}
		}
		if len(paths) == 0 {
			return nil, errors.New("no migrations directory found; pass a file or directory")
		}
	}
	var files []lint.File
	seen := map[string]bool{}
	add := func(p string) error {
		p = filepath.Clean(p)
		if seen[p] {
			return nil
		}
		seen[p] = true
		b, err := os.ReadFile(p)
		if err == nil {
			files = append(files, lint.File{Path: p, SQL: string(b)})
		}
		return err
	}
	for _, p := range paths {
		if p == "-" {
			if seen["-"] {
				continue
			}
			seen["-"] = true
			b, err := io.ReadAll(stdin)
			if err != nil {
				return nil, err
			}
			files = append(files, lint.File{Path: "<stdin>", SQL: string(b)})
			continue
		}
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			if err := add(p); err != nil {
				return nil, err
			}
			continue
		}
		err = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := strings.ToLower(d.Name())
			if d.IsDir() || !strings.HasSuffix(name, ".sql") {
				return nil
			}
			if !down && (strings.HasSuffix(name, ".down.sql") || name == "down.sql") {
				return nil
			}
			return add(path)
		})
		if err != nil {
			return nil, err
		}
	}
	if len(files) == 0 {
		return nil, errors.New("no .sql files found")
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func looksLikeSupabase(files []lint.File) bool {
	for _, f := range files {
		abs, err := filepath.Abs(f.Path)
		if err != nil {
			continue
		}
		for _, part := range strings.Split(filepath.ToSlash(filepath.Dir(abs)), "/") {
			if part == "supabase" {
				return true
			}
		}
	}
	return false
}
