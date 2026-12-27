package lint

import (
	"fmt"
	"strings"
	"testing"
)

func ids(fs []Finding) string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Rule)
	}
	return strings.Join(out, " ")
}

func check(t *testing.T, opts Options, want string, scripts ...string) []Finding {
	t.Helper()
	var files []File
	for i, s := range scripts {
		files = append(files, File{fmt.Sprintf("%d.sql", i+1), s})
	}
	got := Run(files, opts)
	if ids(got) != want {
		t.Errorf("%q\n got  %q\n want %q", scripts, ids(got), want)
	}
	return got
}

func TestStatements(t *testing.T) {
	for in, want := range map[string]string{
		"drop table a, public.b cascade":                            "drop-data drop-data",
		"drop schema x cascade":                                     "drop-data",
		"drop schema x":                                             "",
		"truncate table a, b restart identity":                      "drop-data drop-data",
		"delete from a":                                             "delete-all",
		"delete from a where id = 1":                                "",
		"delete from a using (select 1 where true) b":               "delete-all",
		"update a set x = 1":                                        "update-all",
		"update a set x = 1 where x is null":                        "",
		"insert into a values (1) on conflict do nothing":           "",
		"alter table a drop column b, drop c":                       "drop-data drop-data",
		"alter table a drop constraint b":                           "",
		"alter table a alter b drop not null":                       "",
		"alter table a add column b int not null":                   "not-null-no-default",
		"alter table a add b int primary key":                       "not-null-no-default unique-lock",
		"alter table a add b int check (b is not null)":             "",
		"alter table a add b int not null default 0":                "",
		"alter table a add b timestamptz default now()":             "",
		"alter table a add b uuid default gen_random_uuid()":        "table-rewrite",
		"alter table a add b bigserial not null":                    "table-rewrite",
		"alter table a add b int generated always as (c*2) stored":  "table-rewrite",
		"alter table a add b int generated always as (c*2) virtual": "",
		"alter table a alter column b type bigint":                  "table-rewrite",
		"alter table a alter b set data type bigint":                "table-rewrite",
		"alter table a alter b set not null":                        "set-not-null",
		"alter table a add constraint c check (b > 0)":              "validate-lock",
		"alter table a add constraint c check (b > 0) not valid":    "",
		"alter table a add foreign key (b) references c (id)":       "validate-lock",
		"alter table a add unique (b)":                              "unique-lock",
		"alter table a add constraint c unique using index i":       "",
		"alter table a add constraint c primary key using index i":  "",
		"alter table a rename to b":                                 "rename",
		"alter table a rename b to c":                               "rename",
		"alter table a rename constraint b to c":                    "",
		"create index on a (b)":                                     "index-lock",
		"create unique index if not exists i on only a (b)":         "",
		"create index concurrently i on a (b)":                      "",
		"drop index i":                                              "index-lock",
		"reindex table a":                                           "index-lock",
		"reindex (concurrently) table a":                            "",
		"vacuum full a":                                             "table-rewrite",
		"vacuum (full, analyze) a":                                  "table-rewrite",
		"vacuum a":                                                  "",
		"select 'drop table a; truncate b'":                         "",
		"select 'oops":                                              "syntax",
	} {
		check(t, Options{}, want, in)
	}
}

func TestNewTablesAreExempt(t *testing.T) {
	check(t, Options{}, "", "create table public.a (id int); create index on a (id); alter table a add b int not null, alter id type bigint; drop table a;")
	check(t, Options{}, "index-lock", "create table a (id int);", "create index on a (id);")
	check(t, Options{}, "index-lock", "create table \"A\" (id int); create index on a (id);")
}

func TestTransactions(t *testing.T) {
	const idx = "create index concurrently i on a (b);"
	check(t, Options{}, "concurrent-in-tx", "begin; "+idx+" commit;")
	check(t, Options{}, "concurrent-in-tx", "begin; savepoint s; rollback to s; "+idx)
	check(t, Options{}, "", "begin; commit; "+idx)
	check(t, Options{InTransaction: true}, "concurrent-in-tx concurrent-in-tx", idx+"drop index concurrently i;")
	check(t, Options{InTransaction: true}, "", "-- +goose NO TRANSACTION\n"+idx)
	check(t, Options{InTransaction: true}, "", "-- migrate:up transaction:false\n"+idx)
}

func TestValidatedCheckAllowsSetNotNull(t *testing.T) {
	add := "alter table a add constraint c check (b is not null) not valid;"
	check(t, Options{}, "", add, "alter table a validate constraint c; alter table a alter b set not null; alter table a drop constraint c;")
	check(t, Options{}, "set-not-null", add+"alter table a alter b set not null;")
	check(t, Options{}, "set-not-null", add+"alter table a validate constraint c; alter table a alter z set not null;")
}

func TestRowLevelSecurity(t *testing.T) {
	sb := Options{Supabase: true}
	check(t, Options{}, "", "create table a (id int)")
	check(t, sb, "missing-rls", "create table a (id int)")
	check(t, sb, "", "create table a (id int)", "alter table public.a enable row level security")
	check(t, sb, "", "create table private.a (id int); create temp table b (id int);")
	check(t, sb, "", "create table a (id int); drop table a;")
	check(t, sb, "", "create table a (id int); alter table a rename to b; alter table b enable row level security;")
	check(t, sb, "missing-rls", "create table a (id int); alter table a rename to b;")
	got := check(t, sb, "missing-rls", "create table a (id int); alter table a enable row level security;", "\nalter table a disable row level security")
	if got[0].File != "2.sql" || got[0].Line != 2 {
		t.Errorf("position: %+v", got[0])
	}
	check(t, sb, "", "create table a (id int); alter table a enable row level security;", "create table if not exists a (id int)")
}

func TestPolicies(t *testing.T) {
	sb := Options{Supabase: true}
	for in, want := range map[string]string{
		"create policy p on a using (true)":                                              "open-write-policy",
		"create policy p on a for insert to anon with check ((true))":                    "open-write-policy",
		"create policy p on a for delete to authenticated using (true)":                  "open-write-policy",
		"create policy p on a for update using (true) with check (auth.uid() = user_id)": "open-write-policy",
		"create policy p on a for select using (true)":                                   "",
		"create policy p on a to service_role using (true)":                              "",
		"create policy p on a as restrictive using (true)":                               "",
		"create policy p on a for update using (auth.uid() = user_id)":                   "",
	} {
		check(t, sb, want, in)
	}
	check(t, sb, "", "create policy p on a using (true)", "drop policy if exists p on a")
}

func TestSecurityDefiner(t *testing.T) {
	bad := "create or replace function f(a int, b int) returns int language sql security definer as $$ select 1 $$;"
	check(t, Options{}, "definer-search-path", bad)
	check(t, Options{}, "", strings.Replace(bad, " as ", " set search_path = '' as ", 1))
	check(t, Options{}, "", bad, "alter function f(int, int) set search_path = ''")
	check(t, Options{}, "definer-search-path", bad, "create function f(a int) returns int language sql as $$ select 1 $$")
}

func TestIgnores(t *testing.T) {
	check(t, Options{}, "", "-- migrasafe:ignore drop-data old table\ndrop table a;")
	check(t, Options{}, "drop-data", "drop table a; -- migrasafe:ignore drop-data\ndrop table b;")
	check(t, Options{}, "", "/* migrasafe:ignore not-null-no-default,unique-lock */ alter table a add b int not null unique;")
	check(t, Options{}, "delete-all", "-- migrasafe:ignore-file drop-data\ndrop table a; drop table b; delete from c;")
	check(t, Options{}, "bad-ignore drop-data", "-- migrasafe:ignore drop-dta\ndrop table a;")
	check(t, Options{}, "bad-ignore drop-data", "-- migrasafe:ignore\ndrop table a;")
	check(t, Options{Ignore: []string{"drop-data"}}, "", "drop table a;")
	check(t, Options{Supabase: true}, "", "-- migrasafe:ignore missing-rls\ncreate table a (id int);")
}

func TestSinceKeepsEarlierContext(t *testing.T) {
	check(t, Options{Since: "2", Supabase: true}, "drop-data", "create table a (id int); drop table z;", "drop table b;")
	check(t, Options{Since: "2", Supabase: true}, "", "create table a (id int);", "alter table a enable row level security;")
}

func TestActionLineNumbers(t *testing.T) {
	got := check(t, Options{}, "not-null-no-default drop-data", "alter table a\n  add b int not null,\n  drop c;")
	if got[0].Line != 2 || got[1].Line != 3 {
		t.Errorf("action lines = %d, %d; want 2, 3", got[0].Line, got[1].Line)
	}
}
