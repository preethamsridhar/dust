package core

import (
	"regexp"
	"strings"
)

// ParseCSV reads RFC 4180 CSV: quoted fields, escaped quotes (""), embedded delimiters and
// newlines, CRLF or LF line endings, an optional UTF-8 BOM. Fully empty lines are dropped.
func ParseCSV(text string, delimiter byte) [][]string {
	text = strings.TrimPrefix(text, bom)
	var rows [][]string
	var row []string
	var field strings.Builder
	inQuotes := false
	n := len(text)
	for i := 0; i < n; {
		ch := text[i]
		if inQuotes {
			if ch == '"' {
				if i+1 < n && text[i+1] == '"' {
					field.WriteByte('"')
					i += 2
					continue
				}
				inQuotes = false
				i++
				continue
			}
			field.WriteByte(ch)
			i++
			continue
		}
		switch {
		case ch == '"' && field.Len() == 0:
			inQuotes = true
			i++
		case ch == delimiter:
			row = append(row, field.String())
			field.Reset()
			i++
		case ch == '\r' || ch == '\n':
			row = append(row, field.String())
			rows = append(rows, row)
			row = nil
			field.Reset()
			if ch == '\r' && i+1 < n && text[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
		default:
			field.WriteByte(ch)
			i++
		}
	}
	if field.Len() > 0 || len(row) > 0 {
		row = append(row, field.String())
		rows = append(rows, row)
	}
	out := rows[:0]
	for _, r := range rows {
		if !(len(r) == 1 && r[0] == "") {
			out = append(out, r)
		}
	}
	return out
}

// SniffDelimiter guesses the delimiter from the first line: comma, semicolon or tab.
func SniffDelimiter(text string) byte {
	first := text
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		first = text[:i]
	}
	best, count := byte(','), 0
	for _, d := range []byte{',', ';', '\t'} {
		if c := strings.Count(first, string(d)); c > count {
			best, count = d, c
		}
	}
	return best
}

var (
	formulaStart = regexp.MustCompile(`^[=+\-@\t\r]`)
	needsQuotes  = regexp.MustCompile(`[",\r\n]`)
)

func escapeField(v string) string {
	// Neutralise spreadsheet formula injection when the file is opened in Excel or Sheets.
	if formulaStart.MatchString(v) {
		v = "'" + v
	}
	if needsQuotes.MatchString(v) {
		return `"` + strings.ReplaceAll(v, `"`, `""`) + `"`
	}
	return v
}

// ToCSV writes rows as CSV with CRLF line endings. A nil value is written as empty.
func ToCSV(rows [][]*string) string {
	var b strings.Builder
	for _, r := range rows {
		for i, v := range r {
			if i > 0 {
				b.WriteByte(',')
			}
			if v != nil {
				b.WriteString(escapeField(*v))
			}
		}
		b.WriteString("\r\n")
	}
	return b.String()
}

// bom is the UTF-8 byte order mark some spreadsheet apps put at the start of a CSV file.
var bom = string(rune(0xFEFF))
