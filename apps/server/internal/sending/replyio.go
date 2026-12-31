package sending

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// ReplyioURL is Reply.io's API v3, replaced by tests and the e2e stand-in.
var ReplyioURL = "https://api.reply.io/v3"

const replyioBatch = 100

func replyioAuth(key string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + key}
}

func replyioCampaigns(ctx context.Context, pc *core.ProviderContext, key string) ([]Campaign, error) {
	var out []Campaign
	for skip := 0; skip < 10_000; skip += 1000 {
		res, err := fetch(ctx, pc, core.Request{URL: fmt.Sprintf("%s/sequences?top=1000&skip=%d&isArchived=false", ReplyioURL, skip), Header: replyioAuth(key)})
		if err != nil {
			return nil, err
		}
		var page struct {
			Items []struct {
				ID     int64  `json:"id"`
				Name   string `json:"name"`
				Status string `json:"status"`
			} `json:"items"`
			HasMore bool `json:"hasMore"`
		}
		if err := res.Decode(&page); err != nil {
			return nil, errors.New("unexpected answer listing sequences")
		}
		for _, s := range page.Items {
			st := status(s.Status)
			if st == "new" {
				st = "draft"
			}
			out = append(out, Campaign{ID: strconv.FormatInt(s.ID, 10), Name: s.Name, Status: st})
		}
		if !page.HasMore || len(page.Items) == 0 {
			break
		}
	}
	return out, nil
}

// replyioReasons says in words why Reply.io didn't enroll a contact.
var replyioReasons = map[string]string{
	"contactOptedOut":                   "the contact opted out",
	"contactNotFound":                   "the contact wasn't found",
	"skippedByOwner":                    "the contact's owner skipped it",
	"stepNotReachable":                  "the sequence's first step can't be reached",
	"batchLimitExceeded":                "too many contacts at once",
	"reEnrollmentBouncedOnPreviousPass": "an email to it bounced before",
	"reEnrollmentInCooldown":            "it was in this sequence recently",
	"reEnrollmentBlacklisted":           "it is on the blacklist",
}

// replyioPush creates the leads as contacts and enrolls them in the sequence, 100 to a request.
// skipExisting leaves a contact Reply.io already has untouched and unenrolled: it may be in another
// sequence, and it is counted as already there, never sent twice.
func replyioPush(ctx context.Context, pc *core.ProviderContext, key, campaign string, leads []Lead, r *Result, onProgress func(int)) error {
	seq, _ := strconv.ParseInt(campaign, 10, 64)
	for start := 0; start < len(leads); start += replyioBatch {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch := leads[start:min(start+replyioBatch, len(leads))]
		var items []any
		var emails []string
		for _, l := range batch {
			if l.FirstName == "" {
				r.Sent++
				r.problem(l.Email, "Reply.io needs a first name")
				continue
			}
			item := fields(map[string]any{
				"email": l.Email, "firstName": l.FirstName, "lastName": l.LastName, "company": l.Company,
				"title": l.Title, "linkedInUrl": l.LinkedIn,
			})
			if c := custom(l, nil); len(c) > 0 {
				names := make([]string, 0, len(c))
				for k := range c {
					names = append(names, k)
				}
				sort.Strings(names)
				var cf []any
				for _, k := range names {
					cf = append(cf, map[string]any{"name": k, "value": c[k]})
				}
				item["customFields"] = cf
			}
			items = append(items, item)
			emails = append(emails, l.Email)
		}
		if len(items) > 0 {
			res, err := fetch(ctx, pc, core.Request{
				Method: "POST", URL: ReplyioURL + "/contacts/import", Header: replyioAuth(key),
				Body: map[string]any{"items": items, "options": map[string]any{"sequenceId": seq, "skipExisting": true}},
			})
			if err != nil {
				return err
			}
			var out struct {
				Items []struct {
					Status     string  `json:"status"`
					Error      *string `json:"error"`
					Enrollment *struct {
						Status string  `json:"status"`
						Reason *string `json:"reason"`
					} `json:"enrollment"`
				} `json:"items"`
			}
			if err := res.Decode(&out); err != nil || len(out.Items) != len(items) {
				return errors.New("unexpected answer importing contacts")
			}
			for i, it := range out.Items {
				r.Sent++
				reason := ""
				if it.Enrollment != nil && it.Enrollment.Reason != nil {
					reason = *it.Enrollment.Reason
				}
				switch {
				case it.Status == "failed":
					msg := "the contact was refused"
					if it.Error != nil && *it.Error != "" {
						msg = *it.Error
					}
					r.problem(emails[i], "Reply.io: "+msg)
				case it.Enrollment != nil && it.Enrollment.Status == "enrolled":
					r.Added++
				case it.Status == "skipped" || reason == "contactAlreadyInSequence":
					r.Already++
				default:
					words := replyioReasons[reason]
					if words == "" {
						words = "no reason given"
					}
					r.problem(emails[i], "Reply.io: not added to the sequence: "+words)
				}
			}
		}
		onProgress(r.Sent)
	}
	return nil
}
