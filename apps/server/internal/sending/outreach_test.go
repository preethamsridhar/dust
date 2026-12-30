package sending

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const outreachHost = "api.outreach.io/api/v2"

func TestOutreach(t *testing.T) {
	t.Run("sequences, page by page, enabled ones active", func(t *testing.T) {
		f := &fake{routes: map[string]func(call) (int, string){
			outreachHost + "/sequences": func(c call) (int, string) {
				if c.header.Get("Authorization") != "Bearer tok" {
					return 401, `{"errors":[{"id":"unauthorized","title":"Unauthorized"}]}`
				}
				if c.url.Query().Get("page[after]") == "" {
					return 200, `{"data":[{"type":"sequence","id":1,"attributes":{"name":"Q1 outbound","enabled":true}}],
						"links":{"next":"https://api.outreach.io/api/v2/sequences?page%5Bsize%5D=100&page%5Bafter%5D=abc"}}`
				}
				return 200, `{"data":[{"type":"sequence","id":2,"attributes":{"name":"Old play","enabled":false}}],"links":{}}`
			},
		}}
		got, took := testutil.Fastest(3, func() []Campaign {
			cs, err := Campaigns(context.Background(), f.pc(), "outreach", "tok")
			if err != nil {
				t.Fatal(err)
			}
			return cs
		})
		testutil.Within(t, "listing 2 pages of sequences", took, 50*time.Millisecond)
		equal(t, got, []Campaign{{ID: "1", Name: "Q1 outbound", Status: "active"}, {ID: "2", Name: "Old play", Status: "paused"}})
	})

	t.Run("mailboxes, with the ones that can't send marked", func(t *testing.T) {
		f := &fake{routes: map[string]func(call) (int, string){
			outreachHost + "/mailboxes": func(call) (int, string) {
				return 200, `{"data":[{"type":"mailbox","id":7,"attributes":{"email":"ada@acme.example","sendDisabled":false}},
					{"type":"mailbox","id":8,"attributes":{"email":"old@acme.example","sendDisabled":true}}],"links":{}}`
			},
		}}
		got, err := Mailboxes(context.Background(), f.pc(), "outreach", "tok")
		if err != nil {
			t.Fatal(err)
		}
		equal(t, got, []Mailbox{{ID: "7", Email: "ada@acme.example"}, {ID: "8", Email: "old@acme.example", Disabled: true}})
	})

	t.Run("push: finds or creates each prospect, then adds them to the sequence from the mailbox", func(t *testing.T) {
		existing := map[string]string{"person0@acme.example": "11", "person2@acme.example": "13"}
		var created []map[string]any
		var states []map[string]any
		var patched []string
		f := &fake{routes: map[string]func(call) (int, string){
			outreachHost + "/prospects": func(c call) (int, string) {
				if c.method == "GET" {
					if id, ok := existing[c.url.Query().Get("filter[emails]")]; ok {
						return 200, `{"data":[{"type":"prospect","id":` + id + `}]}`
					}
					return 200, `{"data":[]}`
				}
				if c.header.Get("Content-Type") != "application/vnd.api+json" {
					return 415, `{"errors":[{"id":"unsupportedMediaType"}]}`
				}
				if c.method == "PATCH" {
					raw, _ := json.Marshal(c.body)
					patched = append(patched, c.url.Path+" "+string(raw))
					return 200, `{"data":{"type":"prospect","id":11}}`
				}
				attrs := c.body.(map[string]any)["data"].(map[string]any)["attributes"].(map[string]any)
				if attrs["emails"].([]any)[0] == "person3@acme.example" {
					return 422, `{"errors":[{"id":"validationError","title":"Validation Error","detail":"Emails is invalid"}]}`
				}
				created = append(created, attrs)
				return 201, `{"data":{"type":"prospect","id":12}}`
			},
			outreachHost + "/sequenceStates": func(c call) (int, string) {
				rel := c.body.(map[string]any)["data"].(map[string]any)["relationships"].(map[string]any)
				states = append(states, rel)
				if rel["prospect"].(map[string]any)["data"].(map[string]any)["id"] == float64(13) {
					return 422, `{"errors":[{"id":"validationError","title":"Validation Error","detail":"Prospect is already active in this sequence"}]}`
				}
				return 201, `{"data":{"type":"sequenceState","id":99,"attributes":{"state":"active"}}}`
			},
		}}
		ls := leads(4)
		ls[1].Custom = map[string]string{"custom1": "Loved your talk", "opener": "not an Outreach field"}
		// An existing prospect gets the custom fields mapped for it, before it joins the sequence.
		ls[0].Custom = map[string]string{"custom1": "Saw the Denver office", "custom2": " "}
		var progress []int
		start := time.Now()
		res, err := PushFrom(context.Background(), f.pc(), "outreach", "tok", "5", "7", ls, func(done int) { progress = append(progress, done) })
		testutil.Within(t, "pushing 4 leads (rate-limit pauses faked)", time.Since(start), 100*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		equal(t, res, Result{Sent: 4, Added: 2, Already: 1, Refused: 1,
			Problems: []Problem{{Email: "person3@acme.example", Reason: "Outreach: Emails is invalid"}}})
		equal(t, progress, []int{1, 2, 3, 4})
		equal(t, created, []map[string]any{{"emails": []any{"person1@acme.example"}, "firstName": "Person1", "lastName": "Example",
			"title": "VP Sales", "company": "Acme", "websiteUrl1": "https://www.acme.example", "linkedInUrl": "https://www.linkedin.com/in/p1",
			"custom1": "Loved your talk"}})
		equal(t, patched, []string{`/api/v2/prospects/11 {"data":{"attributes":{"custom1":"Saw the Denver office"},"id":11,"type":"prospect"}}`})
		equal(t, states[0], map[string]any{
			"prospect": map[string]any{"data": map[string]any{"type": "prospect", "id": float64(11)}},
			"sequence": map[string]any{"data": map[string]any{"type": "sequence", "id": float64(5)}},
			"mailbox":  map[string]any{"data": map[string]any{"type": "mailbox", "id": float64(7)}},
		})
	})

	t.Run("refusals before anything is sent", func(t *testing.T) {
		f := &fake{}
		for _, c := range []struct{ campaign, from, want string }{
			{"", "7", "pick a campaign"},
			{"5", "", "pick a mailbox to send from"},
			{"5", "7/../x", "pick a mailbox to send from"},
		} {
			var in *InputError
			if _, err := PushFrom(context.Background(), f.pc(), "outreach", "tok", c.campaign, c.from, leads(1), func(int) {}); !errors.As(err, &in) || err.Error() != c.want {
				t.Fatal(c, err)
			}
		}
		if len(f.calls) != 0 {
			t.Fatal(f.calls)
		}
	})

	t.Run("an expired or revoked token says to connect again", func(t *testing.T) {
		f := &fake{routes: map[string]func(call) (int, string){
			outreachHost + "/sequences": func(call) (int, string) {
				return 401, `{"errors":[{"id":"unauthorized","title":"Unauthorized","detail":"The access token is invalid"}]}`
			},
		}}
		_, err := Campaigns(context.Background(), f.pc(), "outreach", "tok")
		if err == nil || !strings.HasPrefix(err.Error(), "Outreach: ") {
			t.Fatal(err)
		}
	})
}
