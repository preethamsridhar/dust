package sending

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// ApolloURL is Apollo's API, replaced by tests and the e2e stand-in.
var ApolloURL = "https://api.apollo.io/api/v1"

const apolloBatch = 100

func apolloAuth(key string) map[string]string { return map[string]string{"x-api-key": key} }

func apolloCampaigns(ctx context.Context, pc *core.ProviderContext, key string) ([]Campaign, error) {
	var out []Campaign
	for page := 1; page <= 50; page++ {
		res, err := fetch(ctx, pc, core.Request{Method: "POST", URL: fmt.Sprintf("%s/emailer_campaigns/search?page=%d&per_page=100", ApolloURL, page), Header: apolloAuth(key)})
		if err != nil {
			return nil, err
		}
		var body struct {
			Pagination struct {
				TotalPages int `json:"total_pages"`
			} `json:"pagination"`
			Campaigns []struct {
				ID       string `json:"id"`
				Name     string `json:"name"`
				Active   bool   `json:"active"`
				Archived bool   `json:"archived"`
			} `json:"emailer_campaigns"`
		}
		if err := res.Decode(&body); err != nil {
			return nil, errors.New("unexpected answer listing sequences")
		}
		for _, c := range body.Campaigns {
			if c.Archived { // an archived sequence takes no one
				continue
			}
			st := "paused"
			if c.Active {
				st = "active"
			}
			out = append(out, Campaign{ID: c.ID, Name: c.Name, Status: st})
		}
		if page >= body.Pagination.TotalPages || len(body.Campaigns) == 0 {
			break
		}
	}
	return out, nil
}

func apolloMailboxes(ctx context.Context, pc *core.ProviderContext, key string) ([]Mailbox, error) {
	res, err := fetch(ctx, pc, core.Request{URL: ApolloURL + "/email_accounts", Header: apolloAuth(key)})
	if err != nil {
		return nil, err
	}
	var body struct {
		Accounts []struct {
			ID     string `json:"id"`
			Email  string `json:"email"`
			Active bool   `json:"active"`
		} `json:"email_accounts"`
	}
	if err := res.Decode(&body); err != nil {
		return nil, errors.New("unexpected answer listing mailboxes")
	}
	out := []Mailbox{}
	for _, a := range body.Accounts {
		out = append(out, Mailbox{ID: a.ID, Email: a.Email, Disabled: !a.Active})
	}
	return out, nil
}

// apolloAlready are the reasons Apollo skips someone who is, or was, in a sequence already.
var apolloAlready = map[string]bool{
	"contacts_already_exists_in_current_campaign":  true,
	"contacts_active_in_other_campaigns":           true,
	"contacts_finished_in_other_campaigns":         true,
	"enrollment_criteria_active_in_other_sequence": true,
}

// apolloReasons says in words why Apollo skipped a contact.
var apolloReasons = map[string]string{
	"contact_not_found":                      "the contact wasn't found",
	"contacts_without_email":                 "it has no email",
	"contacts_unverified_email":              "its email isn't verified",
	"contacts_with_job_change":               "the person changed jobs",
	"contacts_in_same_company":               "someone at the same company is in the sequence",
	"contacts_without_ownership_permission":  "you don't own the contact",
	"contacts_in_pending_state":              "the contact is still being set up",
	"enrollment_criteria_email_not_verified": "its email isn't verified",
	"enrollment_criteria_no_phone_number":    "the sequence needs a phone number",
	"enrollment_criteria_no_linkedin_url":    "the sequence needs a LinkedIn URL",
	"enrollment_criteria_owner":              "the sequence only takes contacts its owner owns",
}

// apolloPush finds or creates each lead as a contact (matched by email and never overwritten), then
// enrolls them in the sequence from one mailbox, 100 at a time. Apollo skips anyone already in this
// sequence or active or finished in another one: they count as already there.
func apolloPush(ctx context.Context, pc *core.ProviderContext, key, campaign, from string, leads []Lead, r *Result, onProgress func(int)) error {
	for start := 0; start < len(leads); start += apolloBatch {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch := leads[start:min(start+apolloBatch, len(leads))]
		contacts := make([]any, 0, len(batch))
		for _, l := range batch {
			contacts = append(contacts, fields(map[string]any{
				"email": l.Email, "first_name": l.FirstName, "last_name": l.LastName, "organization_name": l.Company,
				"title": l.Title, "linkedin_url": l.LinkedIn,
			}))
		}
		res, err := fetch(ctx, pc, core.Request{Method: "POST", URL: ApolloURL + "/contacts/bulk_create", Header: apolloAuth(key),
			Body: map[string]any{"contacts": contacts, "run_dedupe": true}})
		if err != nil {
			return err
		}
		var made struct {
			Created  []struct{ ID, Email string } `json:"created_contacts"`
			Existing []struct{ ID, Email string } `json:"existing_contacts"`
		}
		if err := res.Decode(&made); err != nil {
			return errors.New("unexpected answer creating contacts")
		}
		ids := map[string]string{}
		for _, c := range append(made.Created, made.Existing...) {
			ids[strings.ToLower(c.Email)] = c.ID
		}
		q := url.Values{"emailer_campaign_id": {campaign}, "send_email_from_email_account_id": {from}}
		var enroll []Lead
		seen := map[string]bool{}
		for _, l := range batch {
			id := ids[strings.ToLower(l.Email)]
			switch {
			case id == "":
				r.Sent++
				r.problem(l.Email, "Apollo didn't create the contact")
			case seen[id]: // two emails Apollo matched to one contact: sent once
				r.Sent++
				r.Already++
			default:
				seen[id] = true
				q.Add("contact_ids[]", id)
				enroll = append(enroll, l)
			}
		}
		if len(enroll) > 0 {
			res, err := fetch(ctx, pc, core.Request{Method: "POST", URL: ApolloURL + "/emailer_campaigns/" + url.PathEscape(campaign) + "/add_contact_ids?" + q.Encode(), Header: apolloAuth(key)})
			if err != nil {
				return err
			}
			var out struct {
				Contacts []struct{ ID string } `json:"contacts"`
				Skipped  map[string]string     `json:"skipped_contact_ids"`
			}
			if err := res.Decode(&out); err != nil {
				return errors.New("unexpected answer adding contacts to the sequence")
			}
			added := map[string]bool{}
			for _, c := range out.Contacts {
				added[c.ID] = true
			}
			for _, l := range enroll {
				id := ids[strings.ToLower(l.Email)]
				reason, skipped := out.Skipped[id]
				r.Sent++
				switch {
				case added[id]:
					r.Added++
				case apolloAlready[reason]:
					r.Already++
				case skipped:
					words := apolloReasons[reason]
					if words == "" {
						words = strings.ReplaceAll(reason, "_", " ")
					}
					r.problem(l.Email, "Apollo: not added to the sequence: "+words)
				default:
					r.problem(l.Email, "Apollo didn't say whether it added the contact")
				}
			}
		}
		onProgress(r.Sent)
	}
	return nil
}
