package lint

import (
	"strings"

	"github.com/ashswin-git/migrasafe/internal/sql"
)

// cursor walks the tokens of one statement or clause.
type cursor struct {
	t []sql.Token
	i int
}

func (c *cursor) peek() sql.Token {
	if c.i < len(c.t) {
		return c.t[c.i]
	}
	return sql.Token{Kind: sql.Punct}
}

// accept consumes the words if they all come next.
func (c *cursor) accept(words ...string) bool {
	if c.i+len(words) > len(c.t) {
		return false
	}
	for k, w := range words {
		if !c.t[c.i+k].Is(w) {
			return false
		}
	}
	c.i += len(words)
	return true
}

func (c *cursor) acceptAny(words ...string) bool {
	for _, w := range words {
		if c.accept(w) {
			return true
		}
	}
	return false
}

func (c *cursor) rest() []sql.Token { return c.t[c.i:] }

// name reads a possibly schema-qualified name. The public schema is dropped,
// so public.users and users are the same table.
func (c *cursor) name() string {
	var parts []string
	for {
		t := c.peek()
		if t.Kind != sql.Word && t.Kind != sql.Quoted {
			break
		}
		parts = append(parts, t.Text)
		c.i++
		if !c.accept(".") {
			break
		}
	}
	if len(parts) == 2 && parts[0] == "public" {
		parts = parts[1:]
	}
	return strings.Join(parts, ".")
}

// names reads a comma-separated list of names.
func (c *cursor) names() []string {
	var out []string
	for {
		c.accept("only")
		n := c.name()
		if n == "" {
			return out
		}
		out = append(out, n)
		c.accept("*")
		if !c.accept(",") {
			return out
		}
	}
}

// seek moves just past the first top-level occurrence of the words.
func (c *cursor) seek(words ...string) bool {
	i := find(c.rest(), words...)
	if i < 0 {
		return false
	}
	c.i += i + len(words)
	return true
}

// find returns the index of a word sequence outside parentheses, or -1.
func find(t []sql.Token, words ...string) int {
	depth := 0
	for i := range t {
		if t[i].Is(")") {
			depth--
		}
		if depth == 0 {
			c := cursor{t, i}
			if c.accept(words...) {
				return i
			}
		}
		if t[i].Is("(") {
			depth++
		}
	}
	return -1
}

func has(t []sql.Token, words ...string) bool { return find(t, words...) >= 0 }

// splitCommas splits on commas outside parentheses and brackets.
func splitCommas(t []sql.Token) [][]sql.Token {
	var out [][]sql.Token
	depth, start := 0, 0
	for i, tok := range t {
		switch {
		case tok.Is("("), tok.Is("["):
			depth++
		case tok.Is(")"), tok.Is("]"):
			depth--
		case tok.Is(",") && depth == 0:
			out = append(out, t[start:i])
			start = i + 1
		}
	}
	return append(out, t[start:])
}

// group returns the tokens inside the parentheses that come next.
func (c *cursor) group() []sql.Token {
	if !c.accept("(") {
		return nil
	}
	depth, start := 1, c.i
	for ; c.i < len(c.t); c.i++ {
		if c.t[c.i].Is("(") {
			depth++
		} else if c.t[c.i].Is(")") {
			depth--
			if depth == 0 {
				c.i++
				return c.t[start : c.i-1]
			}
		}
	}
	return c.t[start:]
}
