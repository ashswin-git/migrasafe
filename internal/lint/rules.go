package lint

const (
	Error   = "error"
	Warning = "warning"
)

type Rule struct {
	ID, Severity, Summary, Fix string
	Supabase                   bool // only active in Supabase mode
}

// Rules is the catalogue, in the order shown by --rules.
var Rules = []Rule{
	{ID: "drop-data", Severity: Error, Summary: "DROP TABLE, DROP COLUMN, DROP SCHEMA or TRUNCATE permanently deletes data",
		Fix: "stop using it in the app first, take a backup, then drop it in a later migration"},
	{ID: "delete-all", Severity: Error, Summary: "DELETE without a WHERE clause",
		Fix: "add a WHERE clause"},
	{ID: "not-null-no-default", Severity: Error, Summary: "New NOT NULL column without a default fails on a table that has rows",
		Fix: "add a DEFAULT, or add it nullable, backfill, then set NOT NULL"},
	{ID: "concurrent-in-tx", Severity: Error, Summary: "CONCURRENTLY cannot run inside a transaction",
		Fix: "move it to its own migration that runs outside a transaction"},
	{ID: "syntax", Severity: Error, Summary: "Unterminated quote or comment",
		Fix: "close it; statements after this point were not checked"},
	{ID: "missing-rls", Severity: Error, Supabase: true, Summary: "Table in the public schema without row level security",
		Fix: "ALTER TABLE ... ENABLE ROW LEVEL SECURITY, then add policies"},
	{ID: "open-write-policy", Severity: Error, Supabase: true, Summary: "Policy lets clients write any row because its condition is just true",
		Fix: "compare the row's owner, for example (select auth.uid()) = user_id"},
	{ID: "definer-search-path", Severity: Warning, Summary: "SECURITY DEFINER function without a fixed search_path can be hijacked",
		Fix: "add SET search_path = '' and schema-qualify names in the body"},
	{ID: "index-lock", Severity: Warning, Summary: "Creating, dropping or rebuilding an index without CONCURRENTLY blocks the table",
		Fix: "use CONCURRENTLY, outside a transaction"},
	{ID: "table-rewrite", Severity: Warning, Summary: "Rewrites the table under an ACCESS EXCLUSIVE lock",
		Fix: "add a nullable column, backfill in batches, then switch over"},
	{ID: "validate-lock", Severity: Warning, Summary: "New constraint scans existing rows while holding a lock",
		Fix: "add it NOT VALID, then run VALIDATE CONSTRAINT in a separate transaction"},
	{ID: "unique-lock", Severity: Warning, Summary: "UNIQUE or PRIMARY KEY builds its index under an ACCESS EXCLUSIVE lock",
		Fix: "create a unique index CONCURRENTLY, then ADD CONSTRAINT ... USING INDEX"},
	{ID: "set-not-null", Severity: Warning, Summary: "SET NOT NULL scans the whole table under an ACCESS EXCLUSIVE lock",
		Fix: "first add and validate a CHECK (col IS NOT NULL) constraint; PostgreSQL 12+ then skips the scan"},
	{ID: "rename", Severity: Warning, Summary: "Renaming breaks app versions that still use the old name",
		Fix: "add the new name, move the app over, then remove the old one"},
	{ID: "update-all", Severity: Warning, Summary: "UPDATE without a WHERE clause locks every row in one transaction",
		Fix: "backfill in batches"},
	{ID: "bad-ignore", Severity: Warning, Summary: "migrasafe:ignore comment names no rule or an unknown rule",
		Fix: "use a rule id from migrasafe --rules"},
}

// Lookup returns the rule with the given id.
func Lookup(id string) (Rule, bool) {
	for _, r := range Rules {
		if r.ID == id {
			return r, true
		}
	}
	return Rule{}, false
}
