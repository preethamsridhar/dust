package sending

// Meta (Facebook and Instagram) ads: add a table's people to a customer-list Custom Audience, with
// a system-user access token from Business Settings. Dust lists the customer-list audiences of
// every ad account the token reaches, so there is no ad account to configure. People are matched by
// email, sent as SHA-256 hashes with their first and last names, never in the clear; batches of a
// push share one upload session and the last is marked. Meta says which rows it couldn't use only
// as a rough count, and an audience takes up to 24 hours to update.
//
// The request shapes follow Meta's Custom Audiences guide and the CustomAudience users reference.
// Unconfirmed by those pages: the name and subtype fields when listing audiences, /me/adaccounts,
// and a JSON request body standing in for the form fields (payload and session go as JSON text,
// as the form would carry them).

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// MetaURL is Meta's Graph API, pinned to a version; replaced by tests and the e2e stand-in.
var MetaURL = "https://graph.facebook.com/v25.0"

// metaBatch is how many people go in one upload: Meta takes up to 10,000.
var metaBatch = 10000

const metaPages = 50

func metaAuth(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func metaHash(s string) string {
	if s == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// metaEmail is an email as Meta hashes it: trimmed and lower case.
func metaEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// metaName is a first or last name as Meta hashes it: lower case, without punctuation or spaces.
func metaName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// metaError turns Meta's error answer into words.
func metaError(res core.JSONResponse) error {
	var out struct {
		Error struct {
			Message string `json:"message"`
			Code    int    `json:"code"`
			Subcode int    `json:"error_subcode"`
			UserMsg string `json:"error_user_msg"`
		} `json:"error"`
	}
	_ = json.Unmarshal(res.Raw, &out)
	e := out.Error
	switch {
	case e.Subcode == 1870090:
		return &core.ProviderError{Message: "accept Meta's Custom Audience terms for this ad account first, in Ads Manager under Audiences", Status: res.Status}
	case e.Code == 190:
		return &core.ProviderError{Message: "the access token was turned away: " + e.Message, Status: res.Status}
	case e.Subcode == 1870050:
		return &core.ProviderError{Message: "the token can't use this ad account: link it to your Meta Business account", Status: res.Status}
	case e.UserMsg != "":
		return &core.ProviderError{Message: e.UserMsg, Status: res.Status}
	case e.Message != "":
		return &core.ProviderError{Message: e.Message, Status: res.Status, Retryable: e.Code == 80003 || e.Code == 17 || e.Code == 4}
	}
	return &core.ProviderError{Message: fmt.Sprintf("HTTP %d", res.Status), Status: res.Status}
}

// metaGet reads every page of a Graph list.
func metaGet(ctx context.Context, pc *core.ProviderContext, token, path string, q url.Values, each func(item map[string]any)) error {
	after := ""
	for range metaPages {
		if after != "" {
			q.Set("after", after)
		}
		res, err := fetch(ctx, pc, core.Request{URL: MetaURL + path + "?" + q.Encode(), Header: metaAuth(token)}, 400, 401, 403, 404)
		if err != nil {
			return err
		}
		if res.Status >= 400 {
			return metaError(res)
		}
		var out struct {
			Data   []map[string]any `json:"data"`
			Paging struct {
				Cursors struct {
					After string `json:"after"`
				} `json:"cursors"`
				Next string `json:"next"`
			} `json:"paging"`
		}
		if err := res.Decode(&out); err != nil {
			return errors.New("unexpected answer listing " + path)
		}
		for _, it := range out.Data {
			each(it)
		}
		if out.Paging.Next == "" || out.Paging.Cursors.After == "" {
			return nil
		}
		after = out.Paging.Cursors.After
	}
	return nil
}

func metaCampaigns(ctx context.Context, pc *core.ProviderContext, token string) ([]Campaign, error) {
	type account struct{ id, name string }
	var accounts []account
	err := metaGet(ctx, pc, token, "/me/adaccounts", url.Values{"fields": {"id,name"}, "limit": {"100"}}, func(it map[string]any) {
		id, _ := it["id"].(string)
		name, _ := it["name"].(string)
		accounts = append(accounts, account{id, name})
	})
	if err != nil {
		return nil, err
	}
	var out []Campaign
	for _, a := range accounts {
		if !strings.HasPrefix(a.id, "act_") || !plainID.MatchString(a.id) {
			continue
		}
		err := metaGet(ctx, pc, token, "/"+a.id+"/customaudiences", url.Values{"fields": {"id,name,subtype"}, "limit": {"100"}}, func(it map[string]any) {
			// Only customer lists take uploads: lookalikes and website audiences don't.
			if sub, _ := it["subtype"].(string); sub != "CUSTOM" {
				return
			}
			name, _ := it["name"].(string)
			out = append(out, Campaign{ID: idText(it["id"]), Name: fmt.Sprintf("%s (%s)", name, a.name), Status: ""})
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// metaPush uploads the people to the audience in one session, batch by batch.
func metaPush(ctx context.Context, pc *core.ProviderContext, token, audience string, leads []Lead, r *Result, onProgress func(int)) error {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	session := int64(binary.BigEndian.Uint64(raw[:]) >> 1)
	seq := 0
	for start := 0; start < len(leads); start += metaBatch {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch := leads[start:min(start+metaBatch, len(leads))]
		seq++
		rows := make([][]string, len(batch))
		for i, l := range batch {
			rows[i] = []string{metaHash(metaEmail(l.Email)), metaHash(metaName(l.FirstName)), metaHash(metaName(l.LastName))}
		}
		payload, _ := json.Marshal(map[string]any{"schema": []string{"EMAIL", "FN", "LN"}, "data": rows})
		sess, _ := json.Marshal(map[string]any{"session_id": session, "batch_seq": seq, "last_batch_flag": start+len(batch) >= len(leads), "estimated_num_total": len(leads)})
		res, err := fetch(ctx, pc, core.Request{Method: "POST", URL: MetaURL + "/" + audience + "/users", Header: metaAuth(token),
			Body: map[string]string{"payload": string(payload), "session": string(sess)}}, 400, 401, 403, 404)
		if err != nil {
			return err
		}
		if res.Status >= 400 {
			return metaError(res)
		}
		var out struct {
			Received int `json:"num_received"`
			Invalid  int `json:"num_invalid_entries"`
		}
		if err := res.Decode(&out); err != nil {
			return errors.New("unexpected answer adding people")
		}
		invalid := min(max(out.Invalid, 0), len(batch))
		r.Sent += len(batch)
		r.Added += len(batch) - invalid
		if invalid > 0 {
			r.Refused += invalid
			if len(r.Problems) < maxProblems {
				r.Problems = append(r.Problems, Problem{Email: fmt.Sprintf("leads %d–%d", start+1, start+len(batch)), Reason: fmt.Sprintf("Meta couldn't use %d: no email it could match", invalid)})
			}
		}
		if onProgress != nil {
			onProgress(start + len(batch))
		}
	}
	return nil
}
