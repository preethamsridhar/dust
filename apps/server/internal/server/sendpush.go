package server

// Adds a table's rows as leads to a campaign in a sending tool (Smartlead, Instantly, Lemlist, Reply.io),
// in the background, one push per table at a time. Leads are matched by email: each address is
// sent once, rows without a usable email are left out and counted, and the tools themselves skip
// people already in a campaign. Progress goes out as "send" events and the last push is saved.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/sending"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// SendTimeout is the longest one push runs (Lemlist takes one request per lead).
const SendTimeout = 2 * time.Hour

// LeadFields are the lead fields a column can be mapped to, in the order the UI shows them.
var LeadFields = []string{"email", "firstName", "lastName", "company", "title", "website", "linkedin"}

var (
	sendEmail    = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[A-Za-z]{2,}$`)
	customName   = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	maxCustomVar = 50
)

// SendRequest is a push: which campaign, and which column fills each lead field.
type SendRequest struct {
	Tool         string            `json:"tool"`
	Campaign     string            `json:"campaign"`
	CampaignName string            `json:"campaignName"`
	Fields       map[string]string `json:"fields"`
	Custom       map[string]string `json:"custom"`
	// RowIDs: only these rows; nil means all.
	RowIDs []string `json:"rowIds,omitempty"`
	// From is the mailbox id leads are sent from (Outreach).
	From string `json:"from,omitempty"`
}

// SendState is a push's progress and outcome.
type SendState struct {
	ID           string            `json:"id"`
	TableID      string            `json:"tableId"`
	Tool         string            `json:"tool"`
	ToolName     string            `json:"toolName"`
	Campaign     string            `json:"campaign"`
	CampaignName string            `json:"campaignName"`
	From         string            `json:"from,omitempty"`
	Fields       map[string]string `json:"fields"`
	Custom       map[string]string `json:"custom"`
	// Status is running, done or failed.
	Status string `json:"status"`
	// Rows were picked; Leads are the unique, usable emails among them.
	Rows       int               `json:"rows"`
	Leads      int               `json:"leads"`
	NoEmail    int               `json:"noEmail"`
	Duplicates int               `json:"duplicates"`
	Sent       int               `json:"sent"`
	Added      int               `json:"added"`
	Already    int               `json:"already"`
	Refused    int               `json:"refused"`
	Problems   []sending.Problem `json:"problems"`
	Error      string            `json:"error,omitempty"`
	StartedAt  string            `json:"startedAt"`
	FinishedAt string            `json:"finishedAt,omitempty"`
	// Summary says what happened in a sentence or two; filled when the state is sent out.
	Summary string `json:"summary"`
}

func (s SendState) summarized() SendState {
	s.Summary = SendSummary(s)
	return s
}

// SendPusher runs pushes to sending tools.
type SendPusher struct {
	Store    *store.Store
	Settings *Settings
	Bus      *EventBus
	// Runner gives the HTTP client: the real one, a test fake or the stand-in.
	Runner *Runner
	// Now is the clock (tests set it).
	Now func() time.Time
	// OutreachAuthorizeURL replaces Outreach's sign-in page (the stand-in's, for demos and tests).
	OutreachAuthorizeURL string

	outreachOnce sync.Once
	outreach     *OutreachAuth

	mu      sync.Mutex
	running map[string]bool
	// done closes when the table's push ends.
	done map[string]chan struct{}
	wg   sync.WaitGroup
	// base ends every push when the server shuts down (Stop).
	base    context.Context
	stopAll context.CancelFunc
	stopped bool
}

// stopMessage is a push's error when the server shut down part way through it.
const stopMessage = "Stopped: the server shut down part way through. Push again to add the rest; leads already added are skipped."

// progressEvery is how often a running push reports progress.
const progressEvery = 500 * time.Millisecond

func (p *SendPusher) baseContext() context.Context {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.base == nil {
		p.base, p.stopAll = context.WithCancel(context.Background())
	}
	return p.base
}

// Stop ends running pushes, waits for them to record where they stopped, and refuses new ones.
func (p *SendPusher) Stop() {
	p.baseContext()
	p.mu.Lock()
	p.stopped = true
	p.stopAll()
	p.mu.Unlock()
	p.wg.Wait()
}

// WaitTable waits until the table's push ends, or ctx does.
func (p *SendPusher) WaitTable(ctx context.Context, tableID string) {
	p.mu.Lock()
	ch := p.done[tableID]
	p.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case <-ch:
	case <-ctx.Done():
	}
}

// Wait blocks until every push has finished.
func (p *SendPusher) Wait() { p.wg.Wait() }

func (p *SendPusher) providerContext() *core.ProviderContext {
	pc := p.Runner.providerContext()
	pc.Timeout = 60 * time.Second
	return &pc
}

// Outreach is the Outreach connection (OAuth tokens).
func (p *SendPusher) Outreach() *OutreachAuth {
	p.outreachOnce.Do(func() {
		p.outreach = &OutreachAuth{Store: p.Store, Settings: p.Settings, PC: p.providerContext, AuthorizeURL: p.OutreachAuthorizeURL, Now: func() time.Time {
			if p.Now != nil {
				return p.Now()
			}
			return time.Now()
		}}
	})
	return p.outreach
}

// key is the tool's API key, or for Outreach a current access token.
func (p *SendPusher) key(ctx context.Context, tool string) (string, error) {
	if err := sendingKnown(tool); err != nil {
		return "", err
	}
	if tool == "outreach" {
		return p.Outreach().Token(ctx)
	}
	k := p.Settings.SendingKey(tool)
	if tool == "googleads" && k != "" {
		token, err := p.Settings.GoogleAdsToken(ctx)
		if err != nil {
			return "", err
		}
		return sending.GoogleAdsKey(k, token), nil
	}
	if k == "" {
		if tool == "googleads" {
			return "", httpErr(400, "Add your Google Ads account id in Settings first, like 123-456-7890.")
		}
		if sending.IsAds(tool) {
			return "", httpErr(400, "Add a %s access token in Settings first.", sending.Name(tool))
		}
		name := sending.Name(tool)
		article := "a"
		if strings.ContainsRune("AEIOU", rune(name[0])) {
			article = "an"
		}
		return "", httpErr(400, "Add %s %s API key in Settings first.", article, name)
	}
	return k, nil
}

func sendingKnown(tool string) error {
	for _, t := range sending.Tools {
		if t.ID == tool {
			return nil
		}
	}
	return httpErr(400, "unknown sending tool %s (smartlead, instantly, lemlist, replyio, mailshake, heyreach, apollo, outreach, salesloft, meta, linkedinads or googleads)", tool)
}

// Campaigns lists a tool's campaigns.
func (p *SendPusher) Campaigns(ctx context.Context, tool string) ([]sending.Campaign, error) {
	key, err := p.key(ctx, tool)
	if err != nil {
		return nil, err
	}
	cs, err := sending.Campaigns(ctx, p.providerContext(), tool, key)
	if tool == "googleads" {
		p.Settings.forgetGoogleAdsToken(err)
	}
	if err != nil {
		return nil, httpErr(502, "%s", err.Error())
	}
	return cs, nil
}

// Mailboxes lists the mailboxes a tool can send from (Outreach; none for the others).
func (p *SendPusher) Mailboxes(ctx context.Context, tool string) ([]sending.Mailbox, error) {
	key, err := p.key(ctx, tool)
	if err != nil {
		return nil, err
	}
	ms, err := sending.Mailboxes(ctx, p.providerContext(), tool, key)
	if err != nil {
		return nil, httpErr(502, "%s", err.Error())
	}
	return ms, nil
}

func stateKey(tableID string) string { return "send:" + tableID }

// Last is the table's last push, or nil. A push saved as running that this server isn't running
// was cut off by a restart.
func (p *SendPusher) Last(tableID string) *SendState {
	raw := p.Store.GetSetting(stateKey(tableID))
	var s SendState
	if raw == "" || json.Unmarshal([]byte(raw), &s) != nil {
		return nil
	}
	p.mu.Lock()
	running := p.running[tableID]
	p.mu.Unlock()
	if s.Status == "running" && !running {
		s.Status, s.Error = "failed", "Cut off by a server restart; the tool kept what it had received."
	}
	s = s.summarized()
	return &s
}

// Start checks a push and runs it in the background.
func (p *SendPusher) Start(tableID string, req SendRequest) (SendState, error) {
	p.mu.Lock()
	if p.running == nil {
		p.running = map[string]bool{}
	}
	if p.stopped {
		p.mu.Unlock()
		return SendState{}, httpErr(503, "The server is shutting down: push again once it's back.")
	}
	if p.running[tableID] {
		p.mu.Unlock()
		return SendState{}, httpErr(409, "A push to a sending tool is already running for this table.")
	}
	p.running[tableID] = true
	// Counted now, under the lock, so Stop waits for it however soon it comes.
	p.wg.Add(1)
	if p.done == nil {
		p.done = map[string]chan struct{}{}
	}
	p.done[tableID] = make(chan struct{})
	p.mu.Unlock()
	state, leads, err := p.prepare(tableID, req)
	if err != nil {
		p.release(tableID)
		p.wg.Done()
		return SendState{}, err
	}
	p.run(state, leads)
	return state.summarized(), nil
}

func (p *SendPusher) release(tableID string) {
	p.mu.Lock()
	delete(p.running, tableID)
	if ch := p.done[tableID]; ch != nil {
		close(ch)
		delete(p.done, tableID)
	}
	p.mu.Unlock()
}

func (p *SendPusher) prepare(tableID string, req SendRequest) (SendState, []sending.Lead, error) {
	var none SendState
	if _, err := p.key(context.Background(), req.Tool); err != nil {
		return none, nil, err
	}
	req.Campaign = strings.TrimSpace(req.Campaign)
	if req.Campaign == "" || len(req.Campaign) > 100 || sending.CheckCampaign(req.Tool, req.Campaign) != nil {
		return none, nil, httpErr(400, "pick a campaign")
	}
	req.From = strings.TrimSpace(req.From)
	if err := sending.CheckFrom(req.Tool, req.From); err != nil {
		return none, nil, httpErr(400, "%s", err.Error())
	}
	if sending.Sender(req.Tool) == "" {
		req.From = ""
	}
	columns, err := p.Store.ListColumns(tableID)
	if err != nil {
		return none, nil, err
	}
	byID := map[string]bool{}
	for _, c := range columns {
		byID[c.ID] = true
	}
	fields := map[string]string{}
	for f, col := range req.Fields {
		if col == "" {
			continue
		}
		if !slices.Contains(LeadFields, f) {
			return none, nil, httpErr(400, "Unknown lead field: %s", f)
		}
		if !byID[col] {
			return none, nil, httpErr(400, "Unknown column: %s", col)
		}
		fields[f] = col
	}
	keyField := sending.KeyField(req.Tool)
	if fields[keyField] == "" {
		label := "Email"
		if keyField == "linkedin" {
			label = "LinkedIn URL"
		}
		return none, nil, httpErr(400, "Map a column to %s: %s matches leads by it.", label, sending.Name(req.Tool))
	}
	if req.Tool == "replyio" && fields["firstName"] == "" {
		return none, nil, httpErr(400, "Map a column to First name: Reply.io needs one for every lead.")
	}
	custom := map[string]string{}
	for name, col := range req.Custom {
		if col == "" {
			continue
		}
		if !customName.MatchString(name) {
			return none, nil, httpErr(400, "Custom variable names are letters, digits and underscores: %s", name)
		}
		if err := sending.CheckCustom(req.Tool, name); err != nil {
			return none, nil, httpErr(400, "%s", err.Error())
		}
		if !byID[col] {
			return none, nil, httpErr(400, "Unknown column: %s", col)
		}
		custom[name] = col
	}
	if len(custom) > maxCustomVar {
		return none, nil, httpErr(400, "Too many custom variables (max %d).", maxCustomVar)
	}
	rows, err := p.Store.ListRows(tableID)
	if err != nil {
		return none, nil, err
	}
	if req.RowIDs != nil {
		want := make(map[string]bool, len(req.RowIDs))
		for _, id := range req.RowIDs {
			want[id] = true
		}
		picked := rows[:0:0]
		for _, r := range rows {
			if want[r.ID] {
				picked = append(picked, r)
			}
		}
		rows = picked
	}
	state := SendState{ID: store.NewID("send"), TableID: tableID, Tool: req.Tool, ToolName: sending.Name(req.Tool), Campaign: req.Campaign, From: req.From,
		CampaignName: strings.TrimSpace(req.CampaignName), Fields: fields, Custom: custom, Status: "running", Rows: len(rows),
		Problems: []sending.Problem{}, StartedAt: store.NowISO()}
	seen := map[string]bool{}
	var leads []sending.Lead
	for _, r := range rows {
		get := func(col string) string {
			if col == "" {
				return ""
			}
			c := r.Cells[col]
			return strings.TrimSpace(c.Str())
		}
		email := get(fields["email"])
		linkedin := get(fields["linkedin"])
		// The lead's key: its email, or for HeyReach its LinkedIn profile. A row without one is left out.
		key := strings.ToLower(email)
		if keyField == "linkedin" {
			key = linkedinProfile(linkedin)
			if !sendEmail.MatchString(email) {
				email = ""
			}
		} else if !sendEmail.MatchString(email) {
			key = ""
		}
		if key == "" {
			state.NoEmail++
			continue
		}
		if seen[key] {
			state.Duplicates++
			continue
		}
		seen[key] = true
		l := sending.Lead{Email: email, FirstName: get(fields["firstName"]), LastName: get(fields["lastName"]), Company: get(fields["company"]),
			Title: get(fields["title"]), Website: get(fields["website"]), LinkedIn: linkedin}
		for name, col := range custom {
			if v := get(col); v != "" {
				if l.Custom == nil {
					l.Custom = map[string]string{}
				}
				l.Custom[name] = v
			}
		}
		leads = append(leads, l)
	}
	state.Leads = len(leads)
	if err := p.save(state); err != nil {
		return none, nil, err
	}
	return state, leads, nil
}

func (p *SendPusher) save(s SendState) error {
	raw, _ := json.Marshal(s)
	return p.Store.SetSetting(stateKey(s.TableID), string(raw))
}

func (p *SendPusher) run(state SendState, leads []sending.Lead) {
	var mu sync.Mutex
	emit := func() {
		mu.Lock()
		snap := state.summarized()
		snap.Problems = slices.Clone(state.Problems)
		mu.Unlock()
		_ = p.save(snap)
		p.Bus.Emit(snap.TableID, Event{Type: "send", Send: &snap})
	}
	go func() {
		defer p.wg.Done()
		defer func() {
			if r := recover(); r != nil {
				mu.Lock()
				state.Status, state.Error = "failed", fmt.Sprint(r)
				mu.Unlock()
			}
			mu.Lock()
			state.FinishedAt = store.NowISO()
			mu.Unlock()
			emit()
			p.release(state.TableID)
		}()
		emit()
		if len(leads) == 0 {
			mu.Lock()
			state.Status = "done"
			mu.Unlock()
			return
		}
		key, err := p.key(context.Background(), state.Tool)
		if err != nil {
			mu.Lock()
			state.Status, state.Error = "failed", err.Error()
			mu.Unlock()
			return
		}
		// The push outlives the request that started it, but not the server.
		base := p.baseContext()
		ctx, cancel := context.WithTimeout(base, SendTimeout)
		defer cancel()
		lastEmit := time.Now()
		res, err := sending.PushFrom(ctx, p.providerContext(), state.Tool, key, state.Campaign, state.From, leads, func(done int) {
			mu.Lock()
			state.Sent = done
			mu.Unlock()
			// Lemlist reports every lead: tell the browser a few times a second, not each time.
			if time.Since(lastEmit) >= progressEvery {
				lastEmit = time.Now()
				emit()
			}
		})
		if state.Tool == "googleads" {
			p.Settings.forgetGoogleAdsToken(err)
		}
		mu.Lock()
		defer mu.Unlock()
		state.Sent, state.Added, state.Already, state.Refused, state.Problems = res.Sent, res.Added, res.Already, res.Refused, res.Problems
		if state.Problems == nil {
			state.Problems = []sending.Problem{}
		}
		if err != nil {
			state.Status, state.Error = "failed", err.Error()
			if base.Err() != nil {
				state.Error = stopMessage
			}
			return
		}
		state.Status = "done"
	}()
}

// SendTools lists the sending tools and which have a key.
func (s *Settings) SendTools() []map[string]any {
	out := make([]map[string]any, len(sending.Tools))
	for i, t := range sending.Tools {
		out[i] = map[string]any{"id": t.ID, "name": t.Name, "configured": s.SendingReady(t.ID)}
		if t.OAuth {
			out[i]["oauth"] = true
		}
	}
	return out
}

func (a *app) sendRoutes(api func(string, Handler)) {
	api("GET /sending/tools", func(w http.ResponseWriter, r *http.Request) error {
		return WriteJSON(w, 200, a.Settings.SendTools())
	})
	api("GET /sending/{tool}/mailboxes", func(w http.ResponseWriter, r *http.Request) error {
		ms, err := a.ops.Sender.Mailboxes(r.Context(), r.PathValue("tool"))
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, ms)
	})
	api("POST /oauth/outreach/start", func(w http.ResponseWriter, r *http.Request) error {
		o := a.ops.Sender.Outreach()
		u, err := o.Start(o.callbackURL(r))
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, map[string]string{"url": u})
	})
	api("DELETE /oauth/outreach", func(w http.ResponseWriter, r *http.Request) error {
		if err := a.ops.Sender.Outreach().Disconnect(); err != nil {
			return err
		}
		return noContent(w)
	})
	api("GET /sending/{tool}/campaigns", func(w http.ResponseWriter, r *http.Request) error {
		cs, err := a.ops.Sender.Campaigns(r.Context(), r.PathValue("tool"))
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, cs)
	})
	api("GET /tables/{id}/send/fields", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		columns, err := a.Store.ListColumns(t.ID)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, GuessLeadFields(columns))
	})
	api("GET /tables/{id}/send", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, a.ops.Sender.Last(t.ID))
	})
	api("POST /tables/{id}/send", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		req, err := readSendRequest(r)
		if err != nil {
			return err
		}
		state, err := a.ops.Sender.Start(t.ID, req)
		if err != nil {
			return err
		}
		return WriteJSON(w, 202, state)
	})
}

func readSendRequest(r *http.Request) (SendRequest, error) {
	body, err := ReadJSON(r, false)
	if err != nil {
		return SendRequest{}, err
	}
	return sendRequestOf(body)
}

// sendRequestOf reads a send request from JSON.
func sendRequestOf(body map[string]any) (SendRequest, error) {
	var req SendRequest
	var err error
	text := func(k string) (string, error) {
		v, ok := body[k]
		if !ok || v == nil {
			return "", nil
		}
		s, ok := v.(string)
		if !ok {
			return "", httpErr(400, "%s must be text", k)
		}
		return s, nil
	}
	textMap := func(k string) (map[string]string, error) {
		v, ok := body[k]
		if !ok || v == nil {
			return map[string]string{}, nil
		}
		m, ok := v.(map[string]any)
		if !ok {
			return nil, httpErr(400, "%s must be an object of column ids", k)
		}
		out := map[string]string{}
		for name, col := range m {
			if col == nil {
				continue
			}
			s, ok := col.(string)
			if !ok {
				return nil, httpErr(400, "%s.%s must be a column id", k, name)
			}
			out[name] = s
		}
		return out, nil
	}
	if req.Tool, err = text("tool"); err != nil {
		return req, err
	}
	if req.Campaign, err = text("campaign"); err != nil {
		return req, err
	}
	if req.CampaignName, err = text("campaignName"); err != nil {
		return req, err
	}
	if req.From, err = text("from"); err != nil {
		return req, err
	}
	if len([]rune(req.CampaignName)) > 200 {
		req.CampaignName = string([]rune(req.CampaignName)[:200])
	}
	if req.Fields, err = textMap("fields"); err != nil {
		return req, err
	}
	if req.Custom, err = textMap("custom"); err != nil {
		return req, err
	}
	if v, ok := body["rowIds"]; ok && v != nil {
		list, ok := v.([]any)
		if !ok {
			return req, httpErr(400, "rowIds must be a list of row ids")
		}
		req.RowIDs = []string{}
		for _, id := range list {
			s, ok := id.(string)
			if !ok {
				return req, httpErr(400, "rowIds must be a list of row ids")
			}
			req.RowIDs = append(req.RowIDs, s)
		}
	}
	return req, nil
}

// leadFieldNames are column names each lead field is guessed from, lower case, best first.
var leadFieldNames = map[string][]string{
	"email":     {"email", "work email", "email address", "business email"},
	"firstName": {"first name", "firstname", "first", "given name"},
	"lastName":  {"last name", "lastname", "surname", "last", "family name"},
	"company":   {"company", "company name", "organization", "organisation", "account"},
	"title":     {"title", "job title", "position", "role"},
	"website":   {"website", "company website", "company domain", "domain", "url"},
	"linkedin":  {"linkedin url", "linkedin", "linkedin profile", "person linkedin"},
}

// GuessLeadFields maps lead fields to the table's columns by their names.
func GuessLeadFields(columns []core.Column) map[string]string {
	out := map[string]string{}
	used := map[string]bool{}
	for _, f := range LeadFields {
		for _, want := range leadFieldNames[f] {
			for _, c := range columns {
				if !used[c.ID] && strings.EqualFold(strings.TrimSpace(c.Name), want) {
					out[f], used[c.ID] = c.ID, true
					break
				}
			}
			if out[f] != "" {
				break
			}
		}
	}
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// SendSummary says in a sentence or two what a push did.
func SendSummary(s SendState) string {
	campaign := s.CampaignName
	if campaign == "" {
		campaign = s.Campaign
	}
	kind := sending.CampaignWord(s.Tool)
	var out string
	switch s.Status {
	case "running":
		return fmt.Sprintf("Still adding leads to %s's %s %s: %d of %d sent so far.", s.ToolName, campaign, kind, s.Sent, s.Leads)
	case "failed":
		out = fmt.Sprintf("The push to %s's %s %s failed: %s.", s.ToolName, campaign, kind, strings.TrimSuffix(s.Error, "."))
		if s.Added > 0 {
			out += fmt.Sprintf(" %s were added before it stopped.", plural(s.Added, "lead", "leads"))
		}
	default:
		if sending.IsAds(s.Tool) {
			out = fmt.Sprintf("Added %s to the %s %s in %s.", plural(s.Added, "person", "people"), campaign, kind, s.ToolName)
			switch s.Tool {
			case "meta":
				out = strings.TrimSuffix(out, ".") + " (it takes up to 24 hours to update)."
			case "googleads":
				// Google doesn't say who it matched, only that it took the upload.
				out = fmt.Sprintf("Sent %s to the %s %s in %s (Google can take up to a day to match them).", plural(s.Added, "person", "people"), campaign, kind, s.ToolName)
			}
		} else {
			out = fmt.Sprintf("Added %s to %s's %s %s.", plural(s.Added, "lead", "leads"), s.ToolName, campaign, kind)
		}
	}
	if s.Already > 0 {
		out += fmt.Sprintf(" %s already in a %s and left alone.", plural(s.Already, "was", "were"), kind)
	}
	if s.Refused > 0 && s.Tool == "meta" {
		out += fmt.Sprintf(" About %d couldn't be used by Meta.", s.Refused)
	} else if s.Refused > 0 && s.Tool == "linkedinads" {
		out += fmt.Sprintf(" %s refused by LinkedIn.", plural(s.Refused, "was", "were"))
	} else if s.Refused > 0 && sending.KeyField(s.Tool) == "linkedin" {
		out += fmt.Sprintf(" %s refused by %s.", plural(s.Refused, "was", "were"), s.ToolName)
	} else if s.Refused > 0 {
		out += fmt.Sprintf(" %s refused (an invalid email, or on a block or unsubscribe list).", plural(s.Refused, "was", "were"))
	}
	missing, repeated := "an email", "an email"
	if sending.KeyField(s.Tool) == "linkedin" {
		missing, repeated = "a LinkedIn profile URL", "a LinkedIn profile"
	}
	if s.NoEmail > 0 {
		out += " " + plural(s.NoEmail, "row without "+missing+" was", "rows without "+missing+" were") + " left out."
	}
	if s.Duplicates > 0 {
		out += " " + plural(s.Duplicates, "row repeated "+repeated+" and was", "rows repeated "+repeated+" and were") + " sent once."
	}
	return out
}

var linkedinIn = regexp.MustCompile(`(?i)^(?:https?://)?(?:[a-z]{2,3}\.)?linkedin\.com/in/([^/?#\s]+)`)

// linkedinProfile is the key of a LinkedIn profile URL (its /in/ handle, lower case), or "" if s
// isn't one: the same person however the URL is written.
func linkedinProfile(s string) string {
	m := linkedinIn.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return ""
	}
	return strings.ToLower(m[1])
}
