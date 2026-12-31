package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/gsheets/gsheetsfake"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// Google Ads signs in with the Google service account Sheets uses, and its setting is the account id.
func TestSendToGoogleAds(t *testing.T) {
	var mu sync.Mutex
	var auth []string
	var ingested int
	dm := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		auth = append(auth, r.Header.Get("Authorization"))
		switch {
		case r.URL.Path == "/v1/accountTypes/GOOGLE_ADS/accounts/1234567890/userLists":
			io.WriteString(w, `{"userLists":[{"id":"555","displayName":"Q1 VPs","membershipStatus":"OPEN","ingestedUserListInfo":{"uploadKeyTypes":["CONTACT_ID"]}}]}`)
		case r.URL.Path == "/v1/audienceMembers:ingest":
			var body struct {
				Members []any `json:"audienceMembers"`
			}
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
			ingested += len(body.Members)
			io.WriteString(w, `{"requestId":"r1"}`)
		default:
			w.WriteHeader(404)
		}
	})
	tools := map[string]http.Handler{"https://datamanager.googleapis.com/": dm}

	t.Run("needs the service account key as well as the account id", func(t *testing.T) {
		e := newSendEnvWith(t, map[string]string{"GOOGLE_ADS_ACCOUNT_ID": "123-456-7890"}, tools)
		listed := e.call("GET", "/sending/tools", nil).list()
		equal(t, listed[len(listed)-1], map[string]any{"id": "googleads", "name": "Google Ads", "configured": false})
		res := e.call("GET", "/sending/googleads/campaigns", nil)
		equal(t, []any{res.status, res.obj()["error"]}, []any{400, "Add a Google service account key in Settings first: Google Ads uploads with it, as a user of the Google Ads account."})
	})

	t.Run("a token Google turns away is dropped, so the next call signs in again", func(t *testing.T) {
		g := gsheetsfake.New(t)
		var calls int
		flaky := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls == 1 {
				w.WriteHeader(401)
				io.WriteString(w, `{"error":{"code":401,"message":"Request had invalid authentication credentials.","status":"UNAUTHENTICATED"}}`)
				return
			}
			dm.ServeHTTP(w, r)
		})
		e := newSendEnvWith(t, map[string]string{"GOOGLE_ADS_ACCOUNT_ID": "1234567890", "DUST_GOOGLE_SERVICE_ACCOUNT": g.KeyJSON()}, map[string]http.Handler{"https://datamanager.googleapis.com/": flaky})
		equal(t, e.call("GET", "/sending/googleads/campaigns", nil).status, 502)
		start := time.Now()
		equal(t, e.call("GET", "/sending/googleads/campaigns", nil).status, 200)
		testutil.Within(t, "signing in again and listing", time.Since(start), testutil.ColdCall)
		equal(t, g.Tokens, 2)
	})

	t.Run("lists audiences and adds people with the service account's token", func(t *testing.T) {
		g := gsheetsfake.New(t)
		e := newSendEnvWith(t, map[string]string{"GOOGLE_ADS_ACCOUNT_ID": "123-456-7890", "DUST_GOOGLE_SERVICE_ACCOUNT": g.KeyJSON()}, tools)
		listed := e.call("GET", "/sending/tools", nil).list()
		equal(t, listed[len(listed)-1], map[string]any{"id": "googleads", "name": "Google Ads", "configured": true})
		start := time.Now()
		cs := e.call("GET", "/sending/googleads/campaigns", nil)
		testutil.Within(t, "listing Google Ads audiences", time.Since(start), testutil.ColdCall)
		expectMatch(t, "audiences", cs.json, []any{map[string]any{"id": "1234567890/555", "name": "Q1 VPs (123-456-7890)"}})

		res := e.call("POST", "/tables/"+e.table+"/send", e.body(map[string]any{"tool": "googleads", "campaign": "1234567890/555", "custom": map[string]any{}}))
		if res.status != 202 {
			t.Fatal(res.status, res.text)
		}
		e.sender.Wait()
		mu.Lock()
		defer mu.Unlock()
		equal(t, ingested, 2)
		for _, a := range auth {
			if !strings.HasPrefix(a, "Bearer ya29.fake-") {
				t.Fatal("not the service account's token:", a)
			}
		}
		got := e.call("GET", "/tables/"+e.table+"/send", nil).obj()
		equal(t, got["summary"], "Sent 2 people to the Q1 VPs audience in Google Ads (Google can take up to a day to match them). 2 rows without an email were left out. 1 row repeated an email and was sent once.")
	})
}
