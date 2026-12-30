package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// dust campaigns lists a sending tool's campaigns; dust send adds a table's rows to one.
func TestCLISend(t *testing.T) {
	var mu sync.Mutex
	var uploads []map[string]any
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/server.smartlead.ai/api/v1/campaigns":
			fmt.Fprint(w, `[{"id":42,"name":"Q1 VPs","status":"ACTIVE"},{"id":7,"name":"Old","status":"COMPLETED"}]`)
		case "/server.smartlead.ai/api/v1/campaigns/42/leads":
			raw, _ := io.ReadAll(r.Body)
			var body struct {
				Leads []map[string]any `json:"lead_list"`
			}
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			uploads = append(uploads, body.Leads...)
			mu.Unlock()
			fmt.Fprintf(w, `{"ok":true,"upload_count":%d,"total_leads":%d}`, len(body.Leads)-1, len(body.Leads))
		default:
			w.WriteHeader(404)
		}
	}))
	defer fake.Close()
	env, _ := serveDust(t, map[string]string{"DUST_STANDIN_URL": fake.URL, "SMARTLEAD_API_KEY": "demo"})
	dust(env, "Work email,First name,Company,Opener\nada@acme.example,Ada,Acme,Loved the launch\ngrace@globex.example,Grace,Globex,\n,Nobody,,\n", "import", "-", "--name", "Leads")

	r := dust(env, "", "campaigns")
	if r.code != 0 || r.out != "smartlead\t42\tQ1 VPs\tactive\nsmartlead\t7\tOld\tcompleted\n" {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}

	r = dust(env, "", "send", "Leads", "--campaign", "q1 vps", "--custom", "opener=Opener")
	testutil.Within(t, "dust send against a local stand-in", r.took, time.Second)
	// One of the two was already in a campaign (the stand-in uploads all but one).
	if r.code != 0 || strings.TrimSpace(r.err) != "Added 1 lead to Smartlead's Q1 VPs campaign. 1 was already in a campaign and left alone. 1 row without an email was left out." {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	mu.Lock()
	first := uploads[0]
	mu.Unlock()
	if first["email"] != "ada@acme.example" || first["first_name"] != "Ada" || first["custom_fields"].(map[string]any)["opener"] != "Loved the launch" {
		t.Fatal(first)
	}

	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"send", "Leads", "--campaign", "Nope"}, 1, `dust: no campaign named Nope`},
		{[]string{"send", "Leads", "--campaign", "42", "--field", "email=Mail"}, 1, `dust: no column named Mail`},
		{[]string{"send", "Leads", "--campaign", "42", "--field", "fax"}, 2, `--field takes field=column, e.g. --field email="Work email"`},
		{[]string{"send", "Leads"}, 2, "usage: dust send"},
	} {
		r := dust(env, "", c.args...)
		if r.code != c.code || !strings.Contains(r.err, c.err) {
			t.Fatalf("%v: %d %q", c.args, r.code, r.err)
		}
	}
}
