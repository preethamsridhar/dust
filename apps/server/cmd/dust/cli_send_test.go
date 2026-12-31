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

// dust send --tool outreach --from: Outreach, connected through its sign-in, sends from a mailbox.
func TestCLISendOutreach(t *testing.T) {
	var mu sync.Mutex
	var states []string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api.outreach.io/oauth/token" && r.Header.Get("Authorization") != "Bearer at-1" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api.outreach.io/oauth/token":
			fmt.Fprint(w, `{"access_token":"at-1","refresh_token":"rt-1","expires_in":7200}`)
		case "/api.outreach.io/api/v2/sequences":
			fmt.Fprint(w, `{"data":[{"type":"sequence","id":5,"attributes":{"name":"Q1 VPs","enabled":true}}],"links":{}}`)
		case "/api.outreach.io/api/v2/mailboxes":
			fmt.Fprint(w, `{"data":[{"type":"mailbox","id":7,"attributes":{"email":"ada@acme.example"}},{"type":"mailbox","id":8,"attributes":{"email":"bo@acme.example"}}],"links":{}}`)
		case "/api.outreach.io/api/v2/prospects":
			if r.Method == "GET" {
				fmt.Fprint(w, `{"data":[]}`)
				return
			}
			w.WriteHeader(201)
			fmt.Fprint(w, `{"data":{"type":"prospect","id":100}}`)
		case "/api.outreach.io/api/v2/sequenceStates":
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			states = append(states, string(raw))
			mu.Unlock()
			w.WriteHeader(201)
			fmt.Fprint(w, `{"data":{"type":"sequenceState","id":1}}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer fake.Close()
	env, url := serveDust(t, map[string]string{"DUST_STANDIN_URL": fake.URL, "OUTREACH_CLIENT_ID": "cid", "OUTREACH_CLIENT_SECRET": "cs"})
	dust(env, "Email,First name\nada@acme.example,Ada\n", "import", "-", "--name", "Leads")

	if r := dust(env, "", "send", "Leads", "--tool", "outreach", "--campaign", "Q1 VPs", "--from", "bo@acme.example"); r.code != 1 || !strings.Contains(r.err, "Connect Outreach in Settings first.") {
		t.Fatalf("%d %q", r.code, r.err)
	}
	// The sign-in, as the browser would go through it.
	link := apiJSON(t, "POST", url+"/api/oauth/outreach/start", nil)["url"].(string)
	// In stand-in mode the browser signs in at the stand-in.
	if !strings.HasPrefix(link, fake.URL+"/api.outreach.io/oauth/authorize?") {
		t.Fatal(link)
	}
	state := link[strings.Index(link, "state=")+len("state="):]
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := noFollow.Get(url + "/api/oauth/outreach/callback?code=c&state=" + state)
	if err != nil || res.Header.Get("Location") != "/#outreach=connected" {
		t.Fatal(err, res.Header)
	}

	if r := dust(env, "", "send", "Leads", "--tool", "outreach", "--campaign", "Q1 VPs"); r.code != 1 || !strings.Contains(r.err, "pick a mailbox with --from: ada@acme.example, bo@acme.example") {
		t.Fatalf("%d %q", r.code, r.err)
	}
	r := dust(env, "", "send", "Leads", "--tool", "outreach", "--campaign", "Q1 VPs", "--from", "bo@acme.example")
	testutil.Within(t, "dust send to Outreach against a local stand-in", r.took, time.Second)
	if r.code != 0 || strings.TrimSpace(r.err) != "Added 1 lead to Outreach's Q1 VPs sequence." {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(states) != 1 || !strings.Contains(states[0], `"mailbox":{"data":{"id":8,"type":"mailbox"}}`) {
		t.Fatal(states)
	}
}

// dust send --tool heyreach: LinkedIn leads, matched on the profile URL, sent from a LinkedIn account.
func TestCLISendHeyReach(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api.heyreach.io/api/public/campaign/GetAll":
			fmt.Fprint(w, `{"totalCount":"1","items":[{"id":77,"name":"LinkedIn VPs","status":"IN_PROGRESS"}]}`)
		case "/api.heyreach.io/api/public/li_account/GetAll":
			fmt.Fprint(w, `{"totalCount":"2","items":[{"id":5,"emailAddress":"sam@dust-demo.example","isActive":true,"authIsValid":true},{"id":6,"emailAddress":"kim@dust-demo.example","isActive":true,"authIsValid":true}]}`)
		case "/api.heyreach.io/api/public/campaign/AddLeadsToCampaignV2":
			fmt.Fprint(w, `{"addedLeadsCount":1,"updatedLeadsCount":0,"failedLeadsCount":0}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer fake.Close()
	env, _ := serveDust(t, map[string]string{"DUST_STANDIN_URL": fake.URL, "HEYREACH_API_KEY": "demo"})
	dust(env, "First name,LinkedIn\nAda,https://www.linkedin.com/in/ada-example\n", "import", "-", "--name", "Leads")

	// Two LinkedIn accounts: say which.
	if r := dust(env, "", "send", "Leads", "--tool", "heyreach", "--campaign", "LinkedIn VPs"); r.code != 1 || !strings.Contains(r.err, "pick a LinkedIn account with --from: sam@dust-demo.example, kim@dust-demo.example") {
		t.Fatalf("%d %q", r.code, r.err)
	}
	r := dust(env, "", "send", "Leads", "--tool", "heyreach", "--campaign", "LinkedIn VPs", "--from", "kim@dust-demo.example")
	testutil.Within(t, "dust send to HeyReach against a local stand-in", r.took, time.Second)
	if r.code != 0 || strings.TrimSpace(r.err) != "Added 1 lead to HeyReach's LinkedIn VPs campaign." {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
}
