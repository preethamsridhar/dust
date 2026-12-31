package server

// Automations: a table acts on each row once, when the row comes to match a condition. It adds the
// row to a sending campaign, pushes it to a CRM with the mapping the table's last push saved, or
// posts it to a webhook. Whatever changes a row (an edit, a run, a webhook, an import, a CRM sync)
// emits an event on the bus; a table's automations look at its rows shortly after, and claim the
// rows that match in the store, so a row fires once however many changes race. Rows that already
// matched when an automation was made are skipped unless it was made to include them.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/crm"
	"github.com/preethamsridhar/dust/apps/server/internal/sending"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// AutomationAction is what an automation does with the rows that match.
type AutomationAction struct {
	// Kind is send (a sending tool's campaign), crm (a CRM object) or webhook.
	Kind string       `json:"kind"`
	Send *SendRequest `json:"send,omitempty"`
	CRM  string       `json:"crm,omitempty"`
	// Object is the CRM object, such as contacts.
	Object string `json:"object,omitempty"`
	URL    string `json:"url,omitempty"`
}

// AutomationView is an automation as the API shows it.
type AutomationView struct {
	ID        string             `json:"id"`
	TableID   string             `json:"tableId"`
	Name      string             `json:"name"`
	Enabled   bool               `json:"enabled"`
	When      *core.RunCondition `json:"when"`
	Action    AutomationAction   `json:"action"`
	CreatedAt string             `json:"createdAt"`
	Fired     int                `json:"fired"`
	// WhenText and ThenText say the rule and the action in words.
	WhenText string               `json:"whenText"`
	ThenText string               `json:"thenText"`
	Last     *store.AutomationRun `json:"last"`
}

// Automations watches the tables that have automations and fires them.
type Automations struct {
	Store  *store.Store
	Bus    *EventBus
	Sender *SendPusher
	CRM    *CrmPusher
	// Fetch and ResolveHost make webhook calls (tests and the stand-in pass their own).
	Fetch       func(*http.Request) (*http.Response, error)
	ResolveHost func(ctx context.Context, host string) ([]string, error)
	// Debounce is how long after a change the rows are looked at (default 300 ms), so a burst of
	// changes is looked at once. RetryAfter is how long until rows whose action couldn't run
	// (another push running, a webhook down) are tried again (default 30 s).
	Debounce, RetryAfter time.Duration

	mu      sync.Mutex
	subs    map[string]func()
	timers  map[string]*time.Timer
	retries map[*time.Timer]bool
	// fails counts each webhook automation's tries in a row that failed.
	fails   map[string]int
	busy    map[string]bool
	again   map[string]bool
	stopped bool
	wg      sync.WaitGroup
}

// maxAutomations is how many automations one table can have.
const maxAutomations = 20

// maxWebhookTries is how many times in a row a webhook can fail before its automation turns off.
const maxWebhookTries = 10

// Start watches every table with an automation that is on, and looks at their rows now (changes
// made while the server was down still fire).
func (a *Automations) Start() {
	list, err := a.Store.EnabledAutomations()
	if err != nil {
		return
	}
	for _, au := range list {
		a.Changed(au.TableID)
	}
}

// Changed watches a table and looks at its rows soon: its automations were made or changed.
func (a *Automations) Changed(tableID string) {
	a.mu.Lock()
	if a.subs == nil {
		a.subs, a.timers, a.busy, a.again = map[string]func(){}, map[string]*time.Timer{}, map[string]bool{}, map[string]bool{}
	}
	if !a.stopped && a.Bus != nil && a.subs[tableID] == nil {
		a.subs[tableID] = a.Bus.Subscribe(tableID, func(e Event) {
			if e.Type == "cell" || e.Type == "reload" {
				a.poke(tableID, a.debounce())
			}
		})
	}
	a.mu.Unlock()
	a.poke(tableID, 0)
}

func (a *Automations) debounce() time.Duration {
	if a.Debounce > 0 {
		return a.Debounce
	}
	return 300 * time.Millisecond
}

// poke looks at a table's rows after d, unless a look is already due (it will see this change).
func (a *Automations) poke(tableID string, d time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped || a.subs == nil {
		return
	}
	if a.busy[tableID] {
		a.again[tableID] = true
		return
	}
	if a.timers[tableID] != nil {
		return
	}
	a.wg.Add(1)
	a.timers[tableID] = time.AfterFunc(d, func() { a.run(tableID) })
}

func (a *Automations) run(tableID string) {
	defer a.wg.Done()
	a.mu.Lock()
	delete(a.timers, tableID)
	if a.stopped {
		a.mu.Unlock()
		return
	}
	a.busy[tableID] = true
	a.mu.Unlock()

	a.check(tableID)

	a.mu.Lock()
	a.busy[tableID] = false
	again := a.again[tableID]
	delete(a.again, tableID)
	a.mu.Unlock()
	if again {
		a.poke(tableID, a.debounce())
	}
}

// retry looks at a table again later, for rows whose action couldn't run.
func (a *Automations) retry(tableID string) {
	d := a.RetryAfter
	if d <= 0 {
		d = 30 * time.Second
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return
	}
	if a.retries == nil {
		a.retries = map[*time.Timer]bool{}
	}
	a.wg.Add(1)
	var t *time.Timer
	t = time.AfterFunc(d, func() {
		defer a.wg.Done()
		a.mu.Lock()
		delete(a.retries, t)
		a.mu.Unlock()
		a.poke(tableID, 0)
	})
	a.retries[t] = true
}

// Wait waits until no table is being looked at and the pushes automations started have ended
// (tests and shutdown). Looks already scheduled are waited for too.
func (a *Automations) Wait() {
	a.wg.Wait()
	if a.Sender != nil {
		a.Sender.Wait()
	}
	if a.CRM != nil {
		a.CRM.Wait()
	}
}

// Stop stops watching; looks in progress finish.
func (a *Automations) Stop() {
	a.mu.Lock()
	a.stopped = true
	for _, unsub := range a.subs {
		unsub()
	}
	for id, t := range a.timers {
		if t.Stop() {
			a.wg.Done()
		}
		delete(a.timers, id)
	}
	// Retries waiting on a timer are dropped: the rows are unclaimed, so the next start fires them.
	for t := range a.retries {
		if t.Stop() {
			a.wg.Done()
		}
		delete(a.retries, t)
	}
	a.mu.Unlock()
	a.wg.Wait()
}

func parseAutomation(au store.Automation) (*core.RunCondition, AutomationAction, error) {
	var when core.RunCondition
	var act AutomationAction
	if err := json.Unmarshal([]byte(au.When), &when); err != nil {
		return nil, act, err
	}
	if err := json.Unmarshal([]byte(au.Action), &act); err != nil {
		return nil, act, err
	}
	return &when, act, nil
}

// check fires each automation of a table that is on for the rows that newly match.
func (a *Automations) check(tableID string) {
	list, err := a.Store.ListAutomations(tableID)
	if err != nil || len(list) == 0 {
		return
	}
	rows, err := a.Store.ListRows(tableID)
	if err != nil {
		return
	}
	for _, au := range list {
		if !au.Enabled {
			continue
		}
		when, act, err := parseAutomation(au)
		if err != nil {
			continue
		}
		claimed, err := a.Store.ClaimedRows(au.ID)
		if err != nil {
			continue
		}
		var match []string
		for _, r := range rows {
			if !claimed[r.ID] && when.Matches(r) {
				match = append(match, r.ID)
			}
		}
		if len(match) == 0 {
			continue
		}
		ids, err := a.Store.ClaimRows(au.ID, match, time.Now().UnixMilli())
		if err != nil || len(ids) == 0 {
			continue
		}
		a.fire(au, act, ids)
	}
}

// fire runs an automation's action on rows it has claimed.
func (a *Automations) fire(au store.Automation, act AutomationAction, ids []string) {
	logRun := func(status, detail string) {
		_ = a.Store.LogAutomation(store.AutomationRun{AutomationID: au.ID, At: time.Now().UnixMilli(), Rows: len(ids), Status: status, Detail: detail})
	}
	// busy: another push is running; the rows wait for the next look.
	busy := func(err error) bool {
		var he *HTTPError
		if errors.As(err, &he) && he.Status == 409 {
			_ = a.Store.ReleaseRows(au.ID, ids)
			a.retry(au.TableID)
			return true
		}
		return false
	}
	// broken: the action can't run as set up (a key removed, a column deleted). The rows wait,
	// and the automation turns off rather than failing on every change.
	broken := func(err error) {
		_ = a.Store.ReleaseRows(au.ID, ids)
		au.Enabled = false
		_ = a.Store.SaveAutomation(au)
		logRun("failed", strings.TrimSuffix(err.Error(), ".")+". The automation is off until you turn it back on.")
	}
	switch act.Kind {
	case "send":
		if act.Send == nil || a.Sender == nil {
			broken(errors.New("Sending isn't set up"))
			return
		}
		req := *act.Send
		req.RowIDs = ids
		st, err := a.Sender.Start(au.TableID, req)
		if err != nil {
			if !busy(err) {
				broken(err)
			}
			return
		}
		word := sending.CampaignWord(st.Tool)
		n := plural(len(ids), "lead", "leads")
		if sending.IsAds(st.Tool) {
			n = plural(len(ids), "person", "people")
		}
		logRun("started", fmt.Sprintf("Adding %s to %s's %s %s.", n, st.ToolName, st.CampaignName, word))
	case "crm":
		if a.CRM == nil {
			broken(errors.New("CRM push isn't set up"))
			return
		}
		cfg, err := a.CRM.Config(au.TableID, act.CRM, act.Object)
		if err != nil {
			broken(err)
			return
		}
		mapping, _ := cfg["mapping"].(crm.Props)
		writeBack, _ := cfg["writeBack"].(bool)
		if len(mapping) == 0 {
			broken(fmt.Errorf("No saved mapping for %s %s: push this table there once by hand", crmName(act.CRM), act.Object))
			return
		}
		if _, err := a.CRM.Start(context.Background(), au.TableID, act.CRM, act.Object, PushRequest{Mapping: mapping, RowIDs: ids, WriteBack: writeBack}); err != nil {
			if !busy(err) {
				broken(err)
			}
			return
		}
		logRun("started", fmt.Sprintf("Pushing %s to %s %s.", plural(len(ids), "row", "rows"), crmName(act.CRM), act.Object))
	case "webhook":
		status, detail := a.post(au, act.URL, ids)
		a.mu.Lock()
		if a.fails == nil {
			a.fails = map[string]int{}
		}
		if status == "done" {
			delete(a.fails, au.ID)
		} else {
			a.fails[au.ID]++
		}
		tries := a.fails[au.ID]
		if tries >= maxWebhookTries {
			delete(a.fails, au.ID)
		}
		a.mu.Unlock()
		switch {
		case status == "done":
			logRun("done", detail)
		case tries >= maxWebhookTries:
			broken(fmt.Errorf("%s, %d times in a row", detail, tries))
		case status == "retry":
			_ = a.Store.ReleaseRows(au.ID, ids)
			a.retry(au.TableID)
			logRun("failed", detail+"; trying again shortly.")
		default:
			logRun("failed", detail)
		}
	default:
		broken(fmt.Errorf("unknown action %q", act.Kind))
	}
}

func crmName(id string) string {
	return map[string]string{"hubspot": "HubSpot", "salesforce": "Salesforce", "pipedrive": "Pipedrive", "attio": "Attio"}[id]
}

// checkWebhookURL is a public http(s) address, or why not.
func (a *Automations) checkWebhookURL(ctx context.Context, raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return nil, errors.New("the webhook URL isn't valid")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return nil, errors.New("the webhook URL must be http or https")
	}
	pc := &core.ProviderContext{ResolveHost: a.ResolveHost}
	if pc.ResolveHost == nil {
		pc.ResolveHost = core.DNSResolveHost
	}
	if !core.IsSafeHost(ctx, pc, u.Hostname()) {
		return nil, errors.New("refusing to call a private or local address")
	}
	return u, nil
}

// post sends the rows to a webhook: done, retry (it may work later) or failed, and what happened.
// Redirects aren't followed, so a webhook can't be pointed somewhere private.
func (a *Automations) post(au store.Automation, raw string, ids []string) (string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	u, err := a.checkWebhookURL(ctx, raw)
	if err != nil {
		return "failed", err.Error()
	}
	table, err := a.Store.GetTable(au.TableID)
	if err != nil || table == nil {
		return "failed", "the table is gone"
	}
	columns, _ := a.Store.ListColumns(au.TableID)
	type rowOut struct {
		ID     string            `json:"id"`
		Label  string            `json:"label"`
		Values map[string]string `json:"values"`
	}
	var out []rowOut
	var labels []string
	for _, id := range ids {
		r, err := a.Store.GetRow(id)
		if err != nil || r == nil {
			continue
		}
		values := map[string]string{}
		for _, c := range columns {
			cell := r.Cells[c.ID]
			if v := strings.TrimSpace(cell.Str()); v != "" {
				values[c.Name] = v
			}
		}
		label := store.RowLabel(columns, r.Cells)
		out = append(out, rowOut{ID: r.ID, Label: label, Values: values})
		labels = append(labels, label)
	}
	if len(out) == 0 {
		return "done", "the rows were deleted before they could be sent"
	}
	names := strings.Join(labels[:min(3, len(labels))], ", ")
	if len(labels) > 3 {
		names += fmt.Sprintf(" and %d more", len(labels)-3)
	}
	payload := map[string]any{
		// "text" makes Slack and Teams-style incoming webhooks show it as it is.
		"text":       fmt.Sprintf("%s: %s of %s (%s)", au.Name, plural(len(out), "row", "rows"), table.Name, names),
		"automation": map[string]any{"id": au.ID, "name": au.Name},
		"table":      map[string]any{"id": table.ID, "name": table.Name},
		"rows":       out,
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, "POST", u.String(), bytes.NewReader(body))
	if err != nil {
		return "failed", "the webhook URL isn't valid"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "dust-automations/1")
	pc := &core.ProviderContext{Fetch: a.Fetch}
	res, err := pc.DoPublic(req)
	if err != nil {
		return "retry", "the webhook didn't answer (" + u.Host + ")"
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return "done", fmt.Sprintf("Posted %s to %s.", plural(len(out), "row", "rows"), u.Host)
	case res.StatusCode == 429 || res.StatusCode >= 500:
		return "retry", fmt.Sprintf("%s answered HTTP %d", u.Host, res.StatusCode)
	}
	return "failed", fmt.Sprintf("%s refused the rows (HTTP %d)", u.Host, res.StatusCode)
}

// view is an automation for the API.
func (a *Automations) view(au store.Automation) AutomationView {
	when, act, _ := parseAutomation(au)
	n, _ := a.Store.FiredCount(au.ID)
	v := AutomationView{ID: au.ID, TableID: au.TableID, Name: au.Name, Enabled: au.Enabled, When: when, Action: act, CreatedAt: au.CreatedAt, Fired: n, ThenText: describeAutomationAction(act)}
	if columns, err := a.Store.ListColumns(au.TableID); err == nil && when != nil {
		v.WhenText = describeCondition(when, columns)
	}
	if log, err := a.Store.AutomationLog(au.ID); err == nil && len(log) > 0 {
		v.Last = &log[0]
	}
	return v
}

// List is a table's automations.
func (a *Automations) List(tableID string) ([]AutomationView, error) {
	list, err := a.Store.ListAutomations(tableID)
	if err != nil {
		return nil, err
	}
	out := make([]AutomationView, 0, len(list))
	for _, au := range list {
		out = append(out, a.view(au))
	}
	return out, nil
}

// checkAction says whether an action can run as given, before it is saved.
func (a *Automations) checkAction(ctx context.Context, tableID string, act *AutomationAction) error {
	switch act.Kind {
	case "send":
		if act.Send == nil || a.Sender == nil {
			return httpErr(400, "pick a sending tool and a campaign")
		}
		act.Send.RowIDs = nil
		req := *act.Send
		req.RowIDs = []string{}
		if _, _, err := a.Sender.prepare(tableID, req); err != nil {
			return err
		}
	case "crm":
		if a.CRM == nil {
			return httpErr(400, "CRM push is off on this server")
		}
		if err := a.CRM.Resolve(act.CRM, act.Object); err != nil {
			return err
		}
		cfg, err := a.CRM.Config(tableID, act.CRM, act.Object)
		if err != nil {
			return err
		}
		if m, _ := cfg["mapping"].(crm.Props); len(m) == 0 {
			return httpErr(400, "Push this table to %s %s once first, so Dust knows which column goes to which field.", crmName(act.CRM), act.Object)
		}
	case "webhook":
		u, err := a.checkWebhookURL(ctx, act.URL)
		if err != nil {
			return httpErr(400, "%s", err.Error())
		}
		act.URL = u.String()
	default:
		return httpErr(400, "an automation adds rows to a campaign, pushes them to a CRM or posts them to a webhook")
	}
	return nil
}

// AutomationInput is what an automation is made or changed with.
type AutomationInput struct {
	Name    *string
	Enabled *bool
	When    any
	Action  *AutomationAction
	// Existing fires for the rows that match when it is made (otherwise they are skipped).
	Existing bool
}

func (a *Automations) validate(ctx context.Context, tableID string, in AutomationInput, au *store.Automation) error {
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return httpErr(400, "Name the automation.")
		}
		if len(name) > 100 {
			return httpErr(400, "The name is too long (100 characters at most).")
		}
		au.Name = name
	}
	if in.Enabled != nil {
		au.Enabled = *in.Enabled
	}
	if in.When != nil {
		columns, err := a.Store.ListColumns(tableID)
		if err != nil {
			return err
		}
		ids := map[string]bool{}
		for _, c := range columns {
			ids[c.ID] = true
		}
		cond, err := conditionOf(in.When, ids, "")
		if err != nil {
			return httpErr(400, "%s", err.Error())
		}
		b, _ := json.Marshal(cond)
		au.When = string(b)
	}
	if in.Action != nil {
		if err := a.checkAction(ctx, tableID, in.Action); err != nil {
			return err
		}
		b, _ := json.Marshal(in.Action)
		au.Action = string(b)
	}
	return nil
}

// Create makes an automation. Rows that match now are skipped unless in.Existing.
func (a *Automations) Create(ctx context.Context, tableID string, in AutomationInput) (AutomationView, error) {
	if in.Name == nil {
		in.Name = new(string)
	}
	if in.When == nil {
		return AutomationView{}, httpErr(400, "Say which rows it acts on: add a rule.")
	}
	if in.Action == nil {
		return AutomationView{}, httpErr(400, "an automation adds rows to a campaign, pushes them to a CRM or posts them to a webhook")
	}
	if existing, err := a.Store.ListAutomations(tableID); err != nil {
		return AutomationView{}, err
	} else if len(existing) >= maxAutomations {
		return AutomationView{}, httpErr(400, "A table has %d automations at most.", maxAutomations)
	}
	au := store.Automation{ID: store.NewID("auto"), TableID: tableID, Enabled: true, CreatedAt: store.NowISO()}
	if err := a.validate(ctx, tableID, in, &au); err != nil {
		return AutomationView{}, err
	}
	// Saved off until the rows that match now are set aside, so no look in between fires them.
	on := au.Enabled
	au.Enabled = false
	if err := a.Store.SaveAutomation(au); err != nil {
		return AutomationView{}, err
	}
	if !in.Existing {
		when, _, _ := parseAutomation(au)
		rows, err := a.Store.ListRows(tableID)
		if err != nil {
			return AutomationView{}, err
		}
		var now []string
		for _, r := range rows {
			if when.Matches(r) {
				now = append(now, r.ID)
			}
		}
		if _, err := a.Store.ClaimRows(au.ID, now, 0); err != nil {
			return AutomationView{}, err
		}
	}
	au.Enabled = on
	if err := a.Store.SaveAutomation(au); err != nil {
		return AutomationView{}, err
	}
	a.Changed(tableID)
	return a.view(au), nil
}

// Update changes an automation; a changed condition doesn't fire again for rows it already took.
func (a *Automations) Update(ctx context.Context, id string, in AutomationInput) (AutomationView, error) {
	au, err := a.Store.GetAutomation(id)
	if err != nil {
		return AutomationView{}, err
	}
	if au == nil {
		return AutomationView{}, httpErr(404, "automation not found")
	}
	if err := a.validate(ctx, au.TableID, in, au); err != nil {
		return AutomationView{}, err
	}
	if err := a.Store.SaveAutomation(*au); err != nil {
		return AutomationView{}, err
	}
	a.mu.Lock()
	delete(a.fails, au.ID)
	a.mu.Unlock()
	a.Changed(au.TableID)
	return a.view(*au), nil
}
