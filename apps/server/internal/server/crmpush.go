package server

// Pushes table rows to a CRM (HubSpot, Salesforce, Pipedrive or Attio) in the background, one push per table
// at a time. Progress goes out as "push" events on the table's event stream and is saved, so
// the UI can show it and a later push knows which CRM record each row went to.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/crm"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

const (
	propertyTTL = 5 * time.Minute
	maxProblems = 200
)

// CrmIDs are the CRMs a push can go to.
var CrmIDs = []string{"hubspot", "salesforce", "pipedrive", "attio"}

// PushRequest is what a push is started with.
type PushRequest struct {
	// Mapping is column id -> CRM field name, in the order sent.
	Mapping crm.Props
	// RowIDs: only these rows; nil means all.
	RowIDs    []string
	WriteBack bool
}

// crmKind is what differs between CRMs; everything else (queueing, validation, write-back) is shared.
type crmKind struct {
	name     string
	key      map[string][2]string // object -> {field, label}
	idColumn map[string]string
	fields   func(ctx context.Context, object string) ([]crm.Property, error)
	value    func(field crm.Property, raw string) (any, bool)
	push     func(ctx context.Context, object string, records []crm.Record, fields []crm.Property, onProgress func(done int)) ([]crm.Outcome, error)
	// list reads records for an import.
	list func(ctx context.Context, object string, fields []string, limit int) ([]crm.Pulled, error)
	// defaults are the fields an import reads when none are picked.
	defaults map[string][]string
	// account identifies the account, for the field cache.
	account string
}

// CrmPusher runs pushes.
type CrmPusher struct {
	Store    *store.Store
	Settings *Settings
	Bus      *EventBus
	// Fetch is the HTTP client (tests pass a fake).
	Fetch func(*http.Request) (*http.Response, error)
	// BaseURL is HubSpot's API, or a stand-in for tests (DUST_HUBSPOT_API_URL).
	BaseURL string
	// SalesforceURL is a stand-in Salesforce for tests (DUST_SALESFORCE_API_URL); replaces the My Domain URL.
	SalesforceURL string
	// PipedriveURL is a stand-in Pipedrive for tests (DUST_PIPEDRIVE_API_URL), in place of its API v2.
	PipedriveURL string
	// AttioURL is a stand-in Attio for tests (DUST_ATTIO_API_URL), in place of https://api.attio.com.
	AttioURL string
	Sleep    func(ctx context.Context, d time.Duration) error

	mu         sync.Mutex
	running    map[string]bool
	fieldCache map[string]cachedFields
	// sessions are Salesforce sessions, per org + app, so a push logs in once.
	sessions map[string]*crm.SalesforceSession
	wg       sync.WaitGroup
}

type cachedFields struct {
	at     time.Time
	fields []crm.Property
}

func fingerprint(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:])[:16]
}

func (p *CrmPusher) kind(id string) (*crmKind, error) {
	base := core.ProviderContext{Fetch: p.Fetch, Sleep: p.Sleep, Timeout: 30 * time.Second}
	if id == "hubspot" {
		token := p.Settings.CrmToken()
		if token == "" {
			return nil, httpErr(400, "Add a HubSpot key in Settings first.")
		}
		c := &crm.Context{ProviderContext: base, Token: token, BaseURL: p.BaseURL}
		return &crmKind{
			name:     "HubSpot",
			key:      map[string][2]string{"contacts": {"email", "Email"}, "companies": {"domain", "Company domain"}},
			idColumn: map[string]string{"contacts": "HubSpot contact ID", "companies": "HubSpot company ID"},
			fields: func(ctx context.Context, object string) ([]crm.Property, error) {
				return crm.HubspotProperties(ctx, c, object)
			},
			value: func(f crm.Property, raw string) (any, bool) { return crm.ToHubspotValue(f.Type, raw) },
			push: func(ctx context.Context, object string, records []crm.Record, _ []crm.Property, onProgress func(int)) ([]crm.Outcome, error) {
				return crm.HubspotPush(ctx, c, object, records, func(done, _ int) { onProgress(done) })
			},
			list: func(ctx context.Context, object string, fields []string, limit int) ([]crm.Pulled, error) {
				return crm.HubspotList(ctx, c, object, fields, limit)
			},
			defaults: map[string][]string{
				"contacts":  {"email", "firstname", "lastname", "jobtitle", "company", "website", "phone"},
				"companies": {"name", "domain", "industry", "numberofemployees", "city", "country"},
			},
			account: fingerprint("hubspot", token),
		}, nil
	}
	if id == "attio" {
		token := p.Settings.AttioToken()
		if token == "" {
			return nil, httpErr(400, "Add an Attio access token in Settings first.")
		}
		c := &crm.Context{ProviderContext: base, Token: token, BaseURL: p.AttioURL}
		return &crmKind{
			name:     "Attio",
			key:      map[string][2]string{"people": {"email_addresses", "Email"}, "companies": {"domains", "Domain"}},
			idColumn: map[string]string{"people": "Attio person ID", "companies": "Attio company ID"},
			fields: func(ctx context.Context, object string) ([]crm.Property, error) {
				return crm.AttioFields(ctx, c, object)
			},
			value: func(f crm.Property, raw string) (any, bool) { return crm.ToAttioValue(f.Type, raw) },
			push: func(ctx context.Context, object string, records []crm.Record, fields []crm.Property, onProgress func(int)) ([]crm.Outcome, error) {
				return crm.AttioPush(ctx, c, object, records, fields, onProgress)
			},
			list: func(ctx context.Context, object string, fields []string, limit int) ([]crm.Pulled, error) {
				return crm.AttioList(ctx, c, object, fields, limit)
			},
			defaults: map[string][]string{
				"people":    {"name", "email_addresses", "job_title", "phone_numbers", "linkedin"},
				"companies": {"name", "domains", "description", "linkedin"},
			},
			account: fingerprint("attio", token),
		}, nil
	}
	if id == "pipedrive" {
		token := p.Settings.PipedriveToken()
		if token == "" {
			return nil, httpErr(400, "Add a Pipedrive API token in Settings first.")
		}
		c := &crm.Context{ProviderContext: base, Token: token, BaseURL: p.PipedriveURL}
		return &crmKind{
			name:     "Pipedrive",
			key:      map[string][2]string{"persons": {"email", "Email"}, "organizations": {"name", "Name"}},
			idColumn: map[string]string{"persons": "Pipedrive person ID", "organizations": "Pipedrive organization ID"},
			fields: func(ctx context.Context, object string) ([]crm.Property, error) {
				return crm.PipedriveFields(ctx, c, object)
			},
			value: func(f crm.Property, raw string) (any, bool) { return crm.ToPipedriveValue(f.Type, raw) },
			push: func(ctx context.Context, object string, records []crm.Record, _ []crm.Property, onProgress func(int)) ([]crm.Outcome, error) {
				return crm.PipedrivePush(ctx, c, object, records, onProgress)
			},
			list: func(ctx context.Context, object string, fields []string, limit int) ([]crm.Pulled, error) {
				return crm.PipedriveList(ctx, c, object, fields, limit)
			},
			defaults: map[string][]string{
				"persons":       {"name", "email", "phone"},
				"organizations": {"name", "website", "address"},
			},
			account: fingerprint("pipedrive", token),
		}, nil
	}
	creds := p.Settings.SalesforceCredentials()
	if creds == nil {
		return nil, httpErr(400, "Add the Salesforce My Domain URL, consumer key and consumer secret in Settings first.")
	}
	account := fingerprint("salesforce", creds.Domain, creds.ClientID, creds.ClientSecret)
	p.mu.Lock()
	if p.sessions == nil {
		p.sessions = map[string]*crm.SalesforceSession{}
	}
	session := p.sessions[account]
	if session == nil {
		session = &crm.SalesforceSession{}
		p.sessions[account] = session
	}
	p.mu.Unlock()
	cr := *creds
	if p.SalesforceURL != "" {
		cr.Domain = p.SalesforceURL
	}
	c := &crm.SalesforceContext{ProviderContext: base, Credentials: cr, Session: session, AllowAnyHost: p.SalesforceURL != ""}
	return &crmKind{
		name:     "Salesforce",
		key:      map[string][2]string{"leads": {"Email", "Email"}, "contacts": {"Email", "Email"}, "accounts": {"Website", "Website"}},
		idColumn: map[string]string{"leads": "Salesforce lead ID", "contacts": "Salesforce contact ID", "accounts": "Salesforce account ID"},
		fields: func(ctx context.Context, object string) ([]crm.Property, error) {
			return crm.SalesforceFields(ctx, c, object)
		},
		value: func(f crm.Property, raw string) (any, bool) {
			n := 0
			if f.MaxLength != nil {
				n = *f.MaxLength
			}
			v := crm.ToSalesforceValue(f.Type, n, raw)
			return v, v != nil
		},
		push: func(ctx context.Context, object string, records []crm.Record, fields []crm.Property, onProgress func(int)) ([]crm.Outcome, error) {
			return crm.SalesforcePush(ctx, c, object, records, fields, onProgress)
		},
		list: func(ctx context.Context, object string, fields []string, limit int) ([]crm.Pulled, error) {
			return crm.SalesforceList(ctx, c, object, fields, limit)
		},
		defaults: map[string][]string{
			"leads":    {"FirstName", "LastName", "Email", "Company", "Title", "Website", "Phone"},
			"contacts": {"FirstName", "LastName", "Email", "Title", "Phone"},
			"accounts": {"Name", "Website", "Industry", "NumberOfEmployees", "BillingCity", "BillingCountry"},
		},
		account: account,
	}, nil
}

// Resolve checks the CRM and object from a URL.
func (p *CrmPusher) Resolve(id, object string) error {
	if !slices.Contains(CrmIDs, id) {
		return httpErr(400, "CRM must be hubspot, salesforce, pipedrive or attio")
	}
	objects := crm.Objects
	if id == "salesforce" {
		objects = crm.SalesforceObjects
	} else if id == "pipedrive" {
		objects = crm.PipedriveObjects
	} else if id == "attio" {
		objects = crm.AttioObjects
	}
	if !slices.Contains(objects, object) {
		return httpErr(400, "object must be %s", strings.Join(objects, ", "))
	}
	return nil
}

// upstream marks an error from the CRM itself (bad key, missing permission, outage): a 502.
func upstream(err error) error {
	var he *HTTPError
	if err == nil || errors.As(err, &he) {
		return err
	}
	return httpErr(502, "%s", err.Error())
}

// ListProperties lists writable fields, cached for five minutes per account.
func (p *CrmPusher) ListProperties(ctx context.Context, id, object string) ([]crm.Property, error) {
	k, err := p.kind(id)
	if err != nil {
		return nil, err
	}
	fs, err := p.fields(ctx, k, object)
	return fs, upstream(err)
}

func (p *CrmPusher) fields(ctx context.Context, k *crmKind, object string) ([]crm.Property, error) {
	key := k.account + ":" + object
	p.mu.Lock()
	hit, ok := p.fieldCache[key]
	p.mu.Unlock()
	if ok && time.Since(hit.at) < propertyTTL {
		return hit.fields, nil
	}
	fs, err := k.fields(ctx, object)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	if p.fieldCache == nil {
		p.fieldCache = map[string]cachedFields{}
	}
	p.fieldCache[key] = cachedFields{time.Now(), fs}
	p.mu.Unlock()
	return fs, nil
}

type savedMapping struct {
	Mapping   crm.Props `json:"mapping"`
	WriteBack bool      `json:"writeBack"`
}

// Config is a table's saved mapping for a CRM object, and its last push.
func (p *CrmPusher) Config(tableID, id, object string) (map[string]any, error) {
	mapping := crm.Props{}
	writeBack := true
	if saved := p.Store.GetSetting("crm_mapping:" + tableID + ":" + id + ":" + object); saved != "" {
		if root, err := core.ParseJSON([]byte(saved)); err == nil {
			cols, err := p.Store.ListColumns(tableID)
			if err != nil {
				return nil, err
			}
			has := map[string]bool{}
			for _, c := range cols {
				has[c.ID] = true
			}
			// Columns deleted since are dropped from the saved mapping.
			for i, k := range root.Keys {
				if k == "mapping" {
					m := root.Vals[i]
					for j, col := range m.Keys {
						if has[col] {
							mapping = append(mapping, crm.Prop{Name: col, Value: m.Vals[j].Str})
						}
					}
				}
				if k == "writeBack" {
					writeBack = root.Vals[i].Kind == 't'
				}
			}
		}
	}
	last, err := p.Store.LastPush(tableID, id, object)
	if err != nil {
		return nil, err
	}
	return map[string]any{"mapping": mapping, "writeBack": writeBack, "lastPush": last}, nil
}

// GetPush is one push, or nil.
func (p *CrmPusher) GetPush(id string) (*core.CrmPushSummary, error) { return p.Store.GetPush(id) }

// Wait waits for running pushes (tests and shutdown).
func (p *CrmPusher) Wait() { p.wg.Wait() }

// Start checks the request, then pushes in the background. Returns the push as it starts.
func (p *CrmPusher) Start(ctx context.Context, tableID, id, object string, req PushRequest) (core.CrmPushSummary, error) {
	p.mu.Lock()
	if p.running == nil {
		p.running = map[string]bool{}
	}
	if p.running[tableID] {
		p.mu.Unlock()
		return core.CrmPushSummary{}, httpErr(409, "A push is already running for this table.")
	}
	// Hold the table while checking, so two pushes started at once can't both get through.
	p.running[tableID] = true
	p.mu.Unlock()
	push, err := p.begin(ctx, tableID, id, object, req)
	if err != nil {
		p.release(tableID)
	}
	return push, err
}

func (p *CrmPusher) release(tableID string) {
	p.mu.Lock()
	delete(p.running, tableID)
	p.mu.Unlock()
}

func (p *CrmPusher) begin(ctx context.Context, tableID, id, object string, req PushRequest) (core.CrmPushSummary, error) {
	none := core.CrmPushSummary{}
	k, err := p.kind(id)
	if err != nil {
		return none, err
	}
	what := "field"
	if id == "hubspot" {
		what = "property"
	}
	columns, err := p.Store.ListColumns(tableID)
	if err != nil {
		return none, err
	}
	var entries crm.Props
	for _, e := range req.Mapping {
		if s, ok := e.Value.(string); ok && strings.TrimSpace(s) != "" {
			entries = append(entries, e)
		}
	}
	if len(entries) == 0 {
		return none, httpErr(400, "Map at least one column to a %s %s.", k.name, what)
	}
	if len(entries) > 200 {
		return none, httpErr(400, "Too many mapped columns (max 200).")
	}
	byID := map[string]bool{}
	for _, c := range columns {
		byID[c.ID] = true
	}
	seen := map[string]bool{}
	for _, e := range entries {
		prop := e.Value.(string)
		if !byID[e.Name] {
			return none, httpErr(400, "Unknown column: %s", e.Name)
		}
		if seen[prop] {
			return none, httpErr(400, "The %s %s %q is mapped twice.", k.name, what, prop)
		}
		seen[prop] = true
	}
	need := k.key[object]
	if !seen[need[0]] {
		return none, httpErr(400, "Map a column to %s (%s): %s matches %s by it.", need[1], need[0], k.name, object)
	}
	fields, err := p.fields(ctx, k, object)
	if err != nil {
		return none, httpErr(400, "%s", err.Error())
	}
	byName := map[string]crm.Property{}
	for _, f := range fields {
		byName[f.Name] = f
	}
	for _, e := range entries {
		if _, ok := byName[e.Value.(string)]; !ok {
			return none, httpErr(400, "%s has no writable %s %s %q.", k.name, object, what, e.Value)
		}
	}
	var unmapped []string
	for _, f := range fields {
		if f.RequiredOnCreate != nil && *f.RequiredOnCreate && !seen[f.Name] {
			unmapped = append(unmapped, fmt.Sprintf("%s (%s)", f.Label, f.Name))
		}
	}
	if len(unmapped) > 0 {
		return none, httpErr(400, "Map a column to %s: %s needs it to create new %s.", strings.Join(unmapped, " and "), k.name, object)
	}

	allRows, err := p.Store.ListRows(tableID)
	if err != nil {
		return none, err
	}
	rows := allRows
	if req.RowIDs != nil {
		rows = nil
		for _, r := range allRows {
			if slices.Contains(req.RowIDs, r.ID) {
				rows = append(rows, r)
			}
		}
	}
	saved, _ := json.Marshal(savedMapping{entries, req.WriteBack})
	if err := p.Store.SetSetting("crm_mapping:"+tableID+":"+id+":"+object, string(saved)); err != nil {
		return none, err
	}

	push := core.CrmPushSummary{ID: store.NewID("push"), TableID: tableID, CRM: id, Object: object, Status: "running", Total: len(rows), Problems: []core.PushProblem{}, StartedAt: store.NowISO()}
	if err := p.Store.SavePush(push); err != nil {
		return none, err
	}
	links, err := p.Store.CrmLinks(tableID, id, object)
	if err != nil {
		return none, err
	}
	records := make([]crm.Record, len(rows))
	for i, row := range rows {
		var props crm.Props
		for _, e := range entries {
			cell := row.Cells[e.Name]
			if v, ok := k.value(byName[e.Value.(string)], cell.Str()); ok {
				props = append(props, crm.Prop{Name: e.Value.(string), Value: v})
			}
		}
		records[i] = crm.Record{Key: row.ID, Properties: props, RemoteID: links[row.ID]}
	}

	var pmu sync.Mutex
	emit := func() {
		pmu.Lock()
		snap := push
		snap.Problems = slices.Clone(push.Problems)
		pmu.Unlock()
		_ = p.Store.SavePush(snap)
		p.Bus.Emit(tableID, Event{Type: "push", Push: &snap})
	}
	started := push
	started.Problems = []core.PushProblem{}

	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		defer func() {
			if r := recover(); r != nil {
				pmu.Lock()
				push.Status, push.Error = "failed", fmt.Sprint(r)
				pmu.Unlock()
			}
			pmu.Lock()
			push.FinishedAt = store.NowISO()
			pmu.Unlock()
			p.release(tableID)
			emit()
		}()
		// The push outlives the request that started it.
		outcomes, err := k.push(context.Background(), object, records, fields, func(done int) {
			pmu.Lock()
			push.Done = done
			pmu.Unlock()
			emit()
		})
		if err != nil {
			pmu.Lock()
			push.Status, push.Error = "failed", err.Error()
			pmu.Unlock()
			return
		}
		labels := map[string]string{}
		for _, r := range rows {
			labels[r.ID] = store.RowLabel(columns, r.Cells)
		}
		var ok []store.CrmLink
		pmu.Lock()
		for _, o := range outcomes {
			switch o.Status {
			case "created":
				push.Created++
			case "updated":
				push.Updated++
			case "failed":
				push.Failed++
			case "skipped":
				push.Skipped++
			}
			if o.ID != "" && (o.Status == "created" || o.Status == "updated") {
				ok = append(ok, store.CrmLink{RowID: o.Key, RemoteID: o.ID})
			} else if (o.Status == "failed" || o.Status == "skipped") && len(push.Problems) < maxProblems {
				label, has := labels[o.Key]
				if !has {
					label = "Untitled row"
				}
				msg := o.Error
				if msg == "" {
					msg = o.Status
				}
				push.Problems = append(push.Problems, core.PushProblem{RowID: o.Key, RowLabel: label, Status: o.Status, Error: msg})
			}
		}
		pmu.Unlock()
		if err := p.Store.SetCrmLinks(id, object, ok); err != nil {
			panic(err)
		}
		if req.WriteBack && len(ok) > 0 {
			if err := p.writeBack(tableID, id, k.idColumn[object], object, ok); err != nil {
				panic(err)
			}
		}
		pmu.Lock()
		push.Done, push.Status = push.Total, "done"
		pmu.Unlock()
	}()
	return started, nil
}

// writeBack puts each row's record ID in a column like "HubSpot contact ID", making it if needed.
func (p *CrmPusher) writeBack(tableID, id, columnName, object string, ok []store.CrmLink) error {
	settingKey := "crm_writeback:" + tableID + ":" + id + ":" + object
	columns, err := p.Store.ListColumns(tableID)
	if err != nil {
		return err
	}
	colID := ""
	if want := p.Store.GetSetting(settingKey); want != "" {
		for _, c := range columns {
			if c.ID == want {
				colID = c.ID
			}
		}
	}
	if colID == "" {
		taken := map[string]bool{}
		for _, c := range columns {
			taken[strings.ToLower(c.Name)] = true
		}
		name := columnName
		for n := 2; taken[strings.ToLower(name)]; n++ {
			name = fmt.Sprintf("%s %d", columnName, n)
		}
		col, err := p.Store.AddColumn(tableID, name, core.ColumnConfig{Type: "text"})
		if err != nil {
			return err
		}
		colID = col.ID
		if err := p.Store.SetSetting(settingKey, colID); err != nil {
			return err
		}
	}
	at := store.NowISO()
	err = p.Store.Tx(func(tx *store.Store) error {
		for _, l := range ok {
			v := l.RemoteID
			if err := tx.SetCell(l.RowID, colID, core.Cell{Value: &v, Status: "done", Meta: &core.CellMeta{Provider: id, UpdatedAt: at}}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	p.Bus.Emit(tableID, Reload("crm push"))
	return nil
}

// readPushRequest reads {mapping, rowIds?, writeBack?}, keeping the mapping's order.
func readPushRequest(r *http.Request) (PushRequest, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return PushRequest{}, err
	}
	root, err := core.ParseJSON(raw)
	if err != nil || root.Kind == 'z' {
		return PushRequest{}, errNotJSON
	}
	var req PushRequest
	for i, k := range root.Keys {
		v := root.Vals[i]
		switch k {
		case "mapping":
			for j, col := range v.Keys {
				if v.Vals[j].Kind == 's' {
					req.Mapping = append(req.Mapping, crm.Prop{Name: col, Value: v.Vals[j].Str})
				}
			}
		case "rowIds":
			if v.Kind != 'a' {
				return req, httpErr(400, "rowIds must be a list of row ids")
			}
			req.RowIDs = []string{}
			for _, item := range v.Vals {
				if item.Kind != 's' {
					return req, httpErr(400, "rowIds must be a list of row ids")
				}
				req.RowIDs = append(req.RowIDs, item.Str)
			}
		case "writeBack":
			req.WriteBack = v.Kind == 't'
		}
	}
	return req, nil
}

// crmRoutes mounts the CRM push API.
func (a *app) crmRoutes(api func(string, Handler)) {
	pusher := func() (*CrmPusher, error) {
		if a.CRM == nil {
			return nil, httpErr(400, "CRM push is off on this server")
		}
		return a.CRM, nil
	}
	target := func(r *http.Request) (*CrmPusher, string, string, error) {
		p, err := pusher()
		if err != nil {
			return nil, "", "", err
		}
		id, object := r.PathValue("crm"), r.PathValue("object")
		return p, id, object, p.Resolve(id, object)
	}
	api("POST /crm/{crm}/{object}/import", func(w http.ResponseWriter, r *http.Request) error {
		p, id, object, err := target(r)
		if err != nil {
			return err
		}
		req, err := readImportRequest(r)
		if err != nil {
			return err
		}
		res, err := p.Import(r.Context(), id, object, req)
		if err != nil {
			return err
		}
		return WriteJSON(w, 201, res)
	})
	api("GET /crm/{crm}/properties/{object}", func(w http.ResponseWriter, r *http.Request) error {
		p, id, object, err := target(r)
		if err != nil {
			return err
		}
		props, err := p.ListProperties(r.Context(), id, object)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, map[string]any{"properties": props})
	})
	api("GET /tables/{id}/crm/{crm}/{object}", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		p, id, object, err := target(r)
		if err != nil {
			return err
		}
		cfg, err := p.Config(t.ID, id, object)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, cfg)
	})
	api("POST /tables/{id}/crm/{crm}/{object}/push", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		p, id, object, err := target(r)
		if err != nil {
			return err
		}
		req, err := readPushRequest(r)
		if err != nil {
			return err
		}
		push, err := p.Start(r.Context(), t.ID, id, object, req)
		if err != nil {
			return err
		}
		return WriteJSON(w, 202, push)
	})
	api("GET /crm/pushes/{pushId}", func(w http.ResponseWriter, r *http.Request) error {
		p, err := pusher()
		if err != nil {
			return err
		}
		push, err := p.GetPush(r.PathValue("pushId"))
		if err != nil {
			return err
		}
		if push == nil {
			return httpErr(404, "push not found")
		}
		return WriteJSON(w, 200, push)
	})
}
