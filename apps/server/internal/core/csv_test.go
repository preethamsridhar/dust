package core

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func sp(s string) *string { return &s }

func equal[T any](t *testing.T, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got: %#v\nwant: %#v", got, want)
	}
}

func TestCSV(t *testing.T) {
	t.Run("parseCsv > parses quoted fields with commas, quotes and newlines", func(t *testing.T) {
		text := "name,note\r\n\"Acme, Inc\",\"said \"\"hi\"\"\nthere\"\r\nBeta,plain\r\n"
		got, d := testutil.Fastest(3, func() [][]string { return ParseCSV(text, ',') })
		equal(t, got, [][]string{{"name", "note"}, {"Acme, Inc", "said \"hi\"\nthere"}, {"Beta", "plain"}})
		testutil.Within(t, "parse", d, time.Millisecond)
	})
	t.Run("parseCsv > strips a BOM, accepts LF and skips blank lines", func(t *testing.T) {
		equal(t, ParseCSV(bom+"a,b\n1,2\n\n", ','), [][]string{{"a", "b"}, {"1", "2"}})
	})
	t.Run("parseCsv > keeps empty trailing fields", func(t *testing.T) {
		equal(t, ParseCSV("a,b,c\n1,,\n", ','), [][]string{{"a", "b", "c"}, {"1", "", ""}})
	})
	t.Run("parseCsv > uses a custom delimiter", func(t *testing.T) {
		equal(t, ParseCSV("a;b\n1;2", ';'), [][]string{{"a", "b"}, {"1", "2"}})
		// 50,000 rows (the import limit) parse quickly.
		big := "a;b\n" + strings.Repeat("Ada Lovelace;acme.example\n", 50_000)
		rows, d := testutil.Fastest(3, func() [][]string { return ParseCSV(big, ';') })
		equal(t, len(rows), 50_001)
		testutil.Within(t, "parse 50,000 rows", d, 200*time.Millisecond)
	})
	t.Run("sniffDelimiter > picks the most frequent separator on the first line", func(t *testing.T) {
		equal(t, SniffDelimiter("a;b;c\n1;2;3"), byte(';'))
		equal(t, SniffDelimiter("a\tb\n"), byte('\t'))
		equal(t, SniffDelimiter("single"), byte(','))
	})
	t.Run("toCsv > round-trips through parseCsv", func(t *testing.T) {
		rows := [][]string{{"name", "note"}, {"Acme, Inc", "a \"quote\"\nnewline"}}
		var in [][]*string
		for _, r := range rows {
			var out []*string
			for _, v := range r {
				out = append(out, sp(v))
			}
			in = append(in, out)
		}
		equal(t, ParseCSV(ToCSV(in), ','), rows)
	})
	t.Run("toCsv > neutralises spreadsheet formulas and writes nulls as empty", func(t *testing.T) {
		got, d := testutil.Fastest(3, func() string { return ToCSV([][]*string{{sp("=HYPERLINK(1)"), nil, sp("-5")}}) })
		equal(t, got, "'=HYPERLINK(1),,'-5\r\n")
		testutil.Within(t, "write", d, time.Millisecond)
	})
}
