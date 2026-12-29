package crm

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// Push table rows to Salesforce as Leads, Contacts or Accounts.
//
// Auth: OAuth 2.0 client credentials. An admin creates an External Client App, enables the client
// credentials flow with the `api` scope and picks a Run As user; Dust posts the consumer key and
// secret to <My Domain>/services/oauth2/token and gets { access_token, instance_url }. The answer
// has no expiry, so a 401 means "log in again", once.
//
// Writes go through sObject Collections (POST/PATCH /composite/sobjects, up to 200 records,
// allOrNone false, one { id, success, errors[] } result per record, in order).
//
// Leads and Contacts are matched by Email (converted Leads are left alone: Salesforce won't update
// them). Accounts are matched by the record ID from the last push, else by Website domain.

// SalesforceObjects are the objects a push can write, and SObject their Salesforce names.
var (
	SalesforceObjects = []string{"leads", "contacts", "accounts"}
	SObject           = map[string]string{"leads": "Lead", "contacts": "Contact", "accounts": "Account"}
)

const (
	// SalesforceBatch is the sObject Collections limit.
	SalesforceBatch = 200
	// SalesforceVersion is the REST API version used.
	SalesforceVersion = "v66.0"
	queryChunk        = 100
)

var (
	recordID = regexp.MustCompile(`^[a-zA-Z0-9]{15}(?:[a-zA-Z0-9]{3})?$`)
	// gone are errors that mean "the record we remembered is gone": match it again instead.
	gone = map[string]bool{"ENTITY_IS_DELETED": true, "INVALID_CROSS_REFERENCE_KEY": true, "INVALID_ID_FIELD": true, "NOT_FOUND": true, "MALFORMED_ID": true}
	// sfHost matches Salesforce's own hosts. The client secret and token are only sent to one of these.
	sfHost      = regexp.MustCompile(`(?i)(^|\.)(salesforce\.com|force\.com|salesforce\.mil|sfcrmproducts\.cn)$`)
	lightning   = regexp.MustCompile(`(?i)\.lightning\.force\.com$`)
	schemeStart = regexp.MustCompile(`(?i)^https?://`)
)

// SalesforceCredentials are the org's My Domain URL and the External Client App's key and secret.
type SalesforceCredentials struct {
	Domain       string
	ClientID     string
	ClientSecret string
}

// SalesforceSession is kept between calls by the caller, so a push logs in once.
type SalesforceSession struct {
	Token       string
	InstanceURL string
}

// SalesforceContext is what a Salesforce call needs.
type SalesforceContext struct {
	core.ProviderContext
	Credentials SalesforceCredentials
	Session     *SalesforceSession
	// AllowAnyHost skips the Salesforce-host check (tests only: a stand-in on localhost).
	AllowAnyHost bool
}

const badDomain = "Enter your Salesforce My Domain URL, like https://acme.my.salesforce.com"

// SalesforceDomain normalizes what people paste ("acme.my.salesforce.com/",
// "https://acme.lightning.force.com") and refuses anything that isn't Salesforce.
func SalesforceDomain(input string, allowAnyHost bool) (string, error) {
	raw := strings.TrimSpace(input)
	if !schemeStart.MatchString(raw) {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", &Error{Message: badDomain, Fatal: true}
	}
	if allowAnyHost {
		return u.Scheme + "://" + u.Host, nil
	}
	if u.Scheme != "https" || !sfHost.MatchString(u.Hostname()) {
		return "", &Error{Message: badDomain, Fatal: true}
	}
	// The Lightning address people copy from the browser isn't where the API lives.
	return "https://" + lightning.ReplaceAllString(u.Hostname(), ".my.salesforce.com"), nil
}

func sfLogin(ctx context.Context, c *SalesforceContext) error {
	cr := c.Credentials
	if cr.Domain == "" || cr.ClientID == "" || cr.ClientSecret == "" {
		return &Error{Message: "Add the Salesforce My Domain URL, consumer key and consumer secret in Settings first.", Fatal: true}
	}
	base, err := SalesforceDomain(cr.Domain, c.AllowAnyHost)
	if err != nil {
		return err
	}
	res, err := core.GetJSON(ctx, &c.ProviderContext, core.Request{Method: "POST", URL: base + "/services/oauth2/token",
		Header:  map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
		RawBody: core.Query("grant_type", "client_credentials", "client_id", cr.ClientID, "client_secret", cr.ClientSecret)}, 400, 401, 403, 404)
	if err != nil {
		return &Error{Message: "Salesforce login: " + err.Error(), Fatal: true}
	}
	b := res.Body
	token, instance := str(b.Get("access_token")), str(b.Get("instance_url"))
	if res.Status >= 400 || token == "" || instance == "" {
		code := str(b.Get("error"))
		why := str(b.Get("error_description"))
		if why == "" {
			why = code
		}
		if why == "" {
			why = fmt.Sprintf("HTTP %d", res.Status)
		}
		lw := strings.ToLower(why)
		switch {
		case code == "invalid_client" || code == "invalid_client_id":
			return &Error{Message: "Salesforce rejected the consumer key or secret (" + why + "). Check them in Settings.", Fatal: true}
		case strings.Contains(lw, "client credentials") || regexp.MustCompile(`run.?as`).MatchString(lw):
			return &Error{Message: "Salesforce: " + why + ". In the External Client App's policies, turn on the client credentials flow and pick a Run As user.", Fatal: true}
		case res.Status == 404:
			return &Error{Message: "No Salesforce org at that My Domain URL. Check it in Settings.", Fatal: true}
		}
		return &Error{Message: "Salesforce login failed: " + why, Fatal: true}
	}
	inst, err := SalesforceDomain(instance, c.AllowAnyHost)
	if err != nil {
		return err
	}
	c.Session.Token, c.Session.InstanceURL = token, inst
	return nil
}

// firstError is the first error of an answer (Salesforce sends a list; some endpoints an object).
func firstError(b *core.JNode) (message, code string) {
	if b != nil && b.Kind == 'a' {
		if len(b.Vals) == 0 {
			return "", ""
		}
		b = b.Vals[0]
	}
	return str(b.Get("message")), str(b.Get("errorCode"))
}

// sfCall calls the REST API: logs in when needed (again once on a 401), retries 429/5xx/timeouts.
func sfCall(ctx context.Context, c *SalesforceContext, method, path string, payload any) (core.JSONResponse, error) {
	if c.Session == nil {
		c.Session = &SalesforceSession{}
	}
	if c.Session.Token == "" {
		if err := sfLogin(ctx, c); err != nil {
			return core.JSONResponse{}, err
		}
	}
	relogged := false
	for attempt := 0; ; attempt++ {
		u := c.Session.InstanceURL + "/services/data/" + SalesforceVersion + path
		if strings.HasPrefix(path, "/services/") {
			u = c.Session.InstanceURL + path
		}
		res, err := core.GetJSON(ctx, &c.ProviderContext, core.Request{Method: method, URL: u, Body: payload,
			Header: map[string]string{"Authorization": "Bearer " + c.Session.Token, "Accept": "application/json"}}, 400, 401, 403, 404)
		if err != nil {
			var pe *core.ProviderError
			if errors.As(err, &pe) && pe.Retryable && attempt < 3 && ctx.Err() == nil {
				wait := pe.RetryAfter
				if wait == 0 {
					wait = time.Duration(math.Pow(2, float64(attempt))) * time.Second
				}
				core.Pause(ctx, &c.ProviderContext, wait)
				continue
			}
			return res, &Error{Message: "Salesforce: " + err.Error()}
		}
		switch res.Status {
		case 401:
			if relogged {
				return res, &Error{Message: "Salesforce keeps rejecting the session. Check the External Client App and its Run As user.", Fatal: true}
			}
			relogged = true
			c.Session.Token = ""
			if err := sfLogin(ctx, c); err != nil {
				return res, err
			}
			continue
		case 403:
			msg, code := firstError(res.Body)
			if code == "REQUEST_LIMIT_EXCEEDED" {
				return res, &Error{Message: "Your Salesforce org has used its API requests for the day. Try again later.", Fatal: true}
			}
			why := msg
			if why == "" {
				why = code
			}
			if why == "" {
				why = "forbidden"
			}
			return res, &Error{Message: "Salesforce refused (" + why + "). The Run As user needs API access and permission to edit this object.", Fatal: true}
		}
		return res, nil
	}
}

func apiFailure(res core.JSONResponse) *Error {
	msg, _ := firstError(res.Body)
	if msg == "" {
		msg = fmt.Sprintf("HTTP %d", res.Status)
	}
	return &Error{Message: "Salesforce: " + msg}
}

var skipTypes = map[string]bool{"id": true, "address": true, "location": true, "base64": true, "anyType": true, "complexvalue": true, "encryptedstring": true}

func bp(b bool) *bool { return &b }

// SalesforceFields lists the fields the Run As user can write, with what's needed to create a record.
func SalesforceFields(ctx context.Context, c *SalesforceContext, object string) ([]Property, error) {
	res, err := sfCall(ctx, c, "GET", "/sobjects/"+SObject[object]+"/describe", nil)
	if err != nil {
		return nil, err
	}
	if res.Status >= 400 {
		return nil, apiFailure(res)
	}
	out := []Property{}
	if l := res.Body.Get("fields"); l != nil && l.Kind == 'a' {
		for _, f := range l.Vals {
			name, typ := str(f.Get("name")), str(f.Get("type"))
			createable, updateable := isTrue(f.Get("createable")), isTrue(f.Get("updateable"))
			if name == "" || !(createable || updateable) || isTrue(f.Get("calculated")) || isTrue(f.Get("autoNumber")) || skipTypes[typ] {
				continue
			}
			label := str(f.Get("label"))
			if label == "" {
				label = name
			}
			if typ == "" {
				typ = "string"
			}
			p := Property{Name: name, Label: label, Type: typ, Createable: bp(createable), Updateable: bp(updateable),
				RequiredOnCreate: bp(createable && f.Get("nillable") != nil && f.Get("nillable").Kind == 'f' && !isTrue(f.Get("defaultedOnCreate")) && typ != "boolean")}
			if n, err := strconv.Atoi(string(rawOf(f.Get("length")))); err == nil && n > 0 {
				p.MaxLength = &n
			}
			out = append(out, p)
		}
	}
	return out, nil
}

func rawOf(n *core.JNode) []byte {
	if n == nil || n.Kind != 'n' {
		return nil
	}
	return n.Raw
}

var (
	numberChars = regexp.MustCompile(`[\s,$€£¥%]`)
	numberText  = regexp.MustCompile(`(?i)^[-+]?(\d+\.?\d*|\.\d+)(e[-+]?\d+)?$`)
	dateOnly    = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

func sfNumber(raw string) (float64, bool) {
	c := numberChars.ReplaceAllString(raw, "")
	if !numberText.MatchString(c) {
		return 0, false
	}
	f, err := strconv.ParseFloat(c, 64)
	return f, err == nil
}

// ToSalesforceValue is a cell value as Salesforce takes it for a field (string, float64 or bool),
// or nil to leave the field out.
func ToSalesforceValue(typ string, maxLength int, raw string) any {
	v := strings.TrimSpace(raw)
	if v == "" {
		return nil
	}
	switch typ {
	case "boolean":
		switch strings.ToLower(v) {
		case "true", "yes", "y", "1":
			return true
		case "false", "no", "n", "0":
			return false
		}
		return nil
	case "int":
		if n, ok := sfNumber(v); ok {
			return math.Floor(n + 0.5)
		}
		return nil
	case "double", "currency", "percent":
		if n, ok := sfNumber(v); ok {
			return n
		}
		return nil
	case "date":
		if m := datePrefix.FindStringSubmatch(v); m != nil {
			return m[1]
		}
		return nil
	case "datetime":
		if dateOnly.MatchString(v) {
			return v + "T00:00:00.000Z"
		}
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", time.RFC1123, time.RFC1123Z} {
			if t, err := time.Parse(layout, v); err == nil {
				return t.UTC().Format("2006-01-02T15:04:05.000Z")
			}
		}
		return nil
	case "email":
		if hsEmail.MatchString(v) {
			return strings.ToLower(v)
		}
		return nil
	case "reference":
		if recordID.MatchString(v) {
			return v
		}
		return nil
	}
	if maxLength > 0 {
		if r := []rune(v); len(r) > maxLength {
			return string(r[:maxLength])
		}
	}
	return v
}

// soql is a SOQL string literal; soqlLike also escapes LIKE's wildcards.
func soql(s string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), "'", `\'`) + "'"
}

func soqlLike(s string) string {
	return strings.NewReplacer("%", `\%`, "_", `\_`).Replace(soql(s))
}

func sfQuery(ctx context.Context, c *SalesforceContext, q string) ([]*core.JNode, error) {
	var out []*core.JNode
	path := "/query?q=" + core.EncodeURIComponent(q)
	for {
		res, err := sfCall(ctx, c, "GET", path, nil)
		if err != nil {
			return nil, err
		}
		if res.Status >= 400 {
			return nil, apiFailure(res)
		}
		if l := res.Body.Get("records"); l != nil && l.Kind == 'a' {
			out = append(out, l.Vals...)
		}
		next := str(res.Body.Get("nextRecordsUrl"))
		if d := res.Body.Get("done"); !(d != nil && d.Kind == 'f') || next == "" {
			return out, nil
		}
		path = next
	}
}

func describeErrors(errs *core.JNode) string {
	var parts []string
	if errs != nil && errs.Kind == 'a' {
		for _, e := range errs.Vals {
			msg, code := str(e.Get("message")), str(e.Get("statusCode"))
			if code == "DUPLICATES_DETECTED" {
				if msg == "" {
					msg = "duplicate"
				}
				parts = append(parts, "Salesforce's duplicate rules blocked it: "+msg)
				continue
			}
			s := msg
			if s == "" {
				s = code
			}
			if s == "" {
				s = "error"
			}
			if f := e.Get("fields"); f != nil && f.Kind == 'a' && len(f.Vals) > 0 {
				var names []string
				for _, n := range f.Vals {
					names = append(names, n.Text())
				}
				s += " (" + strings.Join(names, ", ") + ")"
			}
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return "Salesforce didn't say why"
	}
	return strings.Join(parts, "; ")
}

type sfItem struct {
	rec    Record
	id     string
	fields Props
}

// SalesforcePush pushes records; one outcome per record. fields comes from SalesforceFields: which
// fields can be written on create and update, and which are required. It returns an error only
// when the whole push can't go on.
func SalesforcePush(ctx context.Context, c *SalesforceContext, object string, records []Record, fields []Property, onProgress func(done int)) ([]Outcome, error) {
	typ := SObject[object]
	byName := map[string]Property{}
	var required []Property
	for _, f := range fields {
		byName[f.Name] = f
		if f.RequiredOnCreate != nil && *f.RequiredOnCreate {
			required = append(required, f)
		}
	}
	outcomes := map[string]Outcome{}
	done := 0
	progress := func(n int) {
		done += n
		if onProgress != nil {
			onProgress(done)
		}
	}
	finish := func(o Outcome) { outcomes[o.Key] = o }
	writable := func(p Props, create bool) Props {
		out := Props{}
		for _, kv := range p {
			f, ok := byName[kv.Name]
			if !ok {
				continue
			}
			allowed := f.Updateable == nil || *f.Updateable
			if create {
				allowed = f.Createable == nil || *f.Createable
			}
			if allowed {
				out = append(out, kv)
			}
		}
		return out
	}
	type goneRec struct{ rec Record }
	send := func(create bool, batch []sfItem) ([]goneRec, error) {
		var lost []goneRec
		method, status := "PATCH", "updated"
		if create {
			method, status = "POST", "created"
		}
		for i := 0; i < len(batch); i += SalesforceBatch {
			chunk := batch[i:min(i+SalesforceBatch, len(batch))]
			recs := make([]Props, len(chunk))
			for j, b := range chunk {
				p := Props{{"attributes", map[string]string{"type": typ}}}
				if !create {
					p = append(p, Prop{"Id", b.id})
				}
				recs[j] = append(p, b.fields...)
			}
			res, err := sfCall(ctx, c, method, "/composite/sobjects", struct {
				AllOrNone bool    `json:"allOrNone"`
				Records   []Props `json:"records"`
			}{false, recs})
			if err != nil {
				var ce *Error
				if errors.As(err, &ce) && ce.Fatal {
					return nil, err
				}
				for _, b := range chunk {
					finish(Outcome{Key: b.rec.Key, Status: "failed", Error: err.Error()})
				}
				progress(len(chunk))
				continue
			}
			if res.Status >= 400 || res.Body == nil || res.Body.Kind != 'a' || len(res.Body.Vals) != len(chunk) {
				why := apiFailure(res).Message
				for _, b := range chunk {
					finish(Outcome{Key: b.rec.Key, Status: "failed", Error: why})
				}
				progress(len(chunk))
				continue
			}
			lostHere := 0
			for j, b := range chunk {
				r := res.Body.Vals[j]
				if id := str(r.Get("id")); isTrue(r.Get("success")) && id != "" {
					finish(Outcome{Key: b.rec.Key, Status: status, ID: id})
					continue
				}
				isGone := false
				if errs := r.Get("errors"); errs != nil && errs.Kind == 'a' {
					for _, e := range errs.Vals {
						isGone = isGone || gone[str(e.Get("statusCode"))]
					}
				}
				if !create && b.rec.RemoteID != "" && isGone {
					lost = append(lost, goneRec{b.rec})
					lostHere++
					continue
				}
				finish(Outcome{Key: b.rec.Key, Status: "failed", Error: describeErrors(r.Get("errors"))})
			}
			progress(len(chunk) - lostHere)
		}
		return lost, nil
	}

	// 1. Rows pushed before: update the same record.
	var linked []sfItem
	var rest []Record
	for _, r := range records {
		if r.RemoteID != "" && recordID.MatchString(r.RemoteID) {
			linked = append(linked, sfItem{rec: r, id: r.RemoteID, fields: writable(r.Properties, false)})
		} else {
			rest = append(rest, r)
		}
	}
	lost, err := send(false, linked)
	if err != nil {
		return nil, err
	}
	// A remembered record that's gone gets matched again by its key.
	for _, g := range lost {
		r := g.rec
		r.RemoteID = ""
		rest = append(rest, r)
	}

	// 2. Everyone else: find by Email (Website domain for Accounts), then update or create.
	accounts := object == "accounts"
	keyField, what := "Email", "email"
	if accounts {
		keyField, what = "Website", "website"
	}
	keyOf := func(r Record) string {
		v, ok := r.Properties.Get(keyField).(string)
		if !ok {
			return ""
		}
		if accounts {
			return core.ExtractDomain(v)
		}
		e := strings.ToLower(strings.TrimSpace(v))
		if !hsEmail.MatchString(e) {
			return ""
		}
		return e
	}
	keyed := map[string]Record{}
	var keys []string
	for _, r := range rest {
		k := keyOf(r)
		switch {
		case k == "":
			finish(Outcome{Key: r.Key, Status: "skipped", Error: "no " + what})
		case keyed[k].Key != "":
			finish(Outcome{Key: r.Key, Status: "skipped", Error: "same " + what + " as another row in this push"})
		default:
			keyed[k] = r
			keys = append(keys, k)
		}
	}
	progress(len(rest) - len(keys))

	found := map[string]string{}
	chunkSize := queryChunk
	if accounts {
		chunkSize = 50
	}
	for i := 0; i < len(keys); i += chunkSize {
		part := keys[i:min(i+chunkSize, len(keys))]
		var q string
		if accounts {
			var ors []string
			for _, d := range part {
				lit := soqlLike(d)
				ors = append(ors, "Website LIKE '%"+lit[1:len(lit)-1]+"%'")
			}
			q = "SELECT Id, Website FROM Account WHERE " + strings.Join(ors, " OR ") + " ORDER BY CreatedDate ASC"
		} else {
			lits := make([]string, len(part))
			for j, e := range part {
				lits[j] = soql(e)
			}
			conv := ""
			if object == "leads" {
				conv = "IsConverted = false AND "
			}
			q = "SELECT Id, Email FROM " + typ + " WHERE " + conv + "Email IN (" + strings.Join(lits, ", ") + ") ORDER BY CreatedDate ASC"
		}
		rows, err := sfQuery(ctx, c, q)
		if err != nil {
			return nil, err
		}
		for _, rec := range rows {
			k := strings.ToLower(strings.TrimSpace(str(rec.Get("Email"))))
			if accounts {
				k = core.ExtractDomain(str(rec.Get("Website")))
			}
			// The LIKE is loose (acme.example also matches notacme.example): keep exact domains only, oldest first.
			if id := str(rec.Get("Id")); id != "" && k != "" && keyed[k].Key != "" && found[k] == "" {
				found[k] = id
			}
		}
	}

	var updates, creates []sfItem
	for _, k := range keys {
		rec := keyed[k]
		if id := found[k]; id != "" {
			updates = append(updates, sfItem{rec: rec, id: id, fields: writable(rec.Properties, false)})
			continue
		}
		var missing []string
		for _, f := range required {
			if rec.Properties.Get(f.Name) == nil {
				missing = append(missing, f.Label)
			}
		}
		if len(missing) > 0 {
			finish(Outcome{Key: rec.Key, Status: "skipped", Error: "no " + strings.Join(missing, ", ") + " (needed to create a " + typ + ")"})
			progress(1)
			continue
		}
		creates = append(creates, sfItem{rec: rec, fields: writable(rec.Properties, true)})
	}
	if _, err := send(false, updates); err != nil {
		return nil, err
	}
	if _, err := send(true, creates); err != nil {
		return nil, err
	}
	out := make([]Outcome, len(records))
	for i, r := range records {
		o, ok := outcomes[r.Key]
		if !ok {
			o = Outcome{Key: r.Key, Status: "failed", Error: "not pushed"}
		}
		out[i] = o
	}
	return out, nil
}
