package sqlguard

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var dollarQuote = regexp.MustCompile(`^\$(?:[A-Za-z_][A-Za-z_0-9]*)?\$`)

// sqlTokens is a lexical filter, not a full SQL parser. Comments and string
// literals are stripped so they do not trigger SQL001/SQL002 false positives.
func sqlTokens(sql string) []string {
	var result []string
	for i := 0; i < len(sql); {
		switch {
		case unicode.IsSpace(rune(sql[i])):
			i++
		case strings.HasPrefix(sql[i:], "--"):
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case strings.HasPrefix(sql[i:], "/*"):
			i = skipSQLBlockComment(i, sql)
		case sql[i] == '\'' || sql[i] == '"':
			i, result = readSQLQuotedToken(sql, i, result)
		case sql[i] == '$' && dollarQuote.FindString(sql[i:]) != "":
			delimiter := dollarQuote.FindString(sql[i:])
			i += len(delimiter)
			if end := strings.Index(sql[i:], delimiter); end >= 0 {
				i += end + len(delimiter)
			} else {
				i = len(sql)
			}
			result = append(result, "<literal>")
		case unicode.IsLetter(rune(sql[i])) || sql[i] == '_':
			start := i
			for i < len(sql) && (unicode.IsLetter(rune(sql[i])) || unicode.IsDigit(rune(sql[i])) || sql[i] == '_') {
				i++
			}
			result = append(result, strings.ToUpper(sql[start:i]))
		default:
			result = append(result, string(sql[i]))
			i++
		}
	}
	return result
}

func readSQLQuotedToken(sql string, i int, result []string) (int, []string) {
	quote := sql[i]
	start := i
	i++
	for i < len(sql) {
		if sql[i] == quote {
			i++
			if i < len(sql) && sql[i] == quote {
				i++
				continue
			}
			break
		}
		if quote == '\'' && start > 0 && (sql[start-1] == 'E' || sql[start-1] == 'e') && sql[i] == '\\' && i+1 < len(sql) {
			i++
		}
		i++
	}
	if quote == '"' {
		result = append(result, sql[start:i])
	} else {
		result = append(result, "<literal>")
	}
	return i, result
}

func skipSQLBlockComment(i int, sql string) int {
	i += 2
	for depth := 1; i < len(sql) && depth > 0; {
		switch {
		case strings.HasPrefix(sql[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(sql[i:], "*/"):
			depth--
			i += 2
		default:
			i++
		}
	}
	return i
}

func isStatement(tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	switch tokens[0] {
	case "SELECT", "WITH", "INSERT", "UPDATE", "DELETE":
		return true
	}
	return false
}

func isSQLStatement(tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	if isStatement(tokens) {
		return true
	}
	switch tokens[0] {
	case "CREATE", "ALTER", "DROP", "PRAGMA", "VACUUM":
		return true
	}
	return false
}

func wildcardProjection(tokens []string) bool {
	for i, word := range tokens {
		if word != "SELECT" && word != "RETURNING" {
			continue
		}
		start := projectionTokenStart(i+1, tokens)
		if projectionContainsWildcard(tokens, start) {
			return true
		}
	}
	return false
}

func projectionTokenStart(start int, tokens []string) int {
	if start >= len(tokens) || (tokens[start] != "DISTINCT" && tokens[start] != "ALL") {
		return start
	}
	start++
	if start >= len(tokens) || tokens[start] != "ON" {
		return start
	}
	start++
	depth := 0
	for ; start < len(tokens); start++ {
		if tokens[start] == "(" {
			depth++
		} else if tokens[start] == ")" {
			depth--
			if depth == 0 {
				start++
				break
			}
		}
	}
	return start
}

func projectionContainsWildcard(tokens []string, start int) bool {
	depth := 0
	for j := start; j <= len(tokens); j++ {
		end := j == len(tokens)
		if !end && depth == 0 {
			switch tokens[j] {
			case "FROM", "WHERE", "INTO", "ORDER", "GROUP", "LIMIT", "UNION", ";", ")":
				end = true
			}
		}
		if end || (depth == 0 && tokens[j] == ",") {
			item := tokens[start:j]
			if isWildcardProjectionItem(item) {
				return true
			}
			start = j + 1
		}
		if end {
			break
		}
		switch tokens[j] {
		case "(":
			depth++
		case ")":
			depth--
		}
	}
	return false
}

func isWildcardProjectionItem(item []string) bool {
	return (len(item) == 1 && item[0] == "*") || (len(item) >= 3 && item[len(item)-2] == "." && item[len(item)-1] == "*")
}

func hasFormatVerb(template string) bool {
	for i := 0; i < len(template); i++ {
		if template[i] != '%' {
			continue
		}
		if i+1 < len(template) && template[i+1] == '%' {
			i++
			continue
		}
		if i+1 < len(template) {
			return true
		}
	}
	return false
}

// unsafeSQLFormat flags fmt.Sprintf templates that construct SQL statements or
// SQL clauses with format verbs instead of static SQL and bind parameters.
func unsafeSQLFormat(template string) bool {
	if !hasFormatVerb(template) {
		return false
	}
	tokens := sqlTokens(template)
	if len(tokens) == 0 {
		return false
	}
	return looksLikeSQLTemplate(tokens)
}

func looksLikeSQLTemplate(tokens []string) bool {
	switch tokens[0] {
	case "SELECT":
		return slices.Contains(tokens, "FROM") || slices.Contains(tokens, "WHERE") || wildcardProjection(tokens)
	case "INSERT":
		return slices.Contains(tokens, "INTO")
	case "UPDATE":
		return slices.Contains(tokens, "SET")
	case "DELETE":
		return slices.Contains(tokens, "FROM")
	case "WITH":
		return slices.Contains(tokens, "AS")
	case "CREATE", "ALTER", "DROP":
		return len(tokens) >= 2 && slices.Contains([]string{"TABLE", "INDEX", "UNIQUE", "TRIGGER", "VIEW"}, tokens[1])
	case "PRAGMA":
		return len(tokens) >= 2
	case "WHERE":
		return hasAnyToken(tokens[1:], "=", "IN", "LIKE", "<", ">", "IS")
	case "ORDER", "GROUP":
		return len(tokens) >= 2 && tokens[1] == "BY"
	case "VALUES":
		return slices.Contains(tokens, "(")
	case "SET":
		return slices.Contains(tokens, "=")
	case "JOIN":
		return slices.Contains(tokens, "ON")
	default:
		return false
	}
}

func hasAnyToken(tokens []string, targets ...string) bool {
	for _, t := range targets {
		if slices.Contains(tokens, t) {
			return true
		}
	}
	return false
}
