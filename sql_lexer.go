package kingbase

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type sqlTokenKind uint8

const (
	sqlWord sqlTokenKind = iota
	sqlString
	sqlQuotedIdentifier
	sqlComment
	sqlBind
	sqlSemicolon
)

type sqlToken struct {
	kind       sqlTokenKind
	start, end int
	name       string
	ordinal    int
	unclosed   bool
}

// sqlTokens identifies protected SQL regions before interpreting bind markers.
// It does not attempt to validate the server's SQL grammar.
func sqlTokens(query string, mode Mode) []sqlToken {
	var tokens []sqlToken
	for i := 0; i < len(query); {
		start := i
		switch {
		case strings.HasPrefix(query[i:], "--") || mode == ModeMySQL && query[i] == '#':
			if n := strings.IndexAny(query[i:], "\r\n"); n >= 0 {
				i += n
			} else {
				i = len(query)
			}
			tokens = append(tokens, sqlToken{kind: sqlComment, start: start, end: i})
		case strings.HasPrefix(query[i:], "/*"):
			i += 2
			depth := 1
			for i < len(query) && depth > 0 {
				if strings.HasPrefix(query[i:], "/*") {
					depth++
					i += 2
				} else if strings.HasPrefix(query[i:], "*/") {
					depth--
					i += 2
				} else {
					i++
				}
			}
			tokens = append(tokens, sqlToken{kind: sqlComment, start: start, end: i, unclosed: depth != 0})
		case (query[i] == 'q' || query[i] == 'Q') && i+2 < len(query) && query[i+1] == '\'':
			close := query[i+2]
			if n := strings.IndexByte("[{(<", close); n >= 0 {
				close = "]})>"[n]
			}
			closed := false
			if n := strings.Index(query[i+3:], string([]byte{close, '\''})); n >= 0 {
				i += 3 + n + 2
				closed = true
			} else {
				i = len(query)
			}
			tokens = append(tokens, sqlToken{kind: sqlString, start: start, end: i, unclosed: !closed})
		case query[i] == '$' && oracleDollarQuoteEnd(query, i) > i:
			i = oracleDollarQuoteEnd(query, i)
			tokens = append(tokens, sqlToken{kind: sqlString, start: start, end: i})
		case query[i] == '\'' || (query[i] == 'e' || query[i] == 'E') && i+1 < len(query) && query[i+1] == '\'':
			escape := query[i] != '\''
			closed := false
			if escape {
				i++
			}
			i++
			for i < len(query) {
				if escape && query[i] == '\\' && i+1 < len(query) {
					i += 2
					continue
				}
				if query[i] == '\'' {
					i++
					if i >= len(query) || query[i] != '\'' {
						closed = true
						break
					}
				}
				i++
			}
			tokens = append(tokens, sqlToken{kind: sqlString, start: start, end: i, unclosed: !closed})
		case query[i] == '"' || query[i] == '`':
			quote := query[i]
			closed := false
			i++
			for i < len(query) {
				if query[i] == quote {
					i++
					if i >= len(query) || query[i] != quote {
						closed = true
						break
					}
				}
				i++
			}
			tokens = append(tokens, sqlToken{kind: sqlQuotedIdentifier, start: start, end: i, unclosed: !closed})
		case strings.HasPrefix(query[i:], "::") || strings.HasPrefix(query[i:], ":=") || strings.HasPrefix(query[i:], "@@"):
			i += 2
		case query[i] == '?':
			i++
			tokens = append(tokens, sqlToken{kind: sqlBind, start: start, end: i})
		case query[i] == ':' || query[i] == '$' || query[i] == '@':
			marker := query[i]
			i++
			begin := i
			for i < len(query) && query[i] >= '0' && query[i] <= '9' {
				i++
			}
			if i > begin {
				n := 0
				if marker == '$' {
					n, _ = strconv.Atoi(query[begin:i])
					if n <= 0 {
						n = -1
					}
				}
				tokens = append(tokens, sqlToken{kind: sqlBind, start: start, end: i, ordinal: n})
				continue
			}
			if marker == '$' {
				continue
			}
			for i < len(query) {
				r, n := utf8.DecodeRuneInString(query[i:])
				if !unicode.IsLetter(r) && !(i > begin && (unicode.IsDigit(r) || r == '_' || r == '$' || r == '#')) {
					break
				}
				i += n
			}
			if i > begin {
				tokens = append(tokens, sqlToken{kind: sqlBind, start: start, end: i, name: query[begin:i]})
			}
		case query[i] == ';':
			i++
			tokens = append(tokens, sqlToken{kind: sqlSemicolon, start: start, end: i})
		default:
			r, n := utf8.DecodeRuneInString(query[i:])
			if unicode.IsLetter(r) || r == '_' {
				i += n
				for i < len(query) {
					r, n = utf8.DecodeRuneInString(query[i:])
					if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
						break
					}
					i += n
				}
				tokens = append(tokens, sqlToken{kind: sqlWord, start: start, end: i})
			} else {
				i += n
			}
		}
	}
	return tokens
}

func sqlFirstWord(query string, mode Mode) string {
	for _, t := range sqlTokens(query, mode) {
		if t.kind == sqlComment {
			continue
		}
		if t.kind == sqlWord {
			return strings.ToUpper(query[t.start:t.end])
		}
		return ""
	}
	return ""
}

// Only independent query statements are split. Procedure definitions, anonymous
// blocks, transaction control and parameterized batches keep their server path.
func sqlQueryBatch(query string, mode Mode) []string {
	start := 0
	var parts []string
	for _, t := range sqlTokens(query, mode) {
		if t.unclosed {
			return nil
		}
		if t.kind == sqlSemicolon {
			if p := strings.TrimSpace(query[start:t.start]); sqlFirstWord(p, mode) != "" {
				parts = append(parts, p)
			}
			start = t.end
		}
	}
	if p := strings.TrimSpace(query[start:]); sqlFirstWord(p, mode) != "" {
		parts = append(parts, p)
	}
	if len(parts) < 2 {
		return nil
	}
	for _, p := range parts {
		switch sqlFirstWord(p, mode) {
		case "SELECT", "VALUES", "SHOW":
		default:
			return nil
		}
	}
	return parts
}
