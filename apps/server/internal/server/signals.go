package server

// Signals: a scheduled re-run changed a value in a way the column's rule cares about. Each one is
// stored for the feed, sent live to open tabs, and posted to the signal webhook (Slack, Zapier, a
// CRM...) when one is set.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// SignalHub records signals and posts them to the webhook.
type SignalHub struct {
	Store       *store.Store
	Bus         *EventBus
	Settings    *Settings
	Fetch       func(req *http.Request) (*http.Response, error)
	ResolveHost func(ctx context.Context, host string) ([]string, error)
	Timeout     time.Duration
	// Champions adds people who changed jobs at their new company (nil: off).
	Champions *ChampionTracker

	// Deliveries go out one at a time, in order, so a big re-run can't flood the webhook.
	once  sync.Once
	queue chan func()
	wg    sync.WaitGroup
}

func (h *SignalHub) start() {
	h.once.Do(func() {
		h.queue = make(chan func(), 10_000)
		go func() {
			for fn := range h.queue {
				safely("signal delivery", fn)
				h.wg.Done()
			}
		}()
	})
}

// Record stores a signal, sends it to open tabs and queues the webhook delivery.
func (h *SignalHub) Record(in SignalInput) {
	id, err := h.Store.AddSignal(store.NewSignal{TableID: in.TableID, ColumnID: in.ColumnID, RowID: in.RowID, Previous: in.Previous, Value: in.Value, At: in.At})
	if err != nil {
		log.Printf("saving signal: %v", err)
		return
	}
	items, err := h.Store.ListSignals(store.SignalQuery{ID: id})
	if err != nil || len(items) == 0 {
		return
	}
	item := items[0]
	h.Bus.Emit(in.TableID, Event{Type: "signal", Signal: &item})
	if h.Champions != nil {
		// In the background: a weekly re-run with many moves shouldn't wait on each one.
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			safely("champion tracking", func() {
				if _, err := h.Champions.Track(in); err != nil {
					log.Printf("champion tracking: %v", err)
				}
			})
		}()
	}
	target := h.Settings.SignalWebhook()
	if target == "" {
		return
	}
	h.start()
	h.wg.Add(1)
	h.queue <- func() {
		if err := h.Store.SetSignalDelivery(id, h.deliver(target, item)); err != nil {
			log.Printf("saving signal delivery: %v", err)
		}
	}
}

// Flush waits for every queued webhook delivery (tests and shutdown).
func (h *SignalHub) Flush() { h.wg.Wait() }

func (h *SignalHub) deliver(target string, s core.SignalItem) string {
	u, err := url.Parse(target)
	if err != nil {
		return "failed: Invalid URL"
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "failed: webhook must be http(s)"
	}
	timeout := h.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	pc := &core.ProviderContext{Fetch: h.Fetch, ResolveHost: h.ResolveHost}
	if pc.ResolveHost == nil {
		pc.ResolveHost = core.DNSResolveHost
	}
	if !core.IsSafeHost(ctx, pc, u.Hostname()) {
		return "failed: refusing to call a private or local address"
	}
	change := "now " + s.Value
	if s.Previous != "" {
		change = s.Previous + " → " + s.Value
	}
	payload := struct {
		// "text" makes Slack, Discord-compatible and Teams-style incoming webhooks work as-is.
		Text   string `json:"text"`
		Signal struct {
			ID       string `json:"id"`
			Table    string `json:"table"`
			TableID  string `json:"tableId"`
			Column   string `json:"column"`
			ColumnID string `json:"columnId"`
			Row      string `json:"row"`
			RowID    string `json:"rowId"`
			Previous string `json:"previous"`
			Value    string `json:"value"`
			At       string `json:"at"`
		} `json:"signal"`
	}{Text: "Signal: " + s.RowLabel + ". " + s.ColumnName + ": " + change + " (" + s.TableName + ")"}
	p := &payload.Signal
	p.ID, p.Table, p.TableID, p.Column, p.ColumnID = s.ID, s.TableName, s.TableID, s.ColumnName, s.ColumnID
	p.Row, p.RowID, p.Previous, p.Value, p.At = s.RowLabel, s.RowID, s.Previous, s.Value, s.At
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(bytes.TrimRight(body.Bytes(), "\n")))
	if err != nil {
		return "failed: " + err.Error()
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "dust-signals/0.1")
	// A redirect could point anywhere; Do never follows one.
	res, err := pc.DoPublic(req)
	if err != nil {
		return "failed: " + u.Host + ": " + core.NetErrorText(err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	res.Body.Close()
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return "sent"
	}
	return "failed: HTTP " + strconv.Itoa(res.StatusCode)
}
