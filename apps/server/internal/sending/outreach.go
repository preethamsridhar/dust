package sending

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// Outreach: OAuth (the server gets the access token; see server/outreachauth.go), a JSON:API REST
// API at OutreachURL, 10,000 requests an hour per user. A lead becomes a prospect (found by email,
// or created) and then a sequence state: the prospect in a sequence, sent from a mailbox.

// OutreachURL is Outreach's API, replaced by tests and the e2e stand-in.
var OutreachURL = "https://api.outreach.io/api/v2"

// A push sends its first outreachBurst requests at once (about 100 leads), then one every
// outreachGap, which keeps a long push under Outreach's 10,000 requests an hour (one every 360
// ms). A 429 waits as long as Outreach asks (see fetch).
const (
	outreachBurst = 300
	outreachGap   = 370 * time.Millisecond
)

// Mailbox is a mailbox a sequence can send from.
type Mailbox struct {
	ID       string `json:"id"`
	Email    string `json:"email"`
	Disabled bool   `json:"disabled,omitempty"`
}

var outreachCustom = regexp.MustCompile(`^custom([1-9][0-9]?|1[0-4][0-9]|150)$`)

func outreachHeader(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/vnd.api+json"}
}

type jsonAPIList struct {
	Data []struct {
		ID         json.Number     `json:"id"`
		Attributes json.RawMessage `json:"attributes"`
	} `json:"data"`
	Links struct {
		Next string `json:"next"`
	} `json:"links"`
}

// outreachList reads every page of a collection, following links.next on Outreach's own host.
func outreachList(ctx context.Context, pc *core.ProviderContext, token, path string, each func(id string, attrs json.RawMessage)) error {
	next := OutreachURL + path
	for page := 0; next != "" && page < 100; page++ {
		res, err := fetch(ctx, pc, core.Request{URL: next, Header: outreachHeader(token)})
		if err != nil {
			return err
		}
		var list jsonAPIList
		if err := res.Decode(&list); err != nil {
			return errors.New("unexpected answer from Outreach")
		}
		for _, d := range list.Data {
			each(d.ID.String(), d.Attributes)
		}
		next = list.Links.Next
		if next != "" && !strings.HasPrefix(next, OutreachURL+"/") {
			return errors.New("Outreach sent a next page on another host")
		}
	}
	return nil
}

func outreachCampaigns(ctx context.Context, pc *core.ProviderContext, token string) ([]Campaign, error) {
	var out []Campaign
	err := outreachList(ctx, pc, token, "/sequences?page%5Bsize%5D=100&count=false", func(id string, raw json.RawMessage) {
		var a struct {
			Name    string `json:"name"`
			Enabled bool   `json:"enabled"`
		}
		_ = json.Unmarshal(raw, &a)
		st := "paused"
		if a.Enabled {
			st = "active"
		}
		out = append(out, Campaign{ID: id, Name: a.Name, Status: st})
	})
	return out, err
}

// Mailboxes lists what a tool sends from: Outreach mailboxes, HeyReach LinkedIn accounts.
func Mailboxes(ctx context.Context, pc *core.ProviderContext, tool, key string) ([]Mailbox, error) {
	if tool == "apollo" {
		ms, err := apolloMailboxes(ctx, pc, key)
		if err != nil {
			return nil, wrap(tool, err)
		}
		return ms, nil
	}
	if tool == "heyreach" {
		ms, err := heyreachAccounts(ctx, pc, key)
		if err != nil {
			return nil, wrap(tool, err)
		}
		return ms, nil
	}
	if tool != "outreach" {
		return []Mailbox{}, nil
	}
	out := []Mailbox{}
	err := outreachList(ctx, pc, key, "/mailboxes?page%5Bsize%5D=100&count=false", func(id string, raw json.RawMessage) {
		var a struct {
			Email        string `json:"email"`
			SendDisabled bool   `json:"sendDisabled"`
		}
		_ = json.Unmarshal(raw, &a)
		out = append(out, Mailbox{ID: id, Email: a.Email, Disabled: a.SendDisabled})
	})
	if err != nil {
		return nil, wrap(tool, err)
	}
	return out, nil
}

// outreachMessage is the first error's detail (or title) in a JSON:API error answer.
func outreachMessage(res core.JSONResponse) string {
	var body struct {
		Errors []struct {
			ID     string `json:"id"`
			Title  string `json:"title"`
			Detail string `json:"detail"`
		} `json:"errors"`
	}
	_ = res.Decode(&body)
	for _, e := range body.Errors {
		if e.Detail != "" {
			return e.Detail
		}
		if e.Title != "" {
			return e.Title
		}
	}
	return "HTTP " + strconv.Itoa(res.Status)
}

func ref(typ, id string) map[string]any {
	n, _ := strconv.ParseInt(id, 10, 64)
	return map[string]any{"data": map[string]any{"type": typ, "id": n}}
}

func outreachPush(ctx context.Context, pc *core.ProviderContext, token, sequence, mailbox string, leads []Lead, r *Result, onProgress func(int)) error {
	calls := 0
	call := func(req core.Request, accept ...int) (core.JSONResponse, error) {
		if calls >= outreachBurst {
			if err := pause(ctx, pc, outreachGap); err != nil {
				return core.JSONResponse{}, err
			}
		}
		calls++
		req.Header = outreachHeader(token)
		return fetch(ctx, pc, req, accept...)
	}
	for _, l := range leads {
		if err := ctx.Err(); err != nil {
			return err
		}
		// The prospect: found by email, or created.
		res, err := call(core.Request{URL: OutreachURL + "/prospects?count=false&filter%5Bemails%5D=" + url.QueryEscape(l.Email)})
		if err != nil {
			return err
		}
		var found jsonAPIList
		if err := res.Decode(&found); err != nil {
			return errors.New("unexpected answer looking up a prospect")
		}
		// Templates read Outreach's own custom fields: variables named custom1 to custom150.
		custom := map[string]any{}
		for k, v := range l.Custom {
			if outreachCustom.MatchString(k) && strings.TrimSpace(v) != "" {
				custom[k] = v
			}
		}
		prospect := ""
		if len(found.Data) > 0 {
			prospect = found.Data[0].ID.String()
			// Someone already in Outreach still gets the copy written for them (an opener, say).
			if len(custom) > 0 {
				n, _ := strconv.ParseInt(prospect, 10, 64)
				res, err := call(core.Request{Method: "PATCH", URL: OutreachURL + "/prospects/" + url.PathEscape(prospect), RawBody: jsonText(map[string]any{
					"data": map[string]any{"type": "prospect", "id": n, "attributes": custom}})}, 400, 404, 422)
				if err != nil {
					return err
				}
				if res.Status >= 300 {
					r.Sent++
					r.problem(l.Email, "Outreach: "+outreachMessage(res))
					onProgress(r.Sent)
					continue
				}
			}
		} else {
			attrs := fields(map[string]any{"firstName": l.FirstName, "lastName": l.LastName, "title": l.Title, "company": l.Company,
				"websiteUrl1": l.Website, "linkedInUrl": l.LinkedIn})
			attrs["emails"] = []string{l.Email}
			for k, v := range custom {
				attrs[k] = v
			}
			res, err := call(core.Request{Method: "POST", URL: OutreachURL + "/prospects", RawBody: jsonText(map[string]any{
				"data": map[string]any{"type": "prospect", "attributes": attrs}})}, 400, 422)
			if err != nil {
				return err
			}
			if res.Status >= 300 {
				r.Sent++
				r.problem(l.Email, "Outreach: "+outreachMessage(res))
				onProgress(r.Sent)
				continue
			}
			var made struct {
				Data struct {
					ID json.Number `json:"id"`
				} `json:"data"`
			}
			if err := res.Decode(&made); err != nil || made.Data.ID == "" {
				return errors.New("unexpected answer creating a prospect")
			}
			prospect = made.Data.ID.String()
		}
		// Into the sequence.
		res, err = call(core.Request{Method: "POST", URL: OutreachURL + "/sequenceStates", RawBody: jsonText(map[string]any{
			"data": map[string]any{"type": "sequenceState", "relationships": map[string]any{
				"prospect": ref("prospect", prospect), "sequence": ref("sequence", sequence), "mailbox": ref("mailbox", mailbox),
			}}})}, 400, 422)
		if err != nil {
			return err
		}
		r.Sent++
		switch msg := outreachMessage(res); {
		case res.Status < 300:
			r.Added++
		case strings.Contains(strings.ToLower(msg), "already"):
			r.Already++
		default:
			r.problem(l.Email, "Outreach: "+msg)
		}
		onProgress(r.Sent)
	}
	return nil
}

func jsonText(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}
