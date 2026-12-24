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
	sqlMySQLVariable
	sqlSemicolon
)

type sqlToken struct {
	kind       sqlTokenKind
	start, end int
	name       string
	ordinal    int
	unclosed   bool
}

// An unquoted MySQL @name is a bind only when the caller supplied that
// exact name. @@system variables and quoted variable names never bind.
func (t sqlToken) isBind(named map[string]interface{}) bool {
	if t.kind == sqlMySQLVariable && t.name != "" {
		_, supplied := named[t.name]
		return supplied
	}
	return t.kind == sqlBind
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
		case mode == ModeMySQL && query[i] == '@':
			i++
			system := i < len(query) && query[i] == '@'
			if system {
				i++
			}
			begin := i
			for i < len(query) {
				r, n := utf8.DecodeRuneInString(query[i:])
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '$' && r != '.' {
					break
				}
				i += n
			}
			t := sqlToken{kind: sqlMySQLVariable, start: start, end: i}
			if !system {
				t.name = query[begin:i]
			}
			tokens = append(tokens, t)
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

func sqlDirectiveComment(raw string) bool {
	return strings.HasPrefix(raw, "/*+") || strings.HasPrefix(raw, "/*!") || strings.HasPrefix(raw, "--+")
}

// An unprepared pool already sends unsplit queries directly to KES.
func sqlQueryBatch(query string, mode Mode) []string {
	parts, _ := classifySQLBatch(query, mode)
	return parts
}

// Split only batches of recognized queries. If a query batch also contains
// an unclassified fragment, send it whole without caching a failed prepare.
// DML, procedure bodies and transaction control retain their original path.
func classifySQLBatch(query string, mode Mode) (parts []string, direct bool) {
	if !strings.Contains(query, ";") {
		return nil, false
	}
	// KES rejects some Unicode whitespace and vertical tabs as SQL input.
	const space = " \t\r\n\f"
	start, pos := 0, 0
	var inQuery, nonempty bool
	// Apply the same checks to the tail, even without a final semicolon.
	end := sqlToken{kind: sqlSemicolon, start: len(query), end: len(query)}
	for _, t := range append(sqlTokens(query, mode), end) {
		if t.unclosed {
			return nil, false
		}
		// Numbers and punctuation may live entirely between lexer tokens.
		if !inQuery {
			if gap := strings.Trim(query[pos:t.start], space); gap != "" {
				nonempty = true
				if strings.Trim(gap, space+"(") != "" {
					direct = true
				}
			}
		}
		pos = t.end
		if t.kind == sqlSemicolon {
			if inQuery {
				parts = append(parts, strings.Trim(query[start:t.start], space))
			} else if nonempty {
				direct = true
			}
			start = t.end
			inQuery, nonempty = false, false
			continue
		}
		if inQuery {
			continue
		}
		switch t.kind {
		case sqlComment:
			nonempty = nonempty || sqlDirectiveComment(query[t.start:t.end])
		case sqlWord:
			switch strings.ToUpper(query[t.start:t.end]) {
			case "SELECT", "VALUES", "SHOW":
				inQuery = true
			default:
				return nil, false
			}
		default:
			direct = true
		}
	}
	if direct {
		return nil, len(parts) > 0
	}
	if len(parts) < 2 {
		return nil, false
	}
	return parts, false
}
