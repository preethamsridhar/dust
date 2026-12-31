// Package sending adds leads to campaigns in cold-email sending tools (Smartlead, Instantly,
// Lemlist, Reply.io, Mailshake and more) with the user's own API key. Leads are matched by email: a lead already in the
// campaign, or in another of the user's campaigns, is left alone and counted, never sent twice.
package sending

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// Lead is one person to add. Email is the key every tool matches on.
type Lead struct {
	Email     string
	FirstName string
	LastName  string
	Company   string
	Title     string
	Website   string
	LinkedIn  string
	// Custom are extra values the campaign's templates can use, by variable name.
	Custom map[string]string
}

// Campaign is a campaign leads can be added to. Status is lower case.
type Campaign struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// Problem is a lead the tool refused, and why.
type Problem struct {
	Email  string `json:"email"`
	Reason string `json:"reason"`
}

// Result counts what a push did. Sent = Added + Already + Refused.
type Result struct {
	Sent int `json:"sent"`
	// Added are new in the campaign.
	Added int `json:"added"`
	// Already were in this campaign or another one, and were left alone.
	Already int `json:"already"`
	// Refused were turned away: an invalid email, the block or unsubscribe list.
	Refused  int       `json:"refused"`
	Problems []Problem `json:"problems"`
}

// Info describes a tool for the UI.
type Info struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	KeyEnv    string `json:"keyEnv"`
	SignupURL string `json:"signupUrl"`
	// OAuth tools are connected from Settings (an app you register), not given a key.
	OAuth bool `json:"oauth,omitempty"`
}

// Tools are the sending tools, in the order the UI lists them.
var Tools = []Info{
	{ID: "smartlead", Name: "Smartlead", KeyEnv: "SMARTLEAD_API_KEY", SignupURL: "https://app.smartlead.ai/app/settings/profile"},
	{ID: "instantly", Name: "Instantly", KeyEnv: "INSTANTLY_API_KEY", SignupURL: "https://app.instantly.ai/app/settings/integrations"},
	{ID: "lemlist", Name: "Lemlist", KeyEnv: "LEMLIST_API_KEY", SignupURL: "https://app.lemlist.com/settings/integrations"},
	{ID: "replyio", Name: "Reply.io", KeyEnv: "REPLYIO_API_KEY", SignupURL: "https://docs.reply.io/"},
	{ID: "mailshake", Name: "Mailshake", KeyEnv: "MAILSHAKE_API_KEY", SignupURL: "https://app.mailshake.com/app/settings/extensions/api"},
	{ID: "heyreach", Name: "HeyReach", KeyEnv: "HEYREACH_API_KEY", SignupURL: "https://docs.heyreach.io/"},
	{ID: "apollo", Name: "Apollo", KeyEnv: "APOLLO_API_KEY", SignupURL: "https://docs.apollo.io/"},
	{ID: "outreach", Name: "Outreach", SignupURL: "https://developers.outreach.io/", OAuth: true},
	{ID: "salesloft", Name: "Salesloft", KeyEnv: "SALESLOFT_API_KEY", SignupURL: "https://accounts.salesloft.com/oauth/applications"},
	{ID: "meta", Name: "Meta", KeyEnv: "META_ACCESS_TOKEN", SignupURL: "https://business.facebook.com/settings/system-users"},
	{ID: "linkedinads", Name: "LinkedIn Ads", KeyEnv: "LINKEDIN_ADS_TOKEN", SignupURL: "https://learn.microsoft.com/en-us/linkedin/marketing/matched-audiences/matched-audiences"},
	{ID: "googleads", Name: "Google Ads", KeyEnv: "GOOGLE_ADS_ACCOUNT_ID", SignupURL: "https://developers.google.com/data-manager/api/devguides/audiences/google-ads/customer-match"},
}

const (
	maxProblems = 200
	attempts    = 3
	// lemlistGap keeps one key under Lemlist's 20 requests per 2 seconds.
	lemlistGap = 110 * time.Millisecond
)

// Hosts, replaced by tests and the e2e stand-in.
var (
	SmartleadURL = "https://server.smartlead.ai/api/v1"
	InstantlyURL = "https://api.instantly.ai/api/v2"
	LemlistURL   = "https://api.lemlist.com/api"
)

// InputError is a request that can't be sent as it is (no campaign, an unknown tool).
type InputError struct{ msg string }

func (e *InputError) Error() string { return e.msg }

func inputErr(f string, a ...any) error { return &InputError{fmt.Sprintf(f, a...)} }

// Sender is what a push of tool is sent from, for the tools that need one (an id from Mailboxes):
// a mailbox in Outreach and Apollo, a LinkedIn account in HeyReach. "" for the rest.
func Sender(tool string) string {
	switch tool {
	case "outreach", "apollo":
		return "mailbox"
	case "heyreach":
		return "LinkedIn account"
	}
	return ""
}

// IsAds says whether a tool is an ad platform's audience (people to advertise to), not a campaign.
func IsAds(id string) bool { return id == "meta" || id == "linkedinads" || id == "googleads" }

// KeyField is the lead field a tool matches leads by: HeyReach works on LinkedIn, the rest by email.
func KeyField(id string) string {
	if id == "heyreach" {
		return "linkedin"
	}
	return "email"
}

// CampaignWord is what the tool calls a campaign: Outreach and Reply.io run sequences.
func CampaignWord(id string) string {
	if IsAds(id) {
		return "audience"
	}
	if id == "outreach" || id == "replyio" || id == "apollo" {
		return "sequence"
	}
	if id == "salesloft" {
		return "cadence"
	}
	return "campaign"
}

// Name is the tool's display name, or the id if unknown.
func Name(id string) string {
	for _, t := range Tools {
		if t.ID == id {
			return t.Name
		}
	}
	return id
}

func known(id string) error {
	for _, t := range Tools {
		if t.ID == id {
			return nil
		}
	}
	return inputErr("unknown sending tool %s (smartlead, instantly, lemlist, replyio, mailshake, heyreach, apollo, outreach, salesloft, meta, linkedinads or googleads)", id)
}

var (
	numericID = regexp.MustCompile(`^[0-9]{1,20}$`)
	plainID   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)
)

// Campaigns lists the account's campaigns.
func Campaigns(ctx context.Context, pc *core.ProviderContext, tool, key string) ([]Campaign, error) {
	if err := known(tool); err != nil {
		return nil, err
	}
	var (
		out []Campaign
		err error
	)
	switch tool {
	case "smartlead":
		out, err = smartleadCampaigns(ctx, pc, key)
	case "instantly":
		out, err = instantlyCampaigns(ctx, pc, key)
	case "outreach":
		out, err = outreachCampaigns(ctx, pc, key)
	case "replyio":
		out, err = replyioCampaigns(ctx, pc, key)
	case "mailshake":
		out, err = mailshakeCampaigns(ctx, pc, key)
	case "heyreach":
		out, err = heyreachCampaigns(ctx, pc, key)
	case "apollo":
		out, err = apolloCampaigns(ctx, pc, key)
	case "salesloft":
		out, err = salesloftCampaigns(ctx, pc, key)
	case "meta":
		out, err = metaCampaigns(ctx, pc, key)
	case "linkedinads":
		out, err = linkedinCampaigns(ctx, pc, key)
	case "googleads":
		out, err = googleadsCampaigns(ctx, pc, key)
	default:
		out, err = lemlistCampaigns(ctx, pc, key)
	}
	if err != nil {
		return nil, wrap(tool, err)
	}
	if out == nil {
		out = []Campaign{}
	}
	return out, nil
}

// CheckCampaign says whether campaign can be a campaign id of tool, before anything is sent.
func CheckCampaign(tool, campaign string) error {
	if err := known(tool); err != nil {
		return err
	}
	id := plainID
	if tool == "googleads" {
		id = gadsCampaign
	}
	if tool == "smartlead" || tool == "outreach" || tool == "replyio" || tool == "mailshake" || tool == "heyreach" || tool == "meta" || tool == "linkedinads" || tool == "salesloft" {
		id = numericID
	}
	if !id.MatchString(campaign) {
		return inputErr("pick a campaign")
	}
	return nil
}

// Push adds leads to a campaign. onProgress gets the number of leads sent so far. If the tool
// fails part way, or ctx ends, the counts so far come back with the error.
func Push(ctx context.Context, pc *core.ProviderContext, tool, key, campaign string, leads []Lead, onProgress func(done int)) (Result, error) {
	return PushFrom(ctx, pc, tool, key, campaign, "", leads, onProgress)
}

// CheckFrom says whether from can be the sender a push of tool goes out from: Outreach needs a
// mailbox and HeyReach a LinkedIn account (an id from Mailboxes); the other tools send from the
// campaign's own settings.
func CheckFrom(tool, from string) error {
	if tool == "heyreach" && !numericID.MatchString(from) {
		return inputErr("pick a LinkedIn account to send from")
	}
	if tool == "apollo" && !plainID.MatchString(from) {
		return inputErr("pick a mailbox to send from")
	}
	if tool == "outreach" && !numericID.MatchString(from) {
		return inputErr("pick a mailbox to send from")
	}
	return nil
}

// CheckCustom refuses a template variable the tool can't fill: Outreach fills only its own
// custom fields, custom1 to custom150.
func CheckCustom(tool, name string) error {
	if IsAds(tool) {
		return inputErr("an ad audience only matches people, so nothing fills %s: remove the variable", name)
	}
	if tool == "apollo" {
		return inputErr("Apollo sequences read Apollo's own contact fields, so Dust can't fill %s: remove the variable", name)
	}
	if tool == "outreach" && !outreachCustom.MatchString(name) {
		return inputErr("Outreach fills its own custom fields: name the variable custom1 to custom150, not %s", name)
	}
	return nil
}

// PushFrom is Push with the mailbox the leads are sent from, for tools that need one (Outreach).
func PushFrom(ctx context.Context, pc *core.ProviderContext, tool, key, campaign, from string, leads []Lead, onProgress func(done int)) (Result, error) {
	res := Result{Problems: []Problem{}}
	if err := CheckCampaign(tool, campaign); err != nil {
		return res, err
	}
	if err := CheckFrom(tool, from); err != nil {
		return res, err
	}
	var err error
	switch tool {
	case "outreach":
		err = outreachPush(ctx, pc, key, campaign, from, leads, &res, onProgress)
	case "smartlead":
		err = smartleadPush(ctx, pc, key, campaign, leads, &res, onProgress)
	case "instantly":
		err = instantlyPush(ctx, pc, key, campaign, leads, &res, onProgress)
	case "replyio":
		err = replyioPush(ctx, pc, key, campaign, leads, &res, onProgress)
	case "mailshake":
		err = mailshakePush(ctx, pc, key, campaign, leads, &res, onProgress)
	case "heyreach":
		err = heyreachPush(ctx, pc, key, campaign, from, leads, &res, onProgress)
	case "apollo":
		err = apolloPush(ctx, pc, key, campaign, from, leads, &res, onProgress)
	case "salesloft":
		err = salesloftPush(ctx, pc, key, campaign, leads, &res, onProgress)
	case "meta":
		err = metaPush(ctx, pc, key, campaign, leads, &res, onProgress)
	case "linkedinads":
		err = linkedinPush(ctx, pc, key, campaign, leads, &res, onProgress)
	case "googleads":
		err = googleadsPush(ctx, pc, key, campaign, leads, &res, onProgress)
	default:
		err = lemlistPush(ctx, pc, key, campaign, leads, &res, onProgress)
	}
	if err != nil {
		return res, wrap(tool, err)
	}
	return res, nil
}

func wrap(tool string, err error) error {
	var pe *core.ProviderError
	if errors.As(err, &pe) {
		return &core.ProviderError{Message: Name(tool) + ": " + pe.Message, Status: pe.Status, Retryable: pe.Retryable}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("%s: %w", Name(tool), err)
}

// refusedBatch records count leads of the batch starting at lead from (0-based) as refused,
// with the tool's reasons: Smartlead and Instantly give counts, not which leads.
func (r *Result) refusedBatch(tool string, from, size, count int, reasons ...any) {
	if count <= 0 {
		return
	}
	r.Refused += count
	var parts []string
	for i := 0; i+1 < len(reasons); i += 2 {
		n, what := reasons[i].(int), reasons[i+1].(string)
		if n <= 0 {
			continue
		}
		if n != 1 && strings.HasSuffix(what, "email") {
			what += "s"
		}
		parts = append(parts, fmt.Sprintf("%d %s", n, what))
	}
	reason := fmt.Sprintf("%s refused %d", Name(tool), count)
	if len(parts) > 0 {
		reason += ": " + strings.Join(parts, ", ")
	}
	if len(r.Problems) < maxProblems {
		r.Problems = append(r.Problems, Problem{Email: fmt.Sprintf("leads %d–%d", from+1, from+size), Reason: reason})
	}
}

func (r *Result) problem(email, reason string) {
	r.Refused++
	if len(r.Problems) < maxProblems {
		r.Problems = append(r.Problems, Problem{Email: email, Reason: reason})
	}
}

// fetch retries rate limits and server errors, waiting what the tool asks for. A POST that adds
// leads is retried only after a rate limit: after a timeout or a server error it may have been
// stored, and sending it again would count those leads as already there.
func fetch(ctx context.Context, pc *core.ProviderContext, r core.Request, accept ...int) (core.JSONResponse, error) {
	for try := 1; ; try++ {
		if err := ctx.Err(); err != nil {
			return core.JSONResponse{}, err
		}
		res, err := core.GetJSON(ctx, pc, r, accept...)
		var pe *core.ProviderError
		if err == nil || try == attempts || !errors.As(err, &pe) || !pe.Retryable || ctx.Err() != nil || (r.Method == "POST" && pe.Status != 429) {
			return res, err
		}
		wait := pe.RetryAfter
		if wait <= 0 {
			wait = time.Duration(try) * time.Second
		}
		if err := pause(ctx, pc, min(wait, 30*time.Second)); err != nil {
			return res, err
		}
	}
}

// fields drops empty values.
func fields(m map[string]any) map[string]any {
	for k, v := range m {
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			delete(m, k)
		}
		if c, ok := v.(map[string]any); ok && len(c) == 0 {
			delete(m, k)
		}
	}
	return m
}

func custom(l Lead, extra map[string]string) map[string]any {
	out := map[string]any{}
	for k, v := range extra {
		if v != "" {
			out[k] = v
		}
	}
	for k, v := range l.Custom {
		if v != "" {
			out[k] = v
		}
	}
	return out
}

func status(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// pause waits d, or until ctx ends.
func pause(ctx context.Context, pc *core.ProviderContext, d time.Duration) error {
	core.Pause(ctx, pc, d)
	return ctx.Err()
}

// --- Smartlead ---

const smartleadBatch = 100

func smartleadCampaigns(ctx context.Context, pc *core.ProviderContext, key string) ([]Campaign, error) {
	res, err := fetch(ctx, pc, core.Request{URL: SmartleadURL + "/campaigns?api_key=" + url.QueryEscape(key)})
	if err != nil {
		return nil, err
	}
	var list []struct {
		ID     any    `json:"id"`
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	if err := res.Decode(&list); err != nil {
		return nil, errors.New("unexpected answer listing campaigns")
	}
	var out []Campaign
	for _, c := range list {
		out = append(out, Campaign{ID: idText(c.ID), Name: c.Name, Status: status(c.Status)})
	}
	return out, nil
}

func idText(v any) string {
	switch x := v.(type) {
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case string:
		return x
	}
	return ""
}

func smartleadPush(ctx context.Context, pc *core.ProviderContext, key, campaign string, leads []Lead, r *Result, onProgress func(int)) error {
	for start := 0; start < len(leads); start += smartleadBatch {
		batch := leads[start:min(start+smartleadBatch, len(leads))]
		list := make([]map[string]any, len(batch))
		for i, l := range batch {
			list[i] = fields(map[string]any{
				"email": l.Email, "first_name": l.FirstName, "last_name": l.LastName, "company_name": l.Company,
				"website": l.Website, "linkedin_profile": l.LinkedIn,
				"custom_fields": custom(l, map[string]string{"job_title": l.Title}),
			})
		}
		res, err := fetch(ctx, pc, core.Request{
			Method: "POST", URL: SmartleadURL + "/campaigns/" + campaign + "/leads?api_key=" + url.QueryEscape(key),
			Body: map[string]any{"lead_list": list, "settings": map[string]any{
				// None of these are ignored: blocked, unsubscribed and other campaigns' leads are skipped.
				"ignore_global_block_list": false, "ignore_unsubscribe_list": false, "ignore_duplicate_leads_in_other_campaign": false,
			}},
		})
		if err != nil {
			return err
		}
		var c struct {
			Upload       int `json:"upload_count"`
			Invalid      int `json:"invalid_email_count"`
			Unsubscribed int `json:"unsubscribed_leads"`
			Blocked      int `json:"block_list_count"`
		}
		if err := res.Decode(&c); err != nil {
			return errors.New("unexpected answer adding leads")
		}
		added := min(c.Upload, len(batch))
		refused := min(c.Invalid+c.Unsubscribed+c.Blocked, len(batch)-added)
		r.refusedBatch("smartlead", r.Sent, len(batch), refused, c.Invalid, "invalid email", c.Unsubscribed, "unsubscribed", c.Blocked, "on the block list")
		r.Sent += len(batch)
		r.Added += added
		r.Already += len(batch) - added - refused
		onProgress(r.Sent)
	}
	return nil
}

// --- Instantly ---

const instantlyBatch = 500

func instantlyAuth(key string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + key}
}

func instantlyCampaigns(ctx context.Context, pc *core.ProviderContext, key string) ([]Campaign, error) {
	var out []Campaign
	after := ""
	for page := 0; page < 50; page++ {
		u := InstantlyURL + "/campaigns?limit=100"
		if after != "" {
			u += "&starting_after=" + url.QueryEscape(after)
		}
		res, err := fetch(ctx, pc, core.Request{URL: u, Header: instantlyAuth(key)})
		if err != nil {
			return nil, err
		}
		var p struct {
			Items []struct {
				ID     string `json:"id"`
				Name   string `json:"name"`
				Status int    `json:"status"`
			} `json:"items"`
			Next *string `json:"next_starting_after"`
		}
		if err := res.Decode(&p); err != nil {
			return nil, errors.New("unexpected answer listing campaigns")
		}
		for _, c := range p.Items {
			out = append(out, Campaign{ID: c.ID, Name: c.Name, Status: instantlyStatus(c.Status)})
		}
		if p.Next == nil || *p.Next == "" || len(p.Items) == 0 {
			break
		}
		after = *p.Next
	}
	return out, nil
}

func instantlyStatus(s int) string {
	switch s {
	case 0:
		return "draft"
	case 1, 4:
		return "active"
	case 2:
		return "paused"
	case 3:
		return "completed"
	}
	return "paused"
}

func instantlyPush(ctx context.Context, pc *core.ProviderContext, key, campaign string, leads []Lead, r *Result, onProgress func(int)) error {
	for start := 0; start < len(leads); start += instantlyBatch {
		batch := leads[start:min(start+instantlyBatch, len(leads))]
		list := make([]map[string]any, len(batch))
		for i, l := range batch {
			list[i] = fields(map[string]any{
				"email": l.Email, "first_name": l.FirstName, "last_name": l.LastName, "company_name": l.Company,
				"job_title": l.Title, "website": l.Website,
				"custom_variables": custom(l, map[string]string{"linkedin_url": l.LinkedIn}),
			})
		}
		res, err := fetch(ctx, pc, core.Request{
			Method: "POST", URL: InstantlyURL + "/leads/add", Header: instantlyAuth(key),
			// skip_if_in_campaign: a lead already in any campaign is left alone.
			Body: map[string]any{"campaign_id": campaign, "skip_if_in_campaign": true, "leads": list},
		})
		if err != nil {
			return err
		}
		var c struct {
			Uploaded   int `json:"leads_uploaded"`
			Blocked    int `json:"in_blocklist"`
			Invalid    int `json:"invalid_email_count"`
			Incomplete int `json:"incomplete_count"`
		}
		if err := res.Decode(&c); err != nil {
			return errors.New("unexpected answer adding leads")
		}
		added := min(c.Uploaded, len(batch))
		refused := min(c.Blocked+c.Invalid+c.Incomplete, len(batch)-added)
		r.refusedBatch("instantly", r.Sent, len(batch), refused, c.Blocked, "on the block list", c.Invalid, "invalid email", c.Incomplete, "incomplete")
		r.Sent += len(batch)
		r.Added += added
		r.Already += len(batch) - added - refused
		onProgress(r.Sent)
	}
	return nil
}

// --- Lemlist ---

func lemlistAuth(key string) map[string]string {
	return map[string]string{"Authorization": "Basic " + basic(":"+key)}
}

func lemlistCampaigns(ctx context.Context, pc *core.ProviderContext, key string) ([]Campaign, error) {
	var out []Campaign
	for offset := 0; offset < 5000; offset += 100 {
		res, err := fetch(ctx, pc, core.Request{URL: fmt.Sprintf("%s/campaigns?limit=100&offset=%d", LemlistURL, offset), Header: lemlistAuth(key)})
		if err != nil {
			return nil, err
		}
		var list []struct {
			ID     string `json:"_id"`
			Name   string `json:"name"`
			Status string `json:"status"`
		}
		if err := res.Decode(&list); err != nil {
			return nil, errors.New("unexpected answer listing campaigns")
		}
		for _, c := range list {
			out = append(out, Campaign{ID: c.ID, Name: c.Name, Status: status(c.Status)})
		}
		if len(list) < 100 {
			break
		}
	}
	return out, nil
}

func lemlistPush(ctx context.Context, pc *core.ProviderContext, key, campaign string, leads []Lead, r *Result, onProgress func(int)) error {
	for i, l := range leads {
		if i > 0 {
			if err := pause(ctx, pc, lemlistGap); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		body := custom(l, nil)
		for k, v := range fields(map[string]any{
			"email": l.Email, "firstName": l.FirstName, "lastName": l.LastName, "companyName": l.Company,
			"jobTitle": l.Title, "companyDomain": core.ExtractDomain(l.Website), "linkedinUrl": l.LinkedIn,
		}) {
			body[k] = v
		}
		res, err := fetch(ctx, pc, core.Request{
			Method: "POST", URL: LemlistURL + "/campaigns/" + campaign + "/leads/" + url.PathEscape(l.Email) + "?deduplicate=true",
			Header: lemlistAuth(key), Body: body,
		}, 400, 409, 422)
		if err != nil {
			return err
		}
		r.Sent++
		switch msg := lemlistMessage(res); {
		case res.Status < 300:
			r.Added++
		// A duplicate is a 409, or a 400 saying so (LEAD_ALREADY_IN_CAMPAIGN, "already in ...").
		case res.Status == 409 || strings.Contains(strings.ToLower(msg), "already"):
			r.Already++
		default:
			r.problem(l.Email, "Lemlist: "+msg)
		}
		onProgress(r.Sent)
	}
	return nil
}

func lemlistMessage(res core.JSONResponse) string {
	if res.Body != nil {
		for _, k := range []string{"message", "error"} {
			if v := res.Body.Get(k); v != nil && v.Text() != "" {
				return v.Text()
			}
		}
	}
	text := strings.TrimSpace(string(res.Raw))
	if text == "" {
		return fmt.Sprintf("HTTP %d", res.Status)
	}
	if r := []rune(text); len(r) > 200 {
		text = string(r[:200])
	}
	return text
}

func basic(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
