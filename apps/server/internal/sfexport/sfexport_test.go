package sfexport

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
	"github.com/preethamsridhar/dust/apps/server/internal/sfexport/sffake"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func s(v string) *string { return &v }

func client(t *testing.T, f *sffake.Snowflake) *Client {
	t.Helper()
	conn, err := ParseURL(f.ConnURL())
	if err != nil {
		t.Fatal(err)
	}
	key, err := ParseKey(f.KeyPEM())
	if err != nil {
		t.Fatal(err)
	}
	return &Client{Conn: conn, Key: key, BaseURL: f.URL(), PollEvery: time.Millisecond}
}

func TestParseURL(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Conn
	}{
		{"snowflake://dust_export@acme-analytics/ANALYTICS?warehouse=EXPORT_WH&role=LOADER", Conn{Account: "acme-analytics", User: "dust_export", Database: "ANALYTICS", Warehouse: "EXPORT_WH", Role: "LOADER"}},
		{"snowflake://dust%40acme.example@https://xy12345.us-east-1.snowflakecomputing.com/db", Conn{Account: "xy12345.us-east-1", User: "dust@acme.example", Database: "db"}},
		{" snowflake://u@xy12345.us-east-1.aws.snowflakecomputing.com/DB ", Conn{Account: "xy12345.us-east-1.aws", User: "u", Database: "DB"}},
	} {
		got, err := ParseURL(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("%q: %+v %v", tc.in, got, err)
		}
	}
	for in, want := range map[string]string{
		"postgres://u@h/db":         "snowflake://USER@ACCOUNT/DATABASE",
		"snowflake://acme/db":       "the user",
		"snowflake://u@acme":        "the database",
		"snowflake://u@ac!me/db":    "account",
		"snowflake://u:pw@acme/db":  "no password",
		"snowflake://u@acme/db/x/y": "the database",
	} {
		if _, err := ParseURL(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: %v", in, err)
		}
	}
	// The account as JWTs name it: upper case, without region or cloud.
	for in, want := range map[string]string{"acme-analytics": "ACME-ANALYTICS", "xy12345.us-east-1": "XY12345", "acme.global": "ACME.GLOBAL"} {
		if got := (Conn{Account: in}).jwtAccount(); got != want {
			t.Fatal(in, got)
		}
	}
	if h := (Conn{Account: "my_org-my_acct"}).host(); h != "https://my-org-my-acct.snowflakecomputing.com" {
		t.Fatal(h)
	}
}

func TestParseKey(t *testing.T) {
	f := sffake.New(t)
	k, err := ParseKey(f.KeyPEM())
	if err != nil || Fingerprint(k) != f.Fingerprint() {
		t.Fatal(err)
	}
	// Pasted into a one-line field, the key loses its line breaks.
	for _, flat := range []string{strings.ReplaceAll(f.KeyPEM(), "\n", ""), strings.ReplaceAll(f.KeyPEM(), "\n", " "), strings.ReplaceAll(f.KeyPEM(), "\n", "\r\n")} {
		if k, err := ParseKey(flat); err != nil || Fingerprint(k) != f.Fingerprint() {
			t.Fatalf("%v", err)
		}
	}
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	pkcs1 := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rk)}))
	if _, err := ParseKey(pkcs1); err != nil {
		t.Fatal("PKCS#1 keys work too", err)
	}
	for in, want := range map[string]string{
		"":      "Paste the private key",
		"hello": "isn't a PEM private key",
		"-----BEGIN ENCRYPTED PRIVATE KEY-----\nMIIB\n-----END ENCRYPTED PRIVATE KEY-----\n": "encrypted",
		"-----BEGIN PUBLIC KEY-----\nMIIB\n-----END PUBLIC KEY-----\n":                       "public key",
	} {
		if _, err := ParseKey(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: %v", in, err)
		}
	}
}

func TestTargetCheck(t *testing.T) {
	if err := (Target{Database: "ANALYTICS", Schema: "DUST", Table: "LEADS_Q1"}).Check(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Target{{Database: "A", Schema: "DUST", Table: "my table"}, {Database: "A", Schema: "", Table: "T"}, {Database: "A", Schema: "S", Table: "1T"}, {Database: "A", Schema: "S", Table: strings.Repeat("T", 256)}} {
		if err := bad.Check(); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestExport(t *testing.T) {
	f := sffake.New(t)
	c := client(t, f)
	target := Target{Schema: "DUST", Table: "LEADS"}
	// ORDER is reserved in Snowflake: it works only quoted.
	header := []pgexport.Column{{Key: "col_a", Name: "First name"}, {Key: "col_b", Name: "Email"}, {Key: "col_d", Name: "Order"}}

	started := time.Now()
	res, err := c.Export(context.Background(), target, header, []pgexport.Row{
		{ID: "row_1", Values: []*string{s("Ada"), s("ada@acme.example"), s("1")}},
		{ID: "row_2", Values: []*string{s(`Grace "Amazing" O'Hopper`), nil, s("2")}},
	})
	testutil.Within(t, "a first export (schema, table, stage, load, merge)", time.Since(started), testutil.ColdCall)
	if err != nil {
		t.Fatal(err)
	}
	if res.Name != "ANALYTICS.DUST.LEADS" || res.Rows != 2 || res.Inserted != 2 || res.Updated != 0 || res.Deleted != 0 || strings.Join(res.Columns, ",") != "FIRST_NAME,EMAIL,ORDER" {
		t.Fatalf("%+v", res)
	}
	f.Mu.Lock()
	tbl := f.Tables["ANALYTICS.DUST.LEADS"]
	if tbl == nil || strings.Join(tbl.Columns, ",") != "DUST_ROW_ID,FIRST_NAME,EMAIL,ORDER,DUST_EXPORTED_AT" {
		t.Fatalf("%+v", f.Tables)
	}
	if *tbl.Rows["row_2"]["FIRST_NAME"] != `Grace "Amazing" O'Hopper` || tbl.Rows["row_2"]["EMAIL"] != nil || *tbl.Rows["row_1"]["ORDER"] != "1" || tbl.Rows["row_1"]["DUST_EXPORTED_AT"] == nil {
		t.Fatal(tbl.Rows)
	}
	if len(f.Tables) != 1 {
		t.Fatal("the staging table was left behind", f.Tables)
	}
	f.Mu.Unlock()

	// Again: one unchanged, one changed, one gone, one new, and a new column.
	header = append(header, pgexport.Column{Key: "col_c", Name: "Score"})
	rows := []pgexport.Row{
		{ID: "row_1", Values: []*string{s("Ada"), s("ada@acme.example"), s("1"), s("50")}},
		{ID: "row_3", Values: []*string{s("Hedy"), nil, s("3"), nil}},
	}
	res, err = c.Export(context.Background(), target, header, rows)
	if err != nil {
		t.Fatal(err)
	}
	if res.Inserted != 1 || res.Updated != 1 || res.Deleted != 1 || strings.Join(res.Added, ",") != "SCORE" {
		t.Fatalf("%+v", res)
	}
	// Nothing changed: nothing is updated.
	if res, err = c.Export(context.Background(), target, header, rows); err != nil || res.Updated != 0 || res.Inserted != 0 || res.Deleted != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	// Nothing to export still empties the table.
	if res, err := c.Export(context.Background(), target, header, nil); err != nil || res.Deleted != 2 {
		t.Fatal(res, err)
	}
}

func TestExportWaitsForSlowStatements(t *testing.T) {
	f := sffake.New(t)
	f.Async = true
	c := client(t, f)
	c.PollEvery = 0 // the default: starts at 100 ms
	started := time.Now()
	res, err := c.Export(context.Background(), Target{Schema: "DUST", Table: "LEADS"}, []pgexport.Column{{Key: "a", Name: "Email"}},
		[]pgexport.Row{{ID: "r1", Values: []*string{s("ada@acme.example")}}})
	if err != nil || res.Inserted != 1 {
		t.Fatal(res, err)
	}
	// Every statement is answered 202 once: each is polled once, at 100 ms.
	testutil.Within(t, "an export whose statements all run asynchronously", time.Since(started), 2*time.Second)
}

func TestExportInChunks(t *testing.T) {
	f := sffake.New(t)
	c := client(t, f)
	c.ChunkBytes = 64 << 10
	header := []pgexport.Column{{Key: "a", Name: "Email"}, {Key: "b", Name: "Name"}}
	rows := make([]pgexport.Row, 20000)
	for i := range rows {
		rows[i] = pgexport.Row{ID: fmt.Sprintf("row_%05d", i), Values: []*string{s(fmt.Sprintf("p%05d@acme.example", i)), s(fmt.Sprintf("Person %d", i))}}
	}
	started := time.Now()
	res, err := c.Export(context.Background(), Target{Schema: "DUST", Table: "BIG"}, header, rows)
	testutil.Within(t, "exporting 20,000 rows in 64 KiB chunks", time.Since(started), 3*time.Second)
	if err != nil || res.Inserted != 20000 {
		t.Fatal(res, err)
	}
	f.Mu.Lock()
	inserts := 0
	for _, st := range f.Statements {
		if strings.HasPrefix(st, "INSERT INTO") {
			inserts++
		}
	}
	f.Mu.Unlock()
	if inserts < 10 {
		t.Fatal("rows weren't sent in chunks", inserts)
	}
}

func TestExportExplainsFailures(t *testing.T) {
	header := []pgexport.Column{{Key: "a", Name: "Email"}}
	rows := []pgexport.Row{{ID: "r1", Values: []*string{s("ada@acme.example")}}}
	run := func(f *sffake.Snowflake, c *Client, target Target) string {
		t.Helper()
		started := time.Now()
		_, err := c.Export(context.Background(), target, header, rows)
		testutil.Within(t, "a failed export", time.Since(started), testutil.ColdCall)
		if err == nil {
			t.Fatal("no error")
		}
		return err.Error()
	}

	f := sffake.New(t)
	c := client(t, f)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	c.Key = other
	if msg := run(f, c, Target{Schema: "DUST", Table: "T"}); !strings.Contains(msg, "Snowflake didn't accept the key") || !strings.Contains(msg, Fingerprint(other)) || !strings.Contains(msg, "ALTER USER DUST_EXPORT SET RSA_PUBLIC_KEY") {
		t.Fatal(msg)
	}

	f = sffake.New(t)
	f.Denied = true
	if msg := run(f, client(t, f), Target{Schema: "DUST", Table: "T"}); !strings.Contains(msg, "Insufficient privileges") || !strings.Contains(msg, "grant") {
		t.Fatal(msg)
	}

	f = sffake.New(t)
	f.NoWarehouse = true
	if msg := run(f, client(t, f), Target{Schema: "DUST", Table: "T"}); !strings.Contains(msg, "?warehouse=") {
		t.Fatal(msg)
	}

	// A table someone else made isn't overwritten.
	f = sffake.New(t)
	f.Schemas["ANALYTICS.DUST"] = true
	f.Tables["ANALYTICS.DUST.ORDERS"] = &sffake.Table{Columns: []string{"ID", "TOTAL"}}
	if msg := run(f, client(t, f), Target{Schema: "DUST", Table: "ORDERS"}); !strings.Contains(msg, "ANALYTICS.DUST.ORDERS already exists and wasn't made by Dust") {
		t.Fatal(msg)
	}
	f.Mu.Lock()
	if len(f.Tables["ANALYTICS.DUST.ORDERS"].Columns) != 2 {
		t.Fatal("touched a table it didn't make")
	}
	f.Mu.Unlock()
}

func TestTokenIsReused(t *testing.T) {
	f := sffake.New(t)
	c := client(t, f)
	a, err := c.token()
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	b, _ := c.token()
	testutil.Within(t, "a cached token", time.Since(started), time.Millisecond)
	if a != b {
		t.Fatal("signed a new token for every request")
	}
}

func TestExportRetriesWhatSnowflakeAsksToRetry(t *testing.T) {
	f := sffake.New(t)
	f.Unavailable = 2
	c := client(t, f)
	c.RetryAfter = time.Millisecond
	started := time.Now()
	res, err := c.Export(context.Background(), Target{Schema: "DUST", Table: "LEADS"}, []pgexport.Column{{Key: "a", Name: "Email"}},
		[]pgexport.Row{{ID: "r1", Values: []*string{s("ada@acme.example")}}})
	testutil.Within(t, "an export that rides out two 503s", time.Since(started), testutil.ColdCall)
	if err != nil || res.Inserted != 1 {
		t.Fatal(res, err)
	}
	f.Mu.Lock()
	q := f.Queries[:3]
	f.Mu.Unlock()
	// The same request id each time, marked as a retry after the first, so Snowflake runs it once.
	if !strings.HasPrefix(q[0], "requestId=") || strings.Contains(q[0], "retry") || q[1] != q[0]+"&retry=true" || q[2] != q[1] {
		t.Fatal(q)
	}

	// Still unavailable after the retries: it says so.
	f.Mu.Lock()
	f.Unavailable = 10
	f.Mu.Unlock()
	_, err = c.Export(context.Background(), Target{Schema: "DUST", Table: "LEADS"}, []pgexport.Column{{Key: "a", Name: "Email"}}, nil)
	if err == nil || !strings.Contains(err.Error(), "Snowflake is unavailable right now: try again in a minute") {
		t.Fatal(err)
	}
}
