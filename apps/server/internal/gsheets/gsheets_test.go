package gsheets

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/gsheets/gsheetsfake"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func client(t *testing.T, f *gsheetsfake.Google, withKey bool) *Client {
	c := &Client{SheetsURL: f.SheetsURL(), DocsURL: f.DocsURL()}
	if withKey {
		key, err := ParseKey(f.KeyJSON())
		if err != nil {
			t.Fatal(err)
		}
		c.Key = key
	}
	return c
}

func TestFakeScope(t *testing.T) {
	if gsheetsfake.Scope != Scope {
		t.Fatal("the fake checks another scope")
	}
}

func TestParseSheetURL(t *testing.T) {
	for in, want := range map[string]SheetRef{
		"https://docs.google.com/spreadsheets/d/1AbCdEfGhIjKlMnOpQrStUvWxYz0123456789/edit#gid=0":         {ID: "1AbCdEfGhIjKlMnOpQrStUvWxYz0123456789", Gid: "0"},
		"https://docs.google.com/spreadsheets/d/1AbCdEfGhIjKlMnOpQrStUvWxYz0123456789/edit?gid=42#gid=42": {ID: "1AbCdEfGhIjKlMnOpQrStUvWxYz0123456789", Gid: "42"},
		"https://docs.google.com/spreadsheets/u/1/d/1AbCdEfGhIjKlMnOpQrStUvWxYz0123456789/":               {ID: "1AbCdEfGhIjKlMnOpQrStUvWxYz0123456789"},
		" 1AbCdEfGhIjKlMnOpQrStUvWxYz0123456789 ":                                                         {ID: "1AbCdEfGhIjKlMnOpQrStUvWxYz0123456789"},
	} {
		got, err := ParseSheetURL(in)
		if err != nil || got != want {
			t.Errorf("%q: %+v %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "https://example.com/spreadsheets/d/1AbCdEfGhIjKlMnOpQrStUvWxYz0123456789", "hello", "https://docs.google.com/document/d/1AbCdEfGhIjKlMnOpQrStUvWxYz0123456789/edit"} {
		if _, err := ParseSheetURL(bad); err == nil || !strings.Contains(err.Error(), "paste the Google Sheet's link") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	_, took := testutil.Fastest(5, func() int {
		n := 0
		for range 10_000 {
			r, _ := ParseSheetURL("https://docs.google.com/spreadsheets/d/1AbCdEfGhIjKlMnOpQrStUvWxYz0123456789/edit#gid=0")
			n += len(r.ID)
		}
		return n
	})
	testutil.Within(t, "10,000 links", took, 50*time.Millisecond)
}

func TestParseKey(t *testing.T) {
	f := gsheetsfake.New(t)
	key, err := ParseKey(f.KeyJSON())
	if err != nil || key.Email != gsheetsfake.Email {
		t.Fatal(key, err)
	}
	for in, want := range map[string]string{
		"not json":                   "a service account key is the JSON file Google gives you",
		`{"type":"authorized_user"}`: "a service account key is the JSON file Google gives you",
		`{"type":"service_account","client_email":"a@b","private_key":"nope","token_uri":"https://oauth2.googleapis.com/token"}`: "its private_key isn't a PEM key",
	} {
		if _, err := ParseKey(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", in, err)
		}
	}
}

func TestSheets(t *testing.T) {
	ctx := context.Background()

	t.Run("reads a sheet shared with anyone with the link, without any key", func(t *testing.T) {
		f := gsheetsfake.New(t)
		c := client(t, f, false)
		start := time.Now()
		rows, title, err := c.Read(ctx, SheetRef{ID: "sheet123"}, "")
		testutil.Within(t, "reading a public sheet from a local fake", time.Since(start), testutil.ColdCall)
		if err != nil || title != "" || len(rows) != 3 || rows[1][1] != "ada@acme.example" {
			t.Fatal(rows, title, err)
		}
		rows, _, err = c.Read(ctx, SheetRef{ID: "sheet123", Gid: "2"}, "")
		if err != nil || rows[0][0] != "Note" {
			t.Fatal(rows, err)
		}
		// A tab by name needs the API.
		if _, _, err := c.Read(ctx, SheetRef{ID: "sheet123"}, "Notes"); err == nil || !strings.Contains(err.Error(), "open that tab and copy its link") {
			t.Fatal(err)
		}
		f.Public = false
		if _, _, err := c.Read(ctx, SheetRef{ID: "sheet123"}, ""); err == nil || !strings.Contains(err.Error(), "isn't shared with anyone with the link") {
			t.Fatal(err)
		}
	})

	t.Run("with a service account: reads any tab it can open, and gets one token for many calls", func(t *testing.T) {
		f := gsheetsfake.New(t)
		f.Public = false
		c := client(t, f, true)
		rows, title, err := c.Read(ctx, SheetRef{ID: "sheet123"}, "")
		if err != nil || title != "Leads" || len(rows) != 3 {
			t.Fatal(rows, title, err)
		}
		start := time.Now()
		rows, title, err = c.Read(ctx, SheetRef{ID: "sheet123"}, "notes")
		testutil.Within(t, "a second read with the token cached", time.Since(start), 50*time.Millisecond)
		if err != nil || title != "Notes" || rows[1][0] != "hello" {
			t.Fatal(rows, title, err)
		}
		if f.Tokens != 1 {
			t.Fatal("tokens:", f.Tokens)
		}
		if _, _, err := c.Read(ctx, SheetRef{ID: "sheet123"}, "Nope"); err == nil || !strings.Contains(err.Error(), `no tab named "Nope" (tabs: Leads, Notes)`) {
			t.Fatal(err)
		}
		f.Shared = false
		if _, _, err := c.Read(ctx, SheetRef{ID: "sheet123"}, ""); err == nil || !strings.Contains(err.Error(), "share the sheet with "+gsheetsfake.Email+"") {
			t.Fatal(err)
		}
		if _, _, err := c.Read(ctx, SheetRef{ID: "other"}, ""); err == nil || !strings.Contains(err.Error(), "no Google Sheet at that link") {
			t.Fatal(err)
		}
	})

	t.Run("writes a table into a tab, creating it, replacing what was there, and keeping formulas as text", func(t *testing.T) {
		f := gsheetsfake.New(t)
		c := client(t, f, true)
		header := []string{"Name", "Note"}
		rows := [][]string{{"Ada", "=HYPERLINK(\"http://evil.example\")"}, {"Grace", ""}}
		start := time.Now()
		res, err := c.Write(ctx, SheetRef{ID: "sheet123"}, "Dust export", header, rows)
		testutil.Within(t, "writing to a local fake", time.Since(start), testutil.ColdCall)
		if err != nil || res.Rows != 2 || res.Tab != "Dust export" || !res.Created {
			t.Fatal(res, err)
		}
		if got := f.Tab("Dust export"); len(got) != 3 || got[1][1] != rows[0][1] {
			t.Fatal(got)
		}
		// Again, smaller: the tab is cleared first, so no old row is left below.
		res, err = c.Write(ctx, SheetRef{ID: "sheet123"}, "Dust export", header, rows[:1])
		if err != nil || res.Created || len(f.Tab("Dust export")) != 2 {
			t.Fatal(res, err, f.Tab("Dust export"))
		}
		// A tab name with a quote is quoted in A1 notation.
		if _, err := c.Write(ctx, SheetRef{ID: "sheet123"}, "Ada's leads", header, rows); err != nil || len(f.Tab("Ada's leads")) != 3 {
			t.Fatal(err, f.Tab("Ada's leads"))
		}
		if _, err := (&Client{SheetsURL: c.SheetsURL}).Write(ctx, SheetRef{ID: "sheet123"}, "x", header, rows); err == nil || !strings.Contains(err.Error(), "needs a Google service account") {
			t.Fatal(err)
		}
	})
}
