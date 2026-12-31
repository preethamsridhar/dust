package sending

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// MailshakeURL is Mailshake's API (api-docs.mailshake.com), replaced by tests and the e2e stand-in.
// Every operation answers GET or POST; reads use GET so a rate-limited one can be retried.
var MailshakeURL = "https://api.mailshake.com/2017-04-01"

const (
	mailshakeBatch = 100
	// Adding recipients is asynchronous: Dust asks how the import went every mailshakeWait, for up
	// to mailshakePolls times (3 minutes).
	mailshakePolls = 120
	mailshakeWait  = 1500 * time.Millisecond
)

func mailshakeAuth(key string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + key}
}

// mailshakeCall sends r and turns Mailshake's own error answer ({"code", "error"}) into its words.
func mailshakeCall(ctx context.Context, pc *core.ProviderContext, r core.Request) (core.JSONResponse, error) {
	res, err := fetch(ctx, pc, r, 400, 404, 409)
	if err != nil {
		return res, err
	}
	if res.Status >= 400 {
		msg := ""
		if res.Body != nil {
			msg = res.Body.Get("error").Text()
		}
		if msg == "" {
			msg = "HTTP " + strconv.Itoa(res.Status)
		}
		return res, &core.ProviderError{Message: msg, Status: res.Status}
	}
	return res, nil
}

func mailshakeCampaigns(ctx context.Context, pc *core.ProviderContext, key string) ([]Campaign, error) {
	var out []Campaign
	next := ""
	for page := 0; page < 100; page++ {
		u := MailshakeURL + "/campaigns/list?perPage=100"
		if next != "" {
			u += "&nextToken=" + url.QueryEscape(next)
		}
		res, err := mailshakeCall(ctx, pc, core.Request{URL: u, Header: mailshakeAuth(key)})
		if err != nil {
			return nil, err
		}
		var p struct {
			Next    *string `json:"nextToken"`
			Results []struct {
				ID       int64  `json:"id"`
				Title    string `json:"title"`
				Archived bool   `json:"isArchived"`
				Paused   bool   `json:"isPaused"`
			} `json:"results"`
		}
		if err := res.Decode(&p); err != nil {
			return nil, errors.New("unexpected answer listing campaigns")
		}
		for _, c := range p.Results {
			if c.Archived {
				continue
			}
			st := "active"
			if c.Paused {
				st = "paused"
			}
			out = append(out, Campaign{ID: strconv.FormatInt(c.ID, 10), Name: c.Title, Status: st})
		}
		if p.Next == nil || *p.Next == "" || len(p.Results) == 0 {
			break
		}
		next = *p.Next
	}
	return out, nil
}

func idempotencyKey() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "dust-" + hex.EncodeToString(b)
}

// mailshakePush adds recipients 100 at a time and waits for each import to finish. Mailshake
// ignores an address already in the campaign or on the unsubscribe list, and says which.
func mailshakePush(ctx context.Context, pc *core.ProviderContext, key, campaign string, leads []Lead, r *Result, onProgress func(int)) error {
	id, _ := strconv.ParseInt(campaign, 10, 64)
	for start := 0; start < len(leads); start += mailshakeBatch {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch := leads[start:min(start+mailshakeBatch, len(leads))]
		list := make([]map[string]any, len(batch))
		inBatch := map[string]bool{}
		for i, l := range batch {
			inBatch[strings.ToLower(l.Email)] = true
			list[i] = fields(map[string]any{
				"emailAddress": l.Email, "fullName": strings.TrimSpace(l.FirstName + " " + l.LastName),
				"linkedInUrl": l.LinkedIn, "account": l.Company,
				"fields": custom(l, map[string]string{"title": l.Title, "website": l.Website}),
			})
		}
		h := mailshakeAuth(key)
		// The same key on a retry after a rate limit: Mailshake won't import the batch twice.
		h["Idempotency-Key"] = idempotencyKey()
		res, err := mailshakeCall(ctx, pc, core.Request{
			Method: "POST", URL: MailshakeURL + "/recipients/add", Header: h,
			// truncateExtraFields false: more than Mailshake's 30 fields is an error, not silently dropped.
			Body: map[string]any{"campaignID": id, "addresses": list, "addAsNewList": false, "truncateExtraFields": false},
		})
		if err != nil {
			return err
		}
		var added struct {
			Invalid []string `json:"invalidEmails"`
			Empty   bool     `json:"isEmpty"`
			Status  any      `json:"checkStatusID"`
		}
		if err := res.Decode(&added); err != nil {
			return errors.New("unexpected answer adding recipients")
		}
		// Nothing left to import (every address was invalid): there is no import to wait for.
		var problems mailshakeProblems
		if statusID := idText(added.Status); !added.Empty && statusID != "" {
			if problems, err = mailshakeWaitFor(ctx, pc, key, statusID); err != nil {
				return err
			}
		}
		seen := map[string]bool{}
		refuse := func(emails []string, reason string) {
			for _, e := range emails {
				if k := strings.ToLower(e); inBatch[k] && !seen[k] {
					seen[k] = true
					r.problem(e, "Mailshake: "+reason)
				}
			}
		}
		before := r.Refused
		refuse(added.Invalid, "invalid email")
		refuse(problems.Unsubscribed, "unsubscribed")
		refuse(problems.OverLimit, "over the account's recipient limit")
		already := 0
		for _, e := range problems.Already {
			if k := strings.ToLower(e); inBatch[k] && !seen[k] {
				seen[k] = true
				already++
			}
		}
		r.Sent += len(batch)
		r.Already += already
		r.Added += len(batch) - already - (r.Refused - before)
		onProgress(r.Sent)
	}
	return nil
}

type mailshakeProblems struct {
	Unsubscribed []string `json:"unsubscribedEmails"`
	Already      []string `json:"alreadyInCampaignEmails"`
	OverLimit    []string `json:"passedAccountLimitEmails"`
}

func mailshakeWaitFor(ctx context.Context, pc *core.ProviderContext, key, statusID string) (mailshakeProblems, error) {
	for try := 0; try < mailshakePolls; try++ {
		res, err := mailshakeCall(ctx, pc, core.Request{URL: MailshakeURL + "/recipients/add-status?statusID=" + url.QueryEscape(statusID), Header: mailshakeAuth(key)})
		if err != nil {
			return mailshakeProblems{}, err
		}
		var s struct {
			Finished bool               `json:"isFinished"`
			Problems *mailshakeProblems `json:"problems"`
		}
		if err := res.Decode(&s); err != nil {
			return mailshakeProblems{}, errors.New("unexpected answer checking the import")
		}
		if s.Finished {
			if s.Problems == nil {
				return mailshakeProblems{}, nil
			}
			return *s.Problems, nil
		}
		if err := pause(ctx, pc, mailshakeWait); err != nil {
			return mailshakeProblems{}, err
		}
	}
	return mailshakeProblems{}, errors.New("still adding the recipients after 3 minutes: check the campaign in Mailshake before sending these rows again")
}
