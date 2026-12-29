package server

// Inbound webhooks: each table can have a URL that other tools POST rows to.
//
// The URL's own secret authenticates the sender, so the tool never needs DUST_TOKEN.
// Preferred: X-Dust-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256 of "<t>.<raw body>">,
// checked in constant time and refused when more than 5 minutes off (replays).
// For tools that can't sign, X-Dust-Secret: <secret> also works (weaker: the secret travels
// with every request, so anyone who sees one request can send more).

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// HookMaxBytes is the largest delivery body.
const HookMaxBytes = 1 << 20

const (
	hookTolerance = 5 * time.Minute
	oldSecretFor  = 24 * time.Hour
)

// InboundHooks manages each table's webhook.
type InboundHooks struct {
	Ops *Ops
	// Now is the clock (tests set it).
	Now func() time.Time
}

func (h *InboundHooks) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

func newHookSecret() string { return "whsec_" + base64.RawURLEncoding.EncodeToString(randomBytes(32)) }
func newHookID() string     { return "hk_" + hex.EncodeToString(randomBytes(16)) }

func equalBytes(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// Describe is what the settings dialog shows. Never includes the secret.
func (h *InboundHooks) Describe(tableID string) (map[string]any, error) {
	hook, err := h.Ops.Store.GetHook(tableID)
	if err != nil {
		return nil, err
	}
	if hook == nil {
		return map[string]any{"enabled": false}, nil
	}
	var previousUntil any
	if hook.OldSecretUntil != nil && *hook.OldSecretUntil > h.now().UnixMilli() {
		previousUntil = isoAt(time.UnixMilli(*hook.OldSecretUntil))
	}
	ds, err := h.Ops.Store.ListDeliveries(tableID)
	if err != nil {
		return nil, err
	}
	deliveries := make([]map[string]any, len(ds))
	for i, d := range ds {
		deliveries[i] = map[string]any{"id": d.ID, "at": isoAt(time.UnixMilli(d.At)), "status": d.Status, "added": d.Added, "updated": d.Updated, "error": d.Error, "deliveryId": d.DeliveryID}
	}
	secret := []rune(hook.Secret)
	return map[string]any{
		"enabled": true, "hookId": hook.HookID, "path": "/hooks/" + hook.HookID,
		"secretHint":          "whsec_…" + string(secret[max(0, len(secret)-4):]),
		"previousSecretUntil": previousUntil, "matchColumnId": hook.MatchColumnID, "addColumns": hook.AddColumns,
		"createdAt": hook.CreatedAt, "deliveries": deliveries,
	}, nil
}

// HookOptions are the settings a hook can be turned on or changed with; nil leaves one alone.
type HookOptions struct {
	// MatchColumnID: nil = unchanged, "" = no matching.
	MatchColumnID *string
	AddColumns    *bool
}

// Enable turns the hook on. created is false when it was already on; the secret is only in the
// answer when it was just made.
func (h *InboundHooks) Enable(tableID string, o HookOptions) (info map[string]any, created bool, err error) {
	existing, err := h.Ops.Store.GetHook(tableID)
	if err != nil {
		return nil, false, err
	}
	if existing != nil {
		info, err := h.Describe(tableID)
		return info, false, err
	}
	match := ""
	if o.MatchColumnID != nil {
		match = *o.MatchColumnID
	}
	m, err := h.checkMatch(tableID, match)
	if err != nil {
		return nil, false, err
	}
	hook := store.TableHook{TableID: tableID, HookID: newHookID(), Secret: newHookSecret(), MatchColumnID: m, AddColumns: o.AddColumns == nil || *o.AddColumns, CreatedAt: isoAt(h.now())}
	if err := h.Ops.Store.SaveHook(hook); err != nil {
		return nil, false, err
	}
	info, err = h.Describe(tableID)
	if err != nil {
		return nil, false, err
	}
	info["secret"] = hook.Secret
	return info, true, nil
}

// Update changes the match column or whether unknown fields add columns.
func (h *InboundHooks) Update(tableID string, o HookOptions) (map[string]any, error) {
	hook, err := h.require(tableID)
	if err != nil {
		return nil, err
	}
	if o.MatchColumnID != nil {
		if hook.MatchColumnID, err = h.checkMatch(tableID, *o.MatchColumnID); err != nil {
			return nil, err
		}
	}
	if o.AddColumns != nil {
		hook.AddColumns = *o.AddColumns
	}
	if err := h.Ops.Store.SaveHook(*hook); err != nil {
		return nil, err
	}
	return h.Describe(tableID)
}

// Rotate makes a new secret now; the old one keeps working for 24 hours so senders can switch.
func (h *InboundHooks) Rotate(tableID string) (map[string]any, error) {
	hook, err := h.require(tableID)
	if err != nil {
		return nil, err
	}
	old := hook.Secret
	until := h.now().Add(oldSecretFor).UnixMilli()
	hook.OldSecret, hook.OldSecretUntil, hook.Secret = &old, &until, newHookSecret()
	if err := h.Ops.Store.SaveHook(*hook); err != nil {
		return nil, err
	}
	info, err := h.Describe(tableID)
	if err != nil {
		return nil, err
	}
	info["secret"] = hook.Secret
	return info, nil
}

// Disable turns the hook off and forgets its log.
func (h *InboundHooks) Disable(tableID string) error { return h.Ops.Store.DeleteHook(tableID) }

var hookIDPattern = regexp.MustCompile(`^hk_[a-f0-9]{32}$`)

// Find looks up the hook for a delivery, before the body is read.
func (h *InboundHooks) Find(hookID string) (*store.TableHook, error) {
	if !hookIDPattern.MatchString(hookID) {
		return nil, httpErr(404, "no such webhook (it may have been turned off)")
	}
	hook, err := h.Ops.Store.FindHook(hookID)
	if err != nil {
		return nil, err
	}
	if hook == nil {
		return nil, httpErr(404, "no such webhook (it may have been turned off)")
	}
	return hook, nil
}

// DeliveryHeaders are the headers a delivery is checked with.
type DeliveryHeaders struct{ Signature, Secret, DeliveryID string }

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// Deliver checks and applies one delivery. Every outcome, refused ones included, goes in the
// table's delivery log, so people can see why a sender isn't getting through. The answer is
// {"duplicate": true} for a repeated delivery id, else what was added and updated.
func (h *InboundHooks) Deliver(hook *store.TableHook, raw []byte, hd DeliveryHeaders) (any, error) {
	at := h.now()
	var deliveryID *string
	if id := clip(strings.TrimSpace(hd.DeliveryID), 200); id != "" {
		deliveryID = &id
	}
	logIt := func(status int, added, updated int, msg string) {
		var e *string
		if msg != "" {
			e = &msg
		}
		_ = h.Ops.Store.LogDelivery(hook.TableID, store.HookDelivery{At: at.UnixMilli(), Status: status, Added: added, Updated: updated, Error: e, DeliveryID: deliveryID})
	}
	out, err := func() (any, error) {
		if err := h.authenticate(hook, raw, hd, at); err != nil {
			return nil, err
		}
		root, err := core.ParseJSON(raw)
		if err != nil {
			return nil, httpErr(400, "the body is not valid JSON")
		}
		rows, err := core.WebhookRowsFrom(root)
		if err != nil {
			return nil, httpErr(400, "%s", err.Error())
		}
		if deliveryID != nil {
			first, err := h.Ops.Store.MarkDelivery(hook.TableID, *deliveryID, at.UnixMilli())
			if err != nil {
				return nil, err
			}
			if !first {
				logIt(200, 0, 0, "duplicate delivery, skipped")
				return map[string]bool{"duplicate": true}, nil
			}
		}
		res, err := h.Ops.UpsertRows(hook.TableID, rows, UpsertOptions{MatchColumnID: deref(hook.MatchColumnID), AddColumns: hook.AddColumns, Provider: "webhook", Reason: "webhook"})
		if err != nil {
			return nil, err
		}
		logIt(202, res.Added, res.Updated, "")
		return map[string]any{"added": res.Added, "updated": res.Updated, "columnsAdded": res.ColumnsAdded, "ignored": res.Ignored}, nil
	}()
	var he *HTTPError
	if errors.As(err, &he) {
		logIt(he.Status, 0, 0, he.Message)
	}
	return out, err
}

// Refuse logs a delivery refused before it could be read (too large).
func (h *InboundHooks) Refuse(hook *store.TableHook, status int, msg, deliveryID string) {
	var id *string
	if d := clip(deliveryID, 200); d != "" {
		id = &d
	}
	_ = h.Ops.Store.LogDelivery(hook.TableID, store.HookDelivery{At: h.now().UnixMilli(), Status: status, Error: &msg, DeliveryID: id})
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (h *InboundHooks) authenticate(hook *store.TableHook, raw []byte, hd DeliveryHeaders, now time.Time) error {
	secrets := []string{hook.Secret}
	if hook.OldSecret != nil && hook.OldSecretUntil != nil && *hook.OldSecretUntil > now.UnixMilli() {
		secrets = append(secrets, *hook.OldSecret)
	}
	if hd.Signature != "" {
		parts := map[string][]string{}
		for _, piece := range strings.Split(hd.Signature, ",") {
			k, v, ok := strings.Cut(strings.TrimSpace(piece), "=")
			if k != "" && ok {
				parts[k] = append(parts[k], v)
			}
		}
		var ts int64
		var err error = errors.New("missing")
		if len(parts["t"]) > 0 {
			ts, err = strconv.ParseInt(parts["t"][0], 10, 64)
		}
		sigs := parts["v1"]
		if err != nil || len(sigs) == 0 {
			return httpErr(401, "X-Dust-Signature must look like t=<unix seconds>,v1=<hex>")
		}
		if d := now.Sub(time.Unix(ts, 0)); d > hookTolerance || d < -hookTolerance {
			return httpErr(401, "signature timestamp is too old (or too far ahead); allowed: 5 minutes")
		}
		for _, s := range secrets {
			mac := hmac.New(sha256.New, []byte(s))
			mac.Write([]byte(strconv.FormatInt(ts, 10) + "."))
			mac.Write(raw)
			want := hex.EncodeToString(mac.Sum(nil))
			for _, sig := range sigs {
				if equalBytes(sig, want) {
					return nil
				}
			}
		}
		return httpErr(401, "signature doesn't match the body (wrong secret, or the body changed on the way)")
	}
	if hd.Secret != "" {
		for _, s := range secrets {
			if equalBytes(hd.Secret, s) {
				return nil
			}
		}
		return httpErr(401, "X-Dust-Secret doesn't match this webhook's secret")
	}
	return httpErr(401, "no signature: send X-Dust-Signature (or X-Dust-Secret)")
}

func (h *InboundHooks) require(tableID string) (*store.TableHook, error) {
	hook, err := h.Ops.Store.GetHook(tableID)
	if err != nil {
		return nil, err
	}
	if hook == nil {
		return nil, httpErr(404, "the webhook is off for this table")
	}
	return hook, nil
}

func (h *InboundHooks) checkMatch(tableID, colID string) (*string, error) {
	if colID == "" {
		return nil, nil
	}
	col, err := h.Ops.Store.GetColumn(colID)
	if err != nil {
		return nil, err
	}
	if col == nil || col.TableID != tableID {
		return nil, httpErr(400, "match column not found in this table")
	}
	if col.Config.Type == "formula" {
		return nil, httpErr(400, "%s is a formula column: its values are computed, so rows can't be matched on it", col.Name)
	}
	return &col.ID, nil
}

// hookOptions reads {matchColumnId?, addColumns?} from a request body (empty is fine).
func hookOptions(r *http.Request) (HookOptions, error) {
	body, err := ReadJSON(r, true)
	if err != nil {
		return HookOptions{}, err
	}
	var o HookOptions
	if v, ok := body["matchColumnId"]; ok {
		switch m := v.(type) {
		case nil:
			empty := ""
			o.MatchColumnID = &empty
		case string:
			o.MatchColumnID = &m
		default:
			return o, httpErr(400, "matchColumnId must be a column id or null")
		}
	}
	if v, ok := body["addColumns"]; ok {
		b, isBool := v.(bool)
		if !isBool {
			return o, httpErr(400, "addColumns must be true or false")
		}
		o.AddColumns = &b
	}
	return o, nil
}

// hookRoutes mounts /api/tables/{id}/hook... and the public POST /hooks/{hookId}.
func (a *app) hookRoutes(mux *http.ServeMux, api func(string, Handler)) {
	hooks := func() (*InboundHooks, error) {
		if a.Hooks == nil {
			return nil, httpErr(400, "inbound webhooks are off on this server")
		}
		return a.Hooks, nil
	}
	withTable := func(fn func(h *InboundHooks, tableID string, w http.ResponseWriter, r *http.Request) error) Handler {
		return func(w http.ResponseWriter, r *http.Request) error {
			h, err := hooks()
			if err != nil {
				return err
			}
			t, err := a.table(r.PathValue("id"))
			if err != nil {
				return err
			}
			return fn(h, t.ID, w, r)
		}
	}
	api("GET /tables/{id}/hook", withTable(func(h *InboundHooks, id string, w http.ResponseWriter, r *http.Request) error {
		info, err := h.Describe(id)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, info)
	}))
	api("POST /tables/{id}/hook", withTable(func(h *InboundHooks, id string, w http.ResponseWriter, r *http.Request) error {
		o, err := hookOptions(r)
		if err != nil {
			return err
		}
		info, created, err := h.Enable(id, o)
		if err != nil {
			return err
		}
		status := 200
		if created {
			status = 201
		}
		return WriteJSON(w, status, info)
	}))
	api("PATCH /tables/{id}/hook", withTable(func(h *InboundHooks, id string, w http.ResponseWriter, r *http.Request) error {
		o, err := hookOptions(r)
		if err != nil {
			return err
		}
		info, err := h.Update(id, o)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, info)
	}))
	api("POST /tables/{id}/hook/rotate", withTable(func(h *InboundHooks, id string, w http.ResponseWriter, r *http.Request) error {
		info, err := h.Rotate(id)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, info)
	}))
	api("DELETE /tables/{id}/hook", withTable(func(h *InboundHooks, id string, w http.ResponseWriter, r *http.Request) error {
		if err := h.Disable(id); err != nil {
			return err
		}
		return noContent(w)
	}))

	// Outside /api: the hook's own secret is the auth, so senders never hold DUST_TOKEN.
	mux.HandleFunc("POST /hooks/{hookId}", serve(func(w http.ResponseWriter, r *http.Request) error {
		h, err := hooks()
		if err != nil {
			return err
		}
		hook, err := h.Find(r.PathValue("hookId"))
		if err != nil {
			return err
		}
		deliveryID := r.Header.Get("X-Dust-Delivery")
		// Stops reading at 1 MB, chunked bodies included.
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, HookMaxBytes))
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				h.Refuse(hook, 413, "body over 1 MB", deliveryID)
				return httpErr(413, "body over 1 MB; send fewer rows per request")
			}
			return err
		}
		out, err := h.Deliver(hook, raw, DeliveryHeaders{Signature: r.Header.Get("X-Dust-Signature"), Secret: r.Header.Get("X-Dust-Secret"), DeliveryID: deliveryID})
		if err != nil {
			return err
		}
		status := 202
		if _, dup := out.(map[string]bool); dup {
			status = 200
		}
		return WriteJSON(w, status, out)
	}))
}
