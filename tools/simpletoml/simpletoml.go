package simpletoml

import (
	"fmt"
	"strconv"
	"strings"
)

// Parse parses a strict subset of TOML sufficient for config verification:
// # comments, [table] / [a.b] headers, bare/quoted keys, dotted assignment keys,
// basic/literal strings, booleans, int64, float64, and single-line arrays.
func Parse(content string) (map[string]any, error) {
	root := make(map[string]any)
	current := root
	declaredTables := make(map[string]bool)

	content = strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(content, "\n")

	for lineNum, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		if strings.HasPrefix(line, "[") {
			tablePath, rest, err := parseTableHeader(line)
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", lineNum+1, err)
			}
			if rest != "" {
				return nil, fmt.Errorf("line %d: unexpected trailing content %q", lineNum+1, rest)
			}
			canon := strings.Join(tablePath, "\x00")
			if declaredTables[canon] {
				return nil, fmt.Errorf("line %d: duplicate table [%s]", lineNum+1, strings.Join(tablePath, "."))
			}
			declaredTables[canon] = true
			tbl, err := ensureTable(root, tablePath)
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", lineNum+1, err)
			}
			current = tbl
			continue
		}

		keys, rest, err := parseKeyPath(line)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNum+1, err)
		}
		rest = strings.TrimLeft(rest, " \t")
		if !strings.HasPrefix(rest, "=") {
			return nil, fmt.Errorf("line %d: expected '=' after key", lineNum+1)
		}
		rest = strings.TrimLeft(rest[1:], " \t")
		val, trailing, err := parseValue(rest)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNum+1, err)
		}
		trailing = skipWSAndComment(trailing)
		if trailing != "" {
			return nil, fmt.Errorf("line %d: unexpected trailing content %q", lineNum+1, trailing)
		}

		target := current
		if len(keys) > 1 {
			target, err = ensureTable(current, keys[:len(keys)-1])
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", lineNum+1, err)
			}
		}
		leaf := keys[len(keys)-1]
		if _, exists := target[leaf]; exists {
			return nil, fmt.Errorf("line %d: duplicate key %q", lineNum+1, leaf)
		}
		target[leaf] = val
	}

	return root, nil
}

func skipWSAndComment(s string) string {
	s = strings.TrimLeft(s, " \t")
	if strings.HasPrefix(s, "#") {
		return ""
	}
	return s
}

func ensureTable(root map[string]any, path []string) (map[string]any, error) {
	cur := root
	for _, seg := range path {
		existing, ok := cur[seg]
		if !ok {
			next := make(map[string]any)
			cur[seg] = next
			cur = next
			continue
		}
		next, ok := existing.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("key %q already assigned a non-table value", seg)
		}
		cur = next
	}
	return cur, nil
}

func parseTableHeader(line string) ([]string, string, error) {
	if strings.HasPrefix(line, "[[") {
		return nil, "", fmt.Errorf("array tables [[...]] are not supported")
	}
	rest := line[1:]
	keys, rest, err := parseKeyPath(rest)
	if err != nil {
		return nil, "", err
	}
	rest = strings.TrimLeft(rest, " \t")
	if !strings.HasPrefix(rest, "]") {
		return nil, "", fmt.Errorf("unterminated table header")
	}
	return keys, skipWSAndComment(rest[1:]), nil
}

func parseKeyPath(s string) ([]string, string, error) {
	var keys []string
	for {
		s = strings.TrimLeft(s, " \t")
		key, rest, err := parseSingleKey(s)
		if err != nil {
			return nil, "", err
		}
		keys = append(keys, key)
		s = strings.TrimLeft(rest, " \t")
		if !strings.HasPrefix(s, ".") {
			return keys, s, nil
		}
		s = s[1:]
	}
}

func parseSingleKey(s string) (string, string, error) {
	if s == "" {
		return "", "", fmt.Errorf("empty key")
	}
	if s[0] == '"' {
		return parseBasicString(s)
	}
	if s[0] == '\'' {
		return parseLiteralString(s)
	}
	i := 0
	for i < len(s) && isBareKeyChar(s[i]) {
		i++
	}
	if i == 0 {
		return "", "", fmt.Errorf("invalid key starting at %q", s)
	}
	return s[:i], s[i:], nil
}

func isBareKeyChar(c byte) bool {
	return (c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9') ||
		c == '_' || c == '-'
}

func parseValue(s string) (any, string, error) {
	if s == "" {
		return nil, "", fmt.Errorf("missing value")
	}
	switch s[0] {
	case '"':
		return parseBasicString(s)
	case '\'':
		return parseLiteralString(s)
	case '[':
		return parseArray(s)
	default:
		return parseScalar(s)
	}
}

func parseBasicString(s string) (string, string, error) {
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == '\\' {
			if i+1 >= len(s) {
				return "", "", fmt.Errorf("unterminated escape sequence")
			}
			i++
			switch s[i] {
			case '"':
				b.WriteByte('"')
			case '\\':
				b.WriteByte('\\')
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			default:
				return "", "", fmt.Errorf("unsupported escape sequence \\%c", s[i])
			}
			continue
		}
		if c == '"' {
			return b.String(), s[i+1:], nil
		}
		b.WriteByte(c)
	}
	return "", "", fmt.Errorf("unterminated basic string")
}

func parseLiteralString(s string) (string, string, error) {
	end := strings.IndexByte(s[1:], '\'')
	if end < 0 {
		return "", "", fmt.Errorf("unterminated literal string")
	}
	return s[1 : 1+end], s[1+end+1:], nil
}

func parseArray(s string) ([]any, string, error) {
	rest := s[1:]
	items := make([]any, 0)
	for {
		rest = strings.TrimLeft(rest, " \t")
		if rest == "" {
			return nil, "", fmt.Errorf("unterminated array")
		}
		if rest[0] == ']' {
			return items, rest[1:], nil
		}
		val, next, err := parseValue(rest)
		if err != nil {
			return nil, "", err
		}
		items = append(items, val)
		rest = strings.TrimLeft(next, " \t")
		if strings.HasPrefix(rest, "]") {
			return items, rest[1:], nil
		}
		if !strings.HasPrefix(rest, ",") {
			return nil, "", fmt.Errorf("expected ',' or ']' in array, got %q", rest)
		}
		rest = rest[1:]
	}
}

func parseScalar(s string) (any, string, error) {
	i := 0
	for i < len(s) {
		c := s[i]
		if c == ' ' || c == '\t' || c == ',' || c == ']' || c == '#' {
			break
		}
		i++
	}
	tok := s[:i]
	rest := s[i:]
	if tok == "true" {
		return true, rest, nil
	}
	if tok == "false" {
		return false, rest, nil
	}
	cleaned := strings.ReplaceAll(tok, "_", "")
	if strings.ContainsAny(cleaned, ".eE") {
		f, err := strconv.ParseFloat(cleaned, 64)
		if err != nil {
			return nil, "", fmt.Errorf("invalid value %q", tok)
		}
		return f, rest, nil
	}
	n, err := strconv.ParseInt(cleaned, 10, 64)
	if err != nil {
		return nil, "", fmt.Errorf("invalid value %q", tok)
	}
	return n, rest, nil
}
