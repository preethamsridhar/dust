package sending

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// HeyReachURL is HeyReach's public API, replaced by tests and the e2e stand-in.
var HeyReachURL = "https://api.heyreach.io/api/public"

const (
	heyreachBatch = 100
	heyreachPages = 50
)

func heyreachAuth(key string) map[string]string { return map[string]string{"X-API-KEY": key} }

// heyreachList reads every page of a GetAll endpoint, 100 items at a time.
func heyreachList(ctx context.Context, pc *core.ProviderContext, key, path string, extra map[string]any, each func(item map[string]any)) error {
	for page := range heyreachPages {
		body := map[string]any{"offset": page * 100, "limit": 100, "keyword": ""}
		for k, v := range extra {
			body[k] = v
		}
		res, err := fetch(ctx, pc, core.Request{Method: "POST", URL: HeyReachURL + path, Header: heyreachAuth(key), Body: body})
		if err != nil {
			return err
		}
		var out struct {
			TotalCount any              `json:"totalCount"`
			Items      []map[string]any `json:"items"`
		}
		if err := res.Decode(&out); err != nil {
			return errors.New("unexpected answer listing " + strings.TrimSuffix(strings.TrimPrefix(path, "/"), "/GetAll"))
		}
		for _, it := range out.Items {
			each(it)
		}
		total, _ := strconv.Atoi(idText(out.TotalCount))
		if len(out.Items) < 100 || (total > 0 && (page+1)*100 >= total) {
			return nil
		}
	}
	return nil
}

func heyreachCampaigns(ctx context.Context, pc *core.ProviderContext, key string) ([]Campaign, error) {
	var out []Campaign
	err := heyreachList(ctx, pc, key, "/campaign/GetAll", map[string]any{"statuses": []string{}, "accountIds": []int{}}, func(it map[string]any) {
		name, _ := it["name"].(string)
		st, _ := it["status"].(string)
		st = status(st)
		if st == "in_progress" {
			st = "active"
		}
		out = append(out, Campaign{ID: idText(it["id"]), Name: name, Status: st})
	})
	return out, err
}

// heyreachAccounts lists the LinkedIn accounts leads can be sent from; one that is off or whose
// sign-in has lapsed can't send.
func heyreachAccounts(ctx context.Context, pc *core.ProviderContext, key string) ([]Mailbox, error) {
	out := []Mailbox{}
	err := heyreachList(ctx, pc, key, "/li_account/GetAll", nil, func(it map[string]any) {
		email, _ := it["emailAddress"].(string)
		active, _ := it["isActive"].(bool)
		valid, _ := it["authIsValid"].(bool)
		out = append(out, Mailbox{ID: idText(it["id"]), Email: email, Disabled: !active || !valid})
	})
	return out, err
}

// heyreachPush adds the leads to the campaign, sent from one LinkedIn account, 100 to a request.
// HeyReach gives counts, not which lead: an updated lead was there already.
func heyreachPush(ctx context.Context, pc *core.ProviderContext, key, campaign, from string, leads []Lead, r *Result, onProgress func(int)) error {
	id, _ := strconv.ParseInt(campaign, 10, 64)
	account, _ := strconv.ParseInt(from, 10, 64)
	for start := 0; start < len(leads); start += heyreachBatch {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch := leads[start:min(start+heyreachBatch, len(leads))]
		pairs := make([]any, 0, len(batch))
		for _, l := range batch {
			c := custom(l, nil)
			names := make([]string, 0, len(c))
			for k := range c {
				names = append(names, k)
			}
			sort.Strings(names)
			cf := []any{}
			for _, k := range names {
				cf = append(cf, map[string]any{"name": k, "value": c[k]})
			}
			// Every lead field is in HeyReach's schema, so each is sent, empty if unknown.
			pairs = append(pairs, map[string]any{"linkedInAccountId": account, "lead": map[string]any{
				"firstName": l.FirstName, "lastName": l.LastName, "profileUrl": l.LinkedIn, "companyName": l.Company, "position": l.Title,
				"emailAddress": l.Email, "location": "", "summary": "", "about": "", "customUserFields": cf,
			}})
		}
		res, err := fetch(ctx, pc, core.Request{
			Method: "POST", URL: HeyReachURL + "/campaign/AddLeadsToCampaignV2", Header: heyreachAuth(key),
			Body: map[string]any{"campaignId": id, "accountLeadPairs": pairs, "resumePausedCampaign": false, "resumeFinishedCampaign": false},
		})
		if err != nil {
			return err
		}
		var out struct {
			Added   int `json:"addedLeadsCount"`
			Updated int `json:"updatedLeadsCount"`
			Failed  int `json:"failedLeadsCount"`
		}
		if err := res.Decode(&out); err != nil {
			return errors.New("unexpected answer adding leads")
		}
		r.Sent += len(batch)
		r.Added += out.Added
		r.Already += out.Updated
		r.refusedBatch("heyreach", start, len(batch), out.Failed)
		// Whatever HeyReach didn't count is reported, not lost.
		if missing := len(batch) - out.Added - out.Updated - out.Failed; missing > 0 {
			r.refusedBatch("heyreach", start, len(batch), missing, missing, "not counted by HeyReach")
		}
		onProgress(r.Sent)
	}
	return nil
}
