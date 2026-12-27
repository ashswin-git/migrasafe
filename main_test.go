package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func cli(stdin string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(args, strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func TestExitCodes(t *testing.T) {
	for _, c := range []struct {
		sql  string
		args []string
		want int
	}{
		{"select 1", []string{"-"}, 0},
		{"drop table a", []string{"-"}, 1},
		{"create index on a (b)", []string{"-"}, 0},
		{"create index on a (b)", []string{"-", "--strict"}, 1},
		{"drop table a", []string{"--ignore", "drop-data", "-"}, 0},
		{"", []string{"--ignore", "nope", "-"}, 2},
		{"", []string{"--format", "xml", "-"}, 2},
		{"", []string{"--supabase", "maybe", "-"}, 2},
		{"", []string{"does-not-exist"}, 2},
		{"", []string{"--bogus"}, 2},
		{"", []string{"--help"}, 0},
	} {
		if got, _, _ := cli(c.sql, c.args...); got != c.want {
			t.Errorf("%v: exit %d, want %d", c.args, got, c.want)
		}
	}
}

func TestExampleProject(t *testing.T) {
	code, out, _ := cli("", "--format", "json", "examples/supabase/migrations")
	var r struct {
		Files, Errors, Warnings int
		Findings                []struct{ Rule, File string }
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if code != 1 || r.Files != 3 || r.Errors != 4 || r.Warnings != 1 {
		t.Fatalf("exit %d: %+v", code, r)
	}
	if code, _, _ := cli("", "--since", "20261220", "--strict", "examples/supabase/migrations"); code != 0 {
		t.Errorf("safe migration: exit %d", code)
	}
	if _, out, _ := cli("", "--supabase", "off", "examples"); strings.Contains(out, "missing-rls") {
		t.Error("--supabase off should turn off RLS checks")
	}
}

func TestGitHubFormat(t *testing.T) {
	_, out, _ := cli("drop table a", "--format", "github", "-")
	if !strings.HasPrefix(out, "::error file=<stdin>,line=1,title=drop-data::DROP TABLE") {
		t.Error(out)
	}
	if got := escapeProp("a,b:c%\n"); got != "a%2Cb%3Ac%25%0A" {
		t.Error(got)
	}
}

func TestDirectoryLoading(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{"1.up.sql": "select 1", "1.down.sql": "drop table a", "notes.txt": "drop table a"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if code, out, _ := cli("", dir); code != 0 || !strings.Contains(out, "1 file(s)") {
		t.Errorf("exit %d: %s", code, out)
	}
	if code, _, _ := cli("", dir, "--include-down"); code != 1 {
		t.Errorf("--include-down: exit %d", code)
	}
	if code, _, _ := cli("", t.TempDir()); code != 2 {
		t.Errorf("empty directory: exit %d", code)
	}
}
