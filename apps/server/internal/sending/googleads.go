package sending

// Google Ads: add a table's people to a Customer Match audience through Google's Data Manager API,
// which replaced the Google Ads API for Customer Match uploads (since April 2026 the Google Ads API
// turns away accounts that weren't already uploading). Dust signs in with its Google service
// account (the one Google Sheets uses), which must be a user of the Google Ads account; the
// account ids are the tool's setting. Emails go as SHA-256 hashes, normalized as Google asks, up
// to 10,000 people to a request. Google doesn't say who it matched, so everyone sent counts as
// added; a request with anything malformed fails whole.
//
// From Google's Data Manager pages. Unconfirmed there: whether a service account (rather than a
// signed-in person) is accepted, and the bare userData member (the guide prefers compositeData
// but says userData is still supported).

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// GoogleAdsURL is Google's Data Manager API; replaced by tests and the e2e stand-in.
var GoogleAdsURL = "https://datamanager.googleapis.com"

// GoogleAdsScope is the OAuth scope Dust's service account asks for to upload audiences.
const GoogleAdsScope = "https://www.googleapis.com/auth/datamanager"

// gadsBatch is how many people go in one request: Google takes up to 10,000.
var gadsBatch = 10000

var gadsCampaign = regexp.MustCompile(`^[0-9]{1,20}/[0-9]{1,20}$`)

// GoogleAdsKey is what the server hands the Google Ads adapter as its key: the setting's account
// ids and a current access token for the service account.
func GoogleAdsKey(accounts, token string) string { return accounts + "\n" + token }

func gadsSplit(key string) ([]string, string) {
	accounts, token, _ := strings.Cut(key, "\n")
	return GoogleAdsAccounts(accounts), token
}

// GoogleAdsAccounts reads the setting: Google Ads account ids, with or without dashes, separated by
// commas. Anything that isn't one is left out.
func GoogleAdsAccounts(s string) []string {
	var out []string
	for _, a := range strings.Split(s, ",") {
		a = strings.ReplaceAll(strings.TrimSpace(a), "-", "")
		if numericID.MatchString(a) {
			out = append(out, a)
		}
	}
	return out
}

// gadsDashed writes an account id the way Google Ads shows it, 123-456-7890.
func gadsDashed(id string) string {
	if len(id) != 10 {
		return id
	}
	return id[:3] + "-" + id[3:6] + "-" + id[6:]
}

// gadsEmail is an email as Google hashes it: lower case with no whitespace, and for Gmail
// addresses no dots or +tag before the @.
func gadsEmail(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
	local, domain, ok := strings.Cut(s, "@")
	if ok && (domain == "gmail.com" || domain == "googlemail.com") {
		local, _, _ = strings.Cut(local, "+")
		s = strings.ReplaceAll(local, ".", "") + "@" + domain
	}
	return s
}

func gadsError(res core.JSONResponse) error {
	var out struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	_ = res.Decode(&out)
	msg := out.Error.Message
	if msg == "" {
		msg = fmt.Sprintf("HTTP %d", res.Status)
	}
	switch res.Status {
	case 401:
		return &core.ProviderError{Message: "Google turned the service account's sign-in away: " + msg, Status: 401}
	case 403:
		return &core.ProviderError{Message: "Google turned the upload away (add the service account as a user of the Google Ads account, and turn on the Data Manager API in its Google Cloud project): " + msg, Status: 403}
	}
	return &core.ProviderError{Message: msg, Status: res.Status}
}

func googleadsCampaigns(ctx context.Context, pc *core.ProviderContext, key string) ([]Campaign, error) {
	accounts, token := gadsSplit(key)
	if len(accounts) == 0 {
		return nil, inputErr("the Google Ads setting needs an account id, like 123-456-7890")
	}
	h := map[string]string{"Authorization": "Bearer " + token}
	var out []Campaign
	for _, a := range accounts {
		q := url.Values{"pageSize": {"1000"}}
		for range liPages {
			res, err := fetch(ctx, pc, core.Request{URL: GoogleAdsURL + "/v1/accountTypes/GOOGLE_ADS/accounts/" + a + "/userLists?" + q.Encode(), Header: h}, 400, 401, 403, 404)
			if err != nil {
				return nil, err
			}
			if res.Status >= 400 {
				return nil, gadsError(res)
			}
			var page struct {
				UserLists []struct {
					ID               string `json:"id"`
					DisplayName      string `json:"displayName"`
					MembershipStatus string `json:"membershipStatus"`
					Ingested         struct {
						UploadKeyTypes []string `json:"uploadKeyTypes"`
					} `json:"ingestedUserListInfo"`
				} `json:"userLists"`
				NextPageToken string `json:"nextPageToken"`
			}
			if err := res.Decode(&page); err != nil {
				return nil, errors.New("unexpected answer listing audiences")
			}
			for _, l := range page.UserLists {
				// Only open customer lists that take emails: website, app and closed lists can't.
				if l.MembershipStatus == "CLOSED" || !containsString(l.Ingested.UploadKeyTypes, "CONTACT_ID") || !numericID.MatchString(l.ID) {
					continue
				}
				out = append(out, Campaign{ID: a + "/" + l.ID, Name: fmt.Sprintf("%s (%s)", l.DisplayName, gadsDashed(a))})
			}
			if page.NextPageToken == "" {
				break
			}
			q.Set("pageToken", page.NextPageToken)
		}
	}
	return out, nil
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func googleadsPush(ctx context.Context, pc *core.ProviderContext, key, campaign string, leads []Lead, r *Result, onProgress func(int)) error {
	_, token := gadsSplit(key)
	account, list, _ := strings.Cut(campaign, "/")
	dest := []map[string]any{{"operatingAccount": map[string]string{"accountType": "GOOGLE_ADS", "accountId": account}, "productDestinationId": list}}
	for start := 0; start < len(leads); start += gadsBatch {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch := leads[start:min(start+gadsBatch, len(leads))]
		members := make([]map[string]any, len(batch))
		for i, l := range batch {
			members[i] = map[string]any{"userData": map[string]any{"userIdentifiers": []map[string]string{{"emailAddress": metaHash(gadsEmail(l.Email))}}}}
		}
		body := map[string]any{"destinations": dest, "audienceMembers": members, "encoding": "HEX",
			"termsOfService": map[string]string{"customerMatchTermsOfServiceStatus": "ACCEPTED"}}
		res, err := fetch(ctx, pc, core.Request{Method: "POST", URL: GoogleAdsURL + "/v1/audienceMembers:ingest", Header: map[string]string{"Authorization": "Bearer " + token}, Body: body}, 400, 401, 403, 404)
		if err != nil {
			return err
		}
		if res.Status >= 400 {
			return gadsError(res)
		}
		r.Sent += len(batch)
		r.Added += len(batch)
		if onProgress != nil {
			onProgress(start + len(batch))
		}
	}
	return nil
}
