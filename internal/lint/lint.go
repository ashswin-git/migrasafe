// Package lint checks PostgreSQL migrations for unsafe operations.
package lint

import (
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/ashswin-git/migrasafe/internal/sql"
)

type Finding struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Fix      string `json:"fix"`
}

type File struct {
	Path string
	SQL  string
}

type Options struct {
	Supabase      bool
	InTransaction bool     // the migration runner wraps each file in a transaction
	Ignore        []string // rule ids to turn off
	Since         string   // report only files whose name sorts at or after this
}

type linter struct {
	opts     Options
	off      map[string]bool
	findings []Finding

	// State that carries across files.
	tables  map[string]bool      // public tables seen so far
	pending map[string]*Finding  // problems a later statement can still fix
	checks  map[string][2]string // table|constraint -> column, "valid" or ""

	// State for the current file.
	file    string
	fileOff map[string]bool
	created map[string]bool
	inTx    bool
	stmtOff map[string]bool
}

// Run lints files in the order given, which should be the order they apply.
func Run(files []File, opts Options) []Finding {
	l := &linter{opts: opts, off: toSet(opts.Ignore), tables: map[string]bool{},
		pending: map[string]*Finding{}, checks: map[string][2]string{}}
	for _, f := range files {
		l.runFile(f)
	}
	for _, p := range l.pending {
		if p != nil {
			l.findings = append(l.findings, *p)
		}
	}
	order := map[string]int{}
	for i, f := range files {
		order[f.Path] = i
	}
	out := []Finding{}
	for _, f := range l.findings {
		if opts.Since == "" || filepath.Base(f.File) >= opts.Since {
			out = append(out, f)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.File != b.File {
			return order[a.File] < order[b.File]
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Rule < b.Rule
	})
	return out
}

func toSet(items []string) map[string]bool {
	m := map[string]bool{}
	for _, i := range items {
		m[i] = true
	}
	return m
}

var (
	ignoreComment = regexp.MustCompile("migrasafe:ignore(-file)?(?:[ \\t]+([^\\s*]+))?")
	noTransaction = regexp.MustCompile("(?i)\\+goose\\s+no\\s+transaction|migrate:up.*transaction:\\s*false")
)

// ignores reads the suppressions in comments, either per statement or per file.
func ignores(comments []string, wholeFile bool) (ids []string, bad []string) {
	for _, c := range comments {
		for _, m := range ignoreComment.FindAllStringSubmatch(c, -1) {
			if (m[1] != "") != wholeFile {
				continue
			}
			if m[2] == "" {
				bad = append(bad, "ignore comment names no rule")
				continue
			}
			for _, id := range strings.Split(m[2], ",") {
				if id == "" {
					continue
				}
				if _, ok := Lookup(id); !ok {
					bad = append(bad, "ignore comment names unknown rule "+id)
				}
				ids = append(ids, id)
			}
		}
	}
	return ids, bad
}

func (l *linter) runFile(f File) {
	script := sql.Split(f.SQL)
	l.file, l.created, l.stmtOff = f.Path, map[string]bool{}, nil
	ids, bad := ignores(script.Comments, true)
	l.fileOff = toSet(ids)
	for _, b := range bad {
		l.report("bad-ignore", 1, b)
	}
	base := l.opts.InTransaction
	for _, c := range script.Comments {
		if noTransaction.MatchString(c) {
			base = false
		}
	}
	l.inTx = base
	for _, st := range script.Statements {
		ids, bad := ignores(st.Comments, false)
		l.stmtOff = toSet(ids)
		for _, b := range bad {
			l.report("bad-ignore", st.Line(), b)
		}
		c := &cursor{t: st.Tokens}
		switch {
		case c.accept("begin"), c.accept("start", "transaction"):
			l.inTx = true
		case c.accept("commit"), c.accept("end"), c.accept("rollback"):
			if !c.accept("to") {
				l.inTx = base
			}
		default:
			l.statement(c)
		}
	}
	l.stmtOff = nil
	for _, p := range script.Problems {
		l.report("syntax", p.Line, p.Message)
	}
}

// make builds a finding, or returns nil when the rule is off or ignored here.
func (l *linter) make(id string, line int, msg string) *Finding {
	r, ok := Lookup(id)
	if !ok {
		panic("unknown rule " + id)
	}
	if r.Supabase && !l.opts.Supabase || l.off[id] || l.fileOff[id] || l.stmtOff[id] {
		return nil
	}
	return &Finding{l.file, line, id, r.Severity, msg, r.Fix}
}

func (l *linter) report(id string, line int, msg string) {
	if f := l.make(id, line, msg); f != nil {
		l.findings = append(l.findings, *f)
	}
}
