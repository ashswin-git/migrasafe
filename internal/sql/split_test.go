package sql

import (
	"strings"
	"testing"
)

func firstWords(s Script) string {
	var w []string
	for _, st := range s.Statements {
		w = append(w, st.Tokens[0].Text)
	}
	return strings.Join(w, " ")
}

func TestSplitStatements(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"quotes":          {"select 'a;''b'; update \"x;y\" set a=1;", "select update"},
		"escape string":   {"select E'it\\'s; ok'; drop table a", "select drop"},
		"plain backslash": {"select 'a\\'; drop table a", "select drop"},
		"dollar":          {"do $x$ begin; $$ ; end $x$; select 1", "do select"},
		"nested comment":  {"/* a /* ; */ ; */ select 1; -- ; \n drop table b;", "select drop"},
		"atomic body":     {"create function f() returns int begin atomic select case when true then 1 end; select 2; end; drop table a;", "create drop"},
		"copy data":       {"copy t from stdin;\n1\tit's;\n\\.\nselect 1;", "copy select"},
		"psql command":    {"\\set ON_ERROR_STOP on\nselect 1;", "select"},
		"goose down":      {"select 1;\n-- +goose Down\ndrop table a;", "select"},
		"dbmate down":     {"select 1;\n-- migrate:down\ndrop table a;", "select"},
		"bom and blanks":  {"\ufeff;;\n select 1;;", "select"},
		"parameter":       {"select $1; delete from a", "select delete"},
	}
	for name, c := range cases {
		s := Split(c.in)
		if got := firstWords(s); got != c.want || len(s.Problems) > 0 {
			t.Errorf("%s: got %q, problems %v; want %q", name, got, s.Problems, c.want)
		}
	}
}

func TestLinesAndCase(t *testing.T) {
	s := Split("/* a\nb */\nSELECT 'x\ny',\n \"MixedCase\";\nDROP TABLE Foo;")
	if s.Statements[0].Line() != 3 || s.Statements[1].Line() != 6 {
		t.Fatalf("lines: %+v", s.Statements)
	}
	if got := s.Statements[0].Tokens[3]; got.Text != "MixedCase" || got.Line != 5 {
		t.Fatalf("quoted identifier: %+v", got)
	}
	if s.Statements[1].Tokens[2].Text != "foo" {
		t.Fatal("unquoted names should fold to lower case")
	}
}

func TestCommentsAttachToTheRightStatement(t *testing.T) {
	s := Split("select 1; -- trailing\n-- leading\nselect 2;")
	if len(s.Statements[0].Comments) != 1 || !strings.Contains(s.Statements[0].Comments[0], "trailing") {
		t.Fatalf("first: %q", s.Statements[0].Comments)
	}
	if len(s.Statements[1].Comments) != 1 || !strings.Contains(s.Statements[1].Comments[0], "leading") {
		t.Fatalf("second: %q", s.Statements[1].Comments)
	}
}

func TestUnterminated(t *testing.T) {
	for _, in := range []string{"select 'a", "select \"a", "select $$a", "/* a", "select E'a\\"} {
		if p := Split("\n" + in).Problems; len(p) != 1 || p[0].Line != 2 {
			t.Errorf("%q: %v", in, p)
		}
	}
}
