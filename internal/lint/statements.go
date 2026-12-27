package lint

import (
	"fmt"
	"strings"

	"github.com/ashswin-git/migrasafe/internal/sql"
)

func (l *linter) statement(c *cursor) {
	line := c.peek().Line
	switch {
	case c.accept("create"):
		l.create(c, line)
	case c.accept("alter", "table"):
		l.alterTable(c)
	case c.accept("alter", "function"):
		name := c.name()
		if has(c.rest(), "set", "search_path") || has(c.rest(), "security", "invoker") {
			l.clear("func|" + name + "|")
		}
	case c.accept("drop"):
		l.drop(c, line)
	case c.accept("truncate"):
		c.accept("table")
		for _, t := range c.names() {
			if !l.created[t] {
				l.report("drop-data", line, "TRUNCATE deletes every row in "+t)
			}
		}
	case c.accept("delete", "from"):
		c.accept("only")
		if t := c.name(); !l.created[t] && !has(c.rest(), "where") {
			l.report("delete-all", line, "DELETE without WHERE removes every row in "+t)
		}
	case c.accept("update"):
		c.accept("only")
		if t := c.name(); !l.created[t] && !has(c.rest(), "where") {
			l.report("update-all", line, "UPDATE without WHERE touches every row in "+t)
		}
	case c.accept("reindex"):
		opts := c.group()
		if hasWord(opts, "concurrently") || has(c.rest(), "concurrently") {
			l.concurrently(line, "REINDEX CONCURRENTLY")
		} else {
			l.report("index-lock", line, "REINDEX blocks writes while it runs")
		}
	case c.accept("cluster"):
		l.report("table-rewrite", line, "CLUSTER rewrites the table")
	case c.accept("vacuum"):
		opts := c.group()
		if hasWord(opts, "full") || c.accept("full") {
			l.report("table-rewrite", line, "VACUUM FULL rewrites the table")
		}
	}
}

func hasWord(t []sql.Token, w string) bool {
	for _, tok := range t {
		if tok.Is(w) {
			return true
		}
	}
	return false
}

// clear drops pending findings whose key starts with prefix.
func (l *linter) clear(prefix string) {
	for k := range l.pending {
		if strings.HasPrefix(k, prefix) {
			delete(l.pending, k)
		}
	}
}

func (l *linter) concurrently(line int, what string) {
	if l.inTx {
		l.report("concurrent-in-tx", line, what+" fails inside a transaction")
	}
}

func (l *linter) create(c *cursor, line int) {
	c.accept("or", "replace")
	switch {
	case c.accept("unique", "index"), c.accept("index"):
		l.createIndex(c, line)
	case c.accept("function"), c.accept("procedure"):
		name := c.name()
		args := c.group()
		n := 0
		if len(args) > 0 {
			n = len(splitCommas(args))
		}
		key := fmt.Sprintf("func|%s|%d", name, n)
		delete(l.pending, key)
		if has(c.rest(), "security", "definer") && !has(c.rest(), "set", "search_path") {
			l.pending[key] = l.make("definer-search-path", line, "SECURITY DEFINER function "+name+" has no fixed search_path")
		}
	case c.accept("policy"):
		l.createPolicy(c, line)
	default:
		temp := false
		for c.acceptAny("global", "local", "temporary", "temp", "unlogged") {
			temp = temp || !c.t[c.i-1].Is("unlogged")
		}
		if !c.accept("table") {
			return
		}
		c.accept("if", "not", "exists")
		name := c.name()
		known := l.tables[name]
		l.created[name] = true
		if temp || known || strings.Contains(name, ".") {
			return
		}
		l.tables[name] = true
		l.pending["rls|"+name] = l.make("missing-rls", line, "table "+name+" is created without row level security")
	}
}

func (l *linter) createIndex(c *cursor, line int) {
	concurrent := c.accept("concurrently")
	if !c.seek("on") {
		return
	}
	if concurrent {
		l.concurrently(line, "CREATE INDEX CONCURRENTLY")
		return
	}
	// ON ONLY makes an empty parent index on a partitioned table.
	if c.accept("only") {
		return
	}
	if t := c.name(); !l.created[t] {
		l.report("index-lock", line, "CREATE INDEX blocks writes to "+t+" until it finishes")
	}
}

func (l *linter) createPolicy(c *cursor, line int) {
	policy := c.name()
	if !c.accept("on") {
		return
	}
	table := c.name()
	key := "policy|" + table + "|" + policy
	delete(l.pending, key)
	if has(c.rest(), "as", "restrictive") || has(c.rest(), "for", "select") {
		return
	}
	to := &cursor{t: c.rest()}
	if to.seek("to") {
		clients := false
		for _, r := range to.names() {
			clients = clients || r == "public" || r == "anon" || r == "authenticated"
		}
		if !clients {
			return
		}
	}
	using, check := &cursor{t: c.rest()}, &cursor{t: c.rest()}
	open := false
	hasCheck := check.seek("with", "check")
	if hasCheck {
		open = isTrue(check.group())
	}
	if using.seek("using") && isTrue(using.group()) {
		// USING (true) also lets clients delete, or pick any row to update.
		open = open || !hasCheck || !has(c.rest(), "for", "insert")
	}
	if open {
		l.pending[key] = l.make("open-write-policy", line, fmt.Sprintf("policy %q on %s allows writes to any row", policy, table))
	}
}

func isTrue(t []sql.Token) bool {
	for len(t) > 2 && t[0].Is("(") && t[len(t)-1].Is(")") {
		t = t[1 : len(t)-1]
	}
	return len(t) == 1 && t[0].Is("true")
}

func (l *linter) drop(c *cursor, line int) {
	switch {
	case c.accept("table"):
		c.accept("if", "exists")
		for _, t := range c.names() {
			if !l.created[t] {
				l.report("drop-data", line, "DROP TABLE deletes "+t+" and its data")
			}
			l.forgetTable(t)
		}
	case c.accept("schema"):
		c.accept("if", "exists")
		for _, s := range c.names() {
			if has(c.rest(), "cascade") {
				l.report("drop-data", line, "DROP SCHEMA CASCADE deletes everything in "+s)
			}
		}
	case c.accept("index"):
		if c.accept("concurrently") {
			l.concurrently(line, "DROP INDEX CONCURRENTLY")
			return
		}
		c.accept("if", "exists")
		l.report("index-lock", line, "DROP INDEX "+strings.Join(c.names(), ", ")+" locks its table against reads and writes")
	case c.accept("policy"):
		c.accept("if", "exists")
		policy := c.name()
		if c.accept("on") {
			delete(l.pending, "policy|"+c.name()+"|"+policy)
		}
	case c.accept("function"):
		c.accept("if", "exists")
		l.clear("func|" + c.name() + "|")
	}
}

func (l *linter) forgetTable(t string) {
	delete(l.tables, t)
	delete(l.created, t)
	delete(l.pending, "rls|"+t)
	l.clear("policy|" + t + "|")
	for k := range l.checks {
		if strings.HasPrefix(k, t+"|") {
			delete(l.checks, k)
		}
	}
}
