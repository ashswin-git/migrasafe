package lint

import (
	"strings"

	"github.com/ashswin-git/migrasafe/internal/sql"
)

// Functions evaluated per row, so a column default using one rewrites the table.
// now() is absent on purpose: it is stable and PostgreSQL 11+ stores it once.
var volatileFuncs = toSet([]string{"gen_random_uuid", "uuid_generate_v1", "uuid_generate_v4", "uuidv4", "uuidv7",
	"random", "clock_timestamp", "timeofday", "nextval"})

func (l *linter) alterTable(c *cursor) {
	c.accept("if", "exists")
	c.accept("only")
	table := c.name()
	c.accept("*")
	for _, action := range splitCommas(c.rest()) {
		if len(action) == 0 {
			continue
		}
		l.alterAction(&cursor{t: action}, table, action[0].Line)
	}
}

func (l *linter) alterAction(c *cursor, table string, line int) {
	isNew := l.created[table]
	switch {
	case c.accept("enable", "row", "level", "security"):
		delete(l.pending, "rls|"+table)
	case c.accept("disable", "row", "level", "security"):
		if !strings.Contains(table, ".") {
			l.pending["rls|"+table] = l.make("missing-rls", line, "row level security is turned off for "+table)
		}
	case c.accept("set", "schema"):
		l.forgetTable(table)
	case c.accept("rename"):
		l.rename(c, table, line, isNew)
	case c.accept("validate", "constraint"):
		key := table + "|" + c.name()
		if chk, ok := l.checks[key]; ok {
			l.checks[key] = [2]string{chk[0], "valid"}
		}
	case c.accept("add"):
		if c.peek().Kind == sql.Word && toSet([]string{"constraint", "primary", "unique", "foreign", "check", "exclude"})[c.peek().Text] {
			l.addConstraint(c, table, line, isNew)
			return
		}
		c.accept("column")
		c.accept("if", "not", "exists")
		if name := c.name(); !isNew {
			l.addColumn(c.rest(), table+"."+name, line)
		}
	case c.accept("drop"):
		if c.accept("constraint") {
			c.accept("if", "exists")
			delete(l.checks, table+"|"+c.name())
			return
		}
		c.accept("column")
		c.accept("if", "exists")
		if name := c.name(); !isNew {
			l.report("drop-data", line, "DROP COLUMN deletes "+table+"."+name+" and its data")
		}
	case c.accept("alter"):
		c.accept("column")
		col := c.name()
		switch {
		case isNew:
		case c.accept("set", "not", "null"):
			for key, chk := range l.checks {
				if strings.HasPrefix(key, table+"|") && chk == [2]string{col, "valid"} {
					return
				}
			}
			l.report("set-not-null", line, "SET NOT NULL scans all of "+table+" to check "+col)
		case c.accept("set", "data", "type"), c.accept("type"):
			l.report("table-rewrite", line, "changing the type of "+table+"."+col+" usually rewrites the table")
		}
	}
}

func (l *linter) rename(c *cursor, table string, line int, isNew bool) {
	if c.accept("constraint") {
		return
	}
	if c.accept("to") {
		next := c.name()
		if !isNew {
			l.report("rename", line, "renaming table "+table+" to "+next+" breaks code using the old name")
		}
		pending := l.pending["rls|"+table]
		_, had := l.pending["rls|"+table]
		l.forgetTable(table)
		l.tables[next] = true
		l.created[next] = isNew
		if had {
			l.pending["rls|"+next] = pending
		}
		return
	}
	c.accept("column")
	if col := c.name(); !isNew {
		l.report("rename", line, "renaming column "+table+"."+col+" breaks code using the old name")
	}
}

func (l *linter) addColumn(def []sql.Token, col string, line int) {
	auto := has(def, "generated") || has(def, "serial") || has(def, "bigserial") || has(def, "smallserial")
	d := find(def, "default")
	switch {
	case auto && !has(def, "virtual"):
		l.report("table-rewrite", line, "adding generated column "+col+" rewrites the table")
	case d >= 0:
		for i := d; i+1 < len(def); i++ {
			if def[i].Kind == sql.Word && volatileFuncs[def[i].Text] && def[i+1].Is("(") {
				l.report("table-rewrite", line, "default "+def[i].Text+"() on "+col+" is computed per row, which rewrites the table")
				break
			}
		}
	case !auto && (has(def, "not", "null") || has(def, "primary", "key")):
		l.report("not-null-no-default", line, "adding "+col+" as NOT NULL without a default fails if the table has rows")
	}
	if has(def, "unique") || has(def, "primary", "key") {
		l.report("unique-lock", line, "the key on "+col+" builds an index while the table is locked")
	}
}

func (l *linter) addConstraint(c *cursor, table string, line int, isNew bool) {
	name := ""
	if c.accept("constraint") {
		name = c.name()
	}
	notValid := has(c.rest(), "not", "valid")
	switch {
	case c.accept("check"):
		t := c.group()
		if name != "" && len(t) == 4 && t[1].Is("is") && t[2].Is("not") && t[3].Is("null") {
			state := "valid"
			if notValid {
				state = ""
			}
			l.checks[table+"|"+name] = [2]string{t[0].Text, state}
		}
		if !isNew && !notValid {
			l.report("validate-lock", line, "new CHECK on "+table+" scans every row while the table is locked")
		}
	case c.accept("foreign", "key"):
		if !isNew && !notValid {
			l.report("validate-lock", line, "new FOREIGN KEY on "+table+" checks every row while blocking writes")
		}
	case c.accept("unique"), c.accept("primary", "key"):
		if !isNew && !has(c.rest(), "using", "index") && !c.accept("using", "index") {
			l.report("unique-lock", line, "new key on "+table+" builds an index while the table is locked")
		}
	case c.accept("exclude"):
		if !isNew {
			l.report("unique-lock", line, "new EXCLUDE constraint on "+table+" builds an index while the table is locked")
		}
	}
}
