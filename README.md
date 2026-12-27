# migrasafe

**Will this PostgreSQL migration lose data, lock a busy table, or leave one open to everyone?**

A migration that is instant on your laptop can block every write in production, fail on a table that already has rows, or drop a column for good. On Supabase, a table created without row level security can be readable and writable through the public API. migrasafe reads your `.sql` files and points to each risky line, with a safer way to do it.

It is a single Go program with no dependencies. It never connects to a database or the network.

## Install

Needs Go 1.22 or newer.

```sh
go install github.com/ashswin-git/migrasafe@latest
```

Or build from source:

```sh
git clone https://github.com/ashswin-git/migrasafe.git
cd migrasafe
go build
```

## Use

```sh
migrasafe                                  # finds supabase/migrations, migrations or db/migrations
migrasafe db/changes 0042_add_status.sql   # check specific directories or files
migrasafe --since 20261201                 # report only new migrations
migrasafe --in-transaction --strict        # runner wraps files in a transaction; fail on warnings
pg_dump --schema-only mydb | migrasafe --supabase on -
```

| Option | Effect |
| --- | --- |
| `--since <name>` | Report only files whose name sorts at or after this. Older files are still read for context |
| `--strict` | Exit 1 on warnings too |
| `--format <type>` | `text`, `json`, or `github` for annotations on pull requests |
| `--in-transaction` | Assume your migration tool wraps each file in a transaction |
| `--supabase <mode>` | `auto` (on when a path contains a `supabase` directory), `on` or `off` |
| `--ignore <rules>` | Turn off rules, comma-separated |
| `--include-down` | Also check `*.down.sql` files found in directories |
| `--rules` | List the rules |

Exit codes: `0` no errors, `1` problems found, `2` bad usage or unreadable files.

## Example

The files in [examples](examples/supabase/migrations) contain deliberate mistakes. This is the actual output:

```console
$ ./migrasafe examples/supabase/migrations
examples/supabase/migrations/20261201090000_init.sql
     9  error    missing-rls: table coupons is created without row level security
                 fix: ALTER TABLE ... ENABLE ROW LEVEL SECURITY, then add policies
examples/supabase/migrations/20261215100000_order_status.sql
     2  error    not-null-no-default: adding orders.status as NOT NULL without a default fails if the table has rows
                 fix: add a DEFAULT, or add it nullable, backfill, then set NOT NULL
     3  error    drop-data: DROP COLUMN deletes orders.total and its data
                 fix: stop using it in the app first, take a backup, then drop it in a later migration
     4  warning  index-lock: CREATE INDEX blocks writes to orders until it finishes
                 fix: use CONCURRENTLY, outside a transaction
     5  error    open-write-policy: policy "edit orders" on orders allows writes to any row
                 fix: compare the row's owner, for example (select auth.uid()) = user_id

3 file(s) checked: 4 error(s), 1 warning(s)
```

## Rules

| Rule | Severity | What it finds |
| --- | --- | --- |
| `drop-data` | error | DROP TABLE, DROP COLUMN, DROP SCHEMA or TRUNCATE permanently deletes data |
| `delete-all` | error | DELETE without a WHERE clause |
| `not-null-no-default` | error | New NOT NULL column without a default fails on a table that has rows |
| `concurrent-in-tx` | error | CONCURRENTLY cannot run inside a transaction |
| `syntax` | error | Unterminated quote or comment |
| `missing-rls` | error | Table in the public schema without row level security |
| `open-write-policy` | error | Policy lets clients write any row because its condition is just true |
| `definer-search-path` | warning | SECURITY DEFINER function without a fixed search_path can be hijacked |
| `index-lock` | warning | Creating, dropping or rebuilding an index without CONCURRENTLY blocks the table |
| `table-rewrite` | warning | Rewrites the table under an ACCESS EXCLUSIVE lock |
| `validate-lock` | warning | New constraint scans existing rows while holding a lock |
| `unique-lock` | warning | UNIQUE or PRIMARY KEY builds its index under an ACCESS EXCLUSIVE lock |
| `set-not-null` | warning | SET NOT NULL scans the whole table under an ACCESS EXCLUSIVE lock |
| `rename` | warning | Renaming breaks app versions that still use the old name |
| `update-all` | warning | UPDATE without a WHERE clause locks every row in one transaction |
| `bad-ignore` | warning | migrasafe:ignore comment names no rule or an unknown rule |

`missing-rls` and `open-write-policy` run only in Supabase mode.

migrasafe follows the migrations in order, which avoids common false alarms:

- Indexes, columns and drops on a table created in the same file are not reported, because that table is new.
- Row level security enabled in a later file counts, and so does a policy that is later dropped.
- `SET NOT NULL` is accepted once a matching `CHECK (col IS NOT NULL)` constraint has been validated.
- Text inside strings, comments, function bodies and `COPY` data is not mistaken for SQL statements.
- The down sections of goose and dbmate files are skipped.

## Accept a risk

Put a comment above the statement, or at the end of its line. Any text after the rule is your reason.

```sql
-- migrasafe:ignore drop-data column was never used
alter table orders drop column legacy_note;
```

Separate several rules with commas, without spaces. `migrasafe:ignore-file <rules>` covers the whole file.

## GitHub Actions

```yaml
name: migrations
on: pull_request
jobs:
  check:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version: stable
      - run: go install github.com/ashswin-git/migrasafe@latest
      - run: migrasafe --format github --since 20261201 supabase/migrations
```

Set `--since` to the first migration you want to enforce.

## Limits

- It cannot see table sizes. An `index-lock` warning on a 50-row table is safe to ignore.
- SQL run inside `DO` blocks, function bodies, or `EXECUTE` is not checked, nor are statements that start with `WITH`.
- `table-rewrite` flags every column type change, although some, such as widening a `varchar`, are cheap.
- Files are applied in path order. Unpadded numbers such as `2_x.sql` and `10_x.sql` sort incorrectly.
- `CREATE TABLE IF NOT EXISTS` is treated as creating a new table.

## Tests

```sh
go test ./...
```

The tests cover SQL splitting, every rule, transactions, suppressions, exit codes and the example project.

## License

[MIT](LICENSE)
