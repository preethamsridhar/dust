package sending

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

type call struct {
	method string
	url    *url.URL
	header http.Header
	body   any
}

type fake struct {
	mu     sync.Mutex
	calls  []call
	routes map[string]func(c call) (int, string)
}

func (f *fake) pc() *core.ProviderContext {
	return &core.ProviderContext{Sleep: func(context.Context, time.Duration) error { return nil }, Fetch: func(req *http.Request) (*http.Response, error) {
		c := call{method: req.Method, url: req.URL, header: req.Header}
		if req.Body != nil {
			raw, _ := io.ReadAll(req.Body)
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &c.body); err != nil {
					return nil, fmt.Errorf("body isn't JSON: %s", raw)
				}
			}
		}
		f.mu.Lock()
		f.calls = append(f.calls, c)
		var h func(call) (int, string)
		best := -1
		for prefix, fn := range f.routes {
			if strings.HasPrefix(req.URL.Host+req.URL.Path, prefix) && len(prefix) > best {
				h, best = fn, len(prefix)
			}
		}
		f.mu.Unlock()
		status, body := 404, `{"error":"no route"}`
		if h != nil {
			status, body = h(c)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	}}
}

func equal[T any](t *testing.T, got, want T) {
	t.Helper()
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Fatalf("got  %s\nwant %s", g, w)
	}
}

func leads(n int) []Lead {
	out := make([]Lead, n)
	for i := range out {
		out[i] = Lead{Email: fmt.Sprintf("person%d@acme.example", i), FirstName: fmt.Sprintf("Person%d", i), LastName: "Example", Company: "Acme",
			Title: "VP Sales", Website: "https://www.acme.example", LinkedIn: "https://www.linkedin.com/in/p" + fmt.Sprint(i),
			Custom: map[string]string{"opener": fmt.Sprintf("Loved your talk, Person%d", i)}}
	}
	return out
}

func timed[T any](t *testing.T, what string, budget time.Duration, fn func() (T, error)) T {
	t.Helper()
	start := time.Now()
	v, err := fn()
	if err != nil {
		t.Fatal(err)
	}
	testutil.Within(t, what, time.Since(start), budget)
	return v
}

func TestSmartlead(t *testing.T) {
	f := &fake{routes: map[string]func(c call) (int, string){
		"server.smartlead.ai/api/v1/campaigns/42/leads": func(c call) (int, string) {
			n := len(c.body.(map[string]any)["lead_list"].([]any))
			return 200, fmt.Sprintf(`{"ok":true,"upload_count":%d,"total_leads":%d,"already_added_to_campaign":1,"invalid_email_count":0,"unsubscribed_leads":0,"block_list_count":0}`, n-1, n)
		},
		"server.smartlead.ai/api/v1/campaigns": func(call) (int, string) {
			return 200, `[{"id":42,"name":"Q1 VPs","status":"ACTIVE"},{"id":7,"name":"Old","status":"COMPLETED"}]`
		},
	}}
	cs := timed(t, "listing Smartlead campaigns", testutil.ColdCall, func() ([]Campaign, error) { return Campaigns(context.Background(), f.pc(), "smartlead", "sl-key") })
	equal(t, cs, []Campaign{{ID: "42", Name: "Q1 VPs", Status: "active"}, {ID: "7", Name: "Old", Status: "completed"}})
	if q := f.calls[0].url.Query(); q.Get("api_key") != "sl-key" {
		t.Fatal(f.calls[0].url)
	}

	var progress []int
	res := timed(t, "pushing 150 leads to Smartlead", testutil.ColdCall, func() (Result, error) {
		return Push(context.Background(), f.pc(), "smartlead", "sl-key", "42", leads(150), func(done int) { progress = append(progress, done) })
	})
	// Batches of 100; each batch had one lead already in the campaign.
	equal(t, res, Result{Sent: 150, Added: 148, Already: 2, Refused: 0, Problems: []Problem{}})
	equal(t, progress, []int{100, 150})
	first := f.calls[1].body.(map[string]any)
	lead := first["lead_list"].([]any)[0].(map[string]any)
	equal[any](t, lead, map[string]any{"email": "person0@acme.example", "first_name": "Person0", "last_name": "Example", "company_name": "Acme",
		"website": "https://www.acme.example", "linkedin_profile": "https://www.linkedin.com/in/p0",
		"custom_fields": map[string]any{"job_title": "VP Sales", "opener": "Loved your talk, Person0"}})
	// Never re-adding a lead another campaign already has, nor anyone on the block or unsubscribe lists.
	equal[any](t, first["settings"], map[string]any{"ignore_global_block_list": false, "ignore_unsubscribe_list": false, "ignore_duplicate_leads_in_other_campaign": false})
}

func TestInstantly(t *testing.T) {
	f := &fake{routes: map[string]func(c call) (int, string){
		"api.instantly.ai/api/v2/leads/add": func(c call) (int, string) {
			n := len(c.body.(map[string]any)["leads"].([]any))
			return 200, fmt.Sprintf(`{"status":"success","total_sent":%d,"leads_uploaded":%d,"duplicated_leads":0,"skipped_count":1,"in_blocklist":1,"invalid_email_count":1,"incomplete_count":0}`, n, n-3)
		},
		"api.instantly.ai/api/v2/campaigns": func(c call) (int, string) {
			if c.url.Query().Get("starting_after") == "" {
				return 200, `{"items":[{"id":"c-1","name":"Founders","status":1}],"next_starting_after":"c-1"}`
			}
			return 200, `{"items":[{"id":"c-2","name":"Draft","status":0}],"next_starting_after":null}`
		},
	}}
	cs := timed(t, "listing Instantly campaigns", testutil.ColdCall, func() ([]Campaign, error) { return Campaigns(context.Background(), f.pc(), "instantly", "in-key") })
	equal(t, cs, []Campaign{{ID: "c-1", Name: "Founders", Status: "active"}, {ID: "c-2", Name: "Draft", Status: "draft"}})
	equal(t, f.calls[0].header.Get("Authorization"), "Bearer in-key")

	res := timed(t, "pushing 10 leads to Instantly", testutil.ColdCall, func() (Result, error) {
		return Push(context.Background(), f.pc(), "instantly", "in-key", "c-1", leads(10), func(int) {})
	})
	equal(t, res, Result{Sent: 10, Added: 7, Already: 1, Refused: 2, Problems: []Problem{{Email: "leads 1–10", Reason: "Instantly refused 2: 1 on the block list, 1 invalid email"}}})
	body := f.calls[2].body.(map[string]any)
	equal[any](t, body["campaign_id"], "c-1")
	equal[any](t, body["skip_if_in_campaign"], true)
	equal[any](t, body["leads"].([]any)[0], map[string]any{"email": "person0@acme.example", "first_name": "Person0", "last_name": "Example",
		"company_name": "Acme", "job_title": "VP Sales", "website": "https://www.acme.example",
		"custom_variables": map[string]any{"linkedin_url": "https://www.linkedin.com/in/p0", "opener": "Loved your talk, Person0"}})
}

func TestLemlist(t *testing.T) {
	f := &fake{routes: map[string]func(c call) (int, string){
		"api.lemlist.com/api/campaigns/cam_1/leads/": func(c call) (int, string) {
			switch {
			case strings.HasSuffix(c.url.Path, "/person1@acme.example"):
				return 400, `{"message":"LEAD_ALREADY_IN_CAMPAIGN"}`
			case strings.HasSuffix(c.url.Path, "/person2@acme.example"):
				return 409, `{"message":"LEAD_ALREADY_IN_OTHER_CAMPAIGN"}`
			case strings.HasSuffix(c.url.Path, "/person3@acme.example"):
				return 400, `{"message":"Invalid email"}`
			}
			return 200, `{"_id":"lea_1"}`
		},
		"api.lemlist.com/api/campaigns": func(call) (int, string) {
			return 200, `[{"_id":"cam_1","name":"Agencies","status":"running"},{"_id":"cam_2","name":"Paused one","status":"paused"}]`
		},
	}}
	cs := timed(t, "listing Lemlist campaigns", testutil.ColdCall, func() ([]Campaign, error) { return Campaigns(context.Background(), f.pc(), "lemlist", "lm-key") })
	equal(t, cs, []Campaign{{ID: "cam_1", Name: "Agencies", Status: "running"}, {ID: "cam_2", Name: "Paused one", Status: "paused"}})
	user, pass, _ := (&http.Request{Header: f.calls[0].header}).BasicAuth()
	if user != "" || pass != "lm-key" {
		t.Fatal(f.calls[0].header.Get("Authorization"), base64.StdEncoding.EncodeToString([]byte(":lm-key")))
	}

	res := timed(t, "pushing 5 leads to Lemlist", testutil.ColdCall, func() (Result, error) {
		return Push(context.Background(), f.pc(), "lemlist", "lm-key", "cam_1", leads(5), func(int) {})
	})
	equal(t, res, Result{Sent: 5, Added: 2, Already: 2, Refused: 1, Problems: []Problem{{Email: "person3@acme.example", Reason: "Lemlist: Invalid email"}}})
	add := f.calls[1]
	equal(t, add.method, "POST")
	equal(t, add.url.Path, "/api/campaigns/cam_1/leads/person0@acme.example")
	equal(t, add.url.Query().Get("deduplicate"), "true")
	equal[any](t, add.body, map[string]any{"email": "person0@acme.example", "firstName": "Person0", "lastName": "Example", "companyName": "Acme",
		"jobTitle": "VP Sales", "companyDomain": "acme.example", "linkedinUrl": "https://www.linkedin.com/in/p0", "opener": "Loved your talk, Person0"})
}

func TestRefusals(t *testing.T) {
	f := &fake{routes: map[string]func(c call) (int, string){
		"api.instantly.ai/": func(call) (int, string) { return 401, `{"message":"Invalid API key"}` },
	}}
	_, err := Campaigns(context.Background(), f.pc(), "instantly", "bad")
	if err == nil || err.Error() != "Instantly: API key rejected" {
		t.Fatal(err)
	}
	_, err = Push(context.Background(), f.pc(), "instantly", "bad", "c-1", leads(2), func(int) {})
	if err == nil || err.Error() != "Instantly: API key rejected" {
		t.Fatal(err)
	}
	if _, err := Campaigns(context.Background(), f.pc(), "mailchimp", "k"); err == nil || err.Error() != "unknown sending tool mailchimp (smartlead, instantly, lemlist, replyio, mailshake, heyreach, apollo, outreach, salesloft, meta, linkedinads or googleads)" {
		t.Fatal(err)
	}
	if _, err := Push(context.Background(), f.pc(), "smartlead", "k", "", leads(1), func(int) {}); err == nil || err.Error() != "pick a campaign" {
		t.Fatal(err)
	}
	// Smartlead campaign ids are numbers: anything else would reach a different URL.
	if _, err := Push(context.Background(), f.pc(), "smartlead", "k", "42/../../x", leads(1), func(int) {}); err == nil || err.Error() != "pick a campaign" {
		t.Fatal(err)
	}
}

func TestStopsWhenAskedAndKeepsCounts(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	f := &fake{routes: map[string]func(c call) (int, string){
		"api.lemlist.com/api/campaigns/cam_1/leads/": func(call) (int, string) {
			if n++; n == 3 {
				cancel()
			}
			return 200, `{}`
		},
	}}
	res, err := Push(ctx, f.pc(), "lemlist", "k", "cam_1", leads(10), func(int) {})
	if err == nil || res.Added != 3 || res.Sent != 3 {
		t.Fatal(err, res)
	}
}

func TestReviewedSending(t *testing.T) {
	t.Run("batch refusals say how many and why", func(t *testing.T) {
		f := &fake{routes: map[string]func(c call) (int, string){
			"server.smartlead.ai/api/v1/campaigns/42/leads": func(call) (int, string) {
				return 200, `{"upload_count":2,"invalid_email_count":2,"unsubscribed_leads":1,"block_list_count":0}`
			},
			"api.instantly.ai/api/v2/leads/add": func(call) (int, string) {
				return 200, `{"leads_uploaded":3,"in_blocklist":1,"invalid_email_count":0,"incomplete_count":1}`
			},
		}}
		sl := timed(t, "a Smartlead batch with refusals", testutil.ColdCall, func() (Result, error) {
			return Push(context.Background(), f.pc(), "smartlead", "k", "42", leads(5), func(int) {})
		})
		equal(t, sl, Result{Sent: 5, Added: 2, Refused: 3, Problems: []Problem{{Email: "leads 1–5", Reason: "Smartlead refused 3: 2 invalid emails, 1 unsubscribed"}}})
		in, _ := Push(context.Background(), f.pc(), "instantly", "k", "c-1", leads(5), func(int) {})
		equal(t, in, Result{Sent: 5, Added: 3, Refused: 2, Problems: []Problem{{Email: "leads 1–5", Reason: "Instantly refused 2: 1 on the block list, 1 incomplete"}}})
	})

	t.Run("Lemlist duplicates count as already there, however they're worded", func(t *testing.T) {
		n := 0
		f := &fake{routes: map[string]func(c call) (int, string){
			"api.lemlist.com/api/campaigns/cam_1/leads/": func(call) (int, string) {
				n++
				switch n {
				case 1:
					return 409, `{"message":"Lead already in another campaign"}`
				case 2:
					return 400, `{"message":"Lead already in the campaign"}`
				default:
					return 400, `{"message":"Invalid email"}`
				}
			},
		}}
		res := timed(t, "three Lemlist leads", testutil.ColdCall, func() (Result, error) {
			return Push(context.Background(), f.pc(), "lemlist", "k", "cam_1", leads(3), func(int) {})
		})
		equal(t, res, Result{Sent: 3, Already: 2, Refused: 1, Problems: []Problem{{Email: "person2@acme.example", Reason: "Lemlist: Invalid email"}}})
	})

	t.Run("an upload that may have gone through is not sent again", func(t *testing.T) {
		calls := 0
		f := &fake{routes: map[string]func(c call) (int, string){
			"server.smartlead.ai/api/v1/campaigns/42/leads": func(call) (int, string) { calls++; return 502, `bad gateway` },
		}}
		start := time.Now()
		_, err := Push(context.Background(), f.pc(), "smartlead", "k", "42", leads(2), func(int) {})
		testutil.Within(t, "a failed upload", time.Since(start), testutil.ColdCall)
		if err == nil || calls != 1 {
			t.Fatal(calls, err)
		}
		// A rate limit means nothing was stored, so that is retried.
		calls = 0
		f.routes["server.smartlead.ai/api/v1/campaigns/42/leads"] = func(call) (int, string) {
			if calls++; calls == 1 {
				return 429, `{}`
			}
			return 200, `{"upload_count":2}`
		}
		if res, err := Push(context.Background(), f.pc(), "smartlead", "k", "42", leads(2), func(int) {}); err != nil || res.Added != 2 || calls != 2 {
			t.Fatal(calls, res, err)
		}
	})

	t.Run("campaign ids are checked before anything is sent", func(t *testing.T) {
		start := time.Now()
		got := []error{CheckCampaign("smartlead", "Q1 VPs"), CheckCampaign("smartlead", "42"), CheckCampaign("lemlist", "cam_1"), CheckCampaign("instantly", "a/b"), CheckCampaign("nope", "1")}
		testutil.Within(t, "checking campaign ids", time.Since(start), time.Millisecond)
		msgs := make([]string, len(got))
		for i, e := range got {
			if e != nil {
				msgs[i] = e.Error()
			}
		}
		equal(t, msgs, []string{"pick a campaign", "", "", "pick a campaign", "unknown sending tool nope (smartlead, instantly, lemlist, replyio, mailshake, heyreach, apollo, outreach, salesloft, meta, linkedinads or googleads)"})
	})
}
