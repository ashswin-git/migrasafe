// Package sql splits PostgreSQL scripts into tokenized statements.
package sql

import (
	"regexp"
	"strings"
)

type Kind int

const (
	Word   Kind = iota // unquoted identifier or keyword, lowercased
	Quoted             // "quoted identifier"
	String             // string literal, including dollar quotes
	Number
	Punct
)

type Token struct {
	Kind Kind
	Text string
	Line int
}

// Is reports whether the token is the given keyword or punctuation.
func (t Token) Is(s string) bool {
	return (t.Kind == Word || t.Kind == Punct) && t.Text == s
}

type Statement struct {
	Tokens   []Token
	Comments []string // comments before, inside, or trailing on the last line
}

func (s Statement) Line() int { return s.Tokens[0].Line }

type Problem struct {
	Line    int
	Message string
}

type Script struct {
	Statements []Statement
	Comments   []string // every comment in the file
	Problems   []Problem
}

var (
	downMarker  = regexp.MustCompile("(?i)^--\\s*(\\+goose\\s+down|migrate:down)\\b")
	dollarQuote = regexp.MustCompile("^\\$([A-Za-z_\\x80-\\xff][A-Za-z0-9_\\x80-\\xff]*)?\\$")
)

func isIdentStart(c byte) bool {
	return c == '_' || c >= 0x80 || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// lower folds ASCII only, as PostgreSQL does for unquoted identifiers.
func lower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 32
		}
		return r
	}, s)
}

type splitter struct {
	src     string
	pos     int
	line    int
	out     Script
	cur     Statement
	endLine int // line on which the previous statement ended
	atomic  int // nesting inside a BEGIN ATOMIC function body
}

// Split tokenizes src. It stops at a goose or dbmate "down" section.
func Split(src string) Script {
	s := &splitter{src: strings.TrimPrefix(src, "\ufeff"), line: 1}
	for s.pos < len(s.src) && s.next() {
	}
	s.finish()
	return s.out
}

func (s *splitter) advance(n int) string {
	text := s.src[s.pos : s.pos+n]
	s.line += strings.Count(text, "\n")
	s.pos += n
	return text
}

func (s *splitter) problem(line int, msg string) {
	s.out.Problems = append(s.out.Problems, Problem{line, msg})
}

func (s *splitter) emit(k Kind, text string, line int) {
	s.cur.Tokens = append(s.cur.Tokens, Token{k, text, line})
}

func (s *splitter) finish() {
	if len(s.cur.Tokens) > 0 {
		s.out.Statements = append(s.out.Statements, s.cur)
		s.endLine = s.line
		s.cur = Statement{}
	}
	s.atomic = 0
}

func (s *splitter) comment(text string, line int) {
	s.out.Comments = append(s.out.Comments, text)
	if n := len(s.out.Statements); len(s.cur.Tokens) == 0 && n > 0 && line == s.endLine {
		prev := &s.out.Statements[n-1]
		prev.Comments = append(prev.Comments, text)
		return
	}
	s.cur.Comments = append(s.cur.Comments, text)
}

func (s *splitter) restOfLine() int {
	if i := strings.IndexByte(s.src[s.pos:], '\n'); i >= 0 {
		return i
	}
	return len(s.src) - s.pos
}

// next consumes one lexical element and returns false to stop early.
func (s *splitter) next() bool {
	rest, c, line := s.src[s.pos:], s.src[s.pos], s.line
	switch {
	case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
		s.advance(1)
	case strings.HasPrefix(rest, "--"):
		text := s.advance(s.restOfLine())
		if downMarker.MatchString(text) {
			return false
		}
		s.comment(text, line)
	case strings.HasPrefix(rest, "/*"):
		s.blockComment()
	case c == '\'':
		s.quoted('\'', String, false)
	case c == '"':
		s.quoted('"', Quoted, false)
	case (c == 'e' || c == 'E') && len(rest) > 1 && rest[1] == '\'':
		s.advance(1)
		s.quoted('\'', String, true)
	case c == '$' && dollarQuote.MatchString(rest):
		tag := dollarQuote.FindString(rest)
		end := strings.Index(rest[len(tag):], tag)
		if end < 0 {
			s.problem(line, "unterminated dollar-quoted string "+tag)
			s.advance(len(rest))
			return true
		}
		body := s.advance(len(tag)*2 + end)
		s.emit(String, body[len(tag):len(tag)+end], line)
	case c == '\\' && len(s.cur.Tokens) == 0: // psql meta-command
		s.advance(s.restOfLine())
	case isIdentStart(c):
		n := 1
		for n < len(rest) && (isIdentStart(rest[n]) || isDigit(rest[n]) || rest[n] == '$') {
			n++
		}
		s.word(lower(s.advance(n)), line)
	case isDigit(c):
		n := 1
		for n < len(rest) && (isDigit(rest[n]) || rest[n] == '.' || rest[n] == '_') {
			n++
		}
		s.emit(Number, s.advance(n), line)
	case c == ';':
		s.advance(1)
		if s.atomic > 0 {
			s.emit(Punct, ";", line)
			return true
		}
		copyData := s.isCopyFromStdin()
		s.finish()
		if copyData {
			s.skipCopyData()
		}
	default:
		s.emit(Punct, s.advance(1), line)
	}
	return true
}

func (s *splitter) word(w string, line int) {
	prev := Token{}
	if n := len(s.cur.Tokens); n > 0 {
		prev = s.cur.Tokens[n-1]
	}
	switch {
	case w == "atomic" && prev.Is("begin"):
		s.atomic = 1
	case s.atomic > 0 && w == "case":
		s.atomic++
	case s.atomic > 0 && w == "end":
		s.atomic--
	}
	s.emit(Word, w, line)
}

func (s *splitter) blockComment() {
	line, depth, i := s.line, 1, s.pos+2
	for i < len(s.src) && depth > 0 {
		switch {
		case strings.HasPrefix(s.src[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(s.src[i:], "*/"):
			depth--
			i += 2
		default:
			i++
		}
	}
	if depth > 0 {
		s.problem(line, "unterminated block comment")
	}
	s.comment(s.advance(i-s.pos), line)
}

func (s *splitter) quoted(q byte, kind Kind, escapes bool) {
	line, i := s.line, s.pos+1
	var b strings.Builder
	for i < len(s.src) {
		c := s.src[i]
		if escapes && c == '\\' && i+1 < len(s.src) {
			b.WriteByte(s.src[i+1])
			i += 2
			continue
		}
		if c == q {
			if i+1 < len(s.src) && s.src[i+1] == q {
				b.WriteByte(q)
				i += 2
				continue
			}
			s.advance(i + 1 - s.pos)
			s.emit(kind, b.String(), line)
			return
		}
		b.WriteByte(c)
		i++
	}
	s.problem(line, "unterminated "+string(q)+" quote")
	s.advance(len(s.src) - s.pos)
}

func (s *splitter) isCopyFromStdin() bool {
	t := s.cur.Tokens
	if len(t) == 0 || !t[0].Is("copy") {
		return false
	}
	for i := 1; i < len(t); i++ {
		if t[i].Is("stdin") && t[i-1].Is("from") {
			return true
		}
	}
	return false
}

func (s *splitter) skipCopyData() {
	for s.pos < len(s.src) {
		line := s.advance(s.restOfLine())
		if s.pos < len(s.src) {
			s.advance(1)
		}
		if strings.TrimRight(line, "\r") == "\\." {
			return
		}
	}
}
