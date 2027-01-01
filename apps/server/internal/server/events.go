package server

import (
	"encoding/json"
	"sync"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

// Event is a server -> browser live update for one table. Type is signal, push, send, cell, run or reload.
type Event struct {
	Type string
	// signal
	Signal *core.SignalItem
	// push
	Push *core.CrmPushSummary
	// send
	Send *SendState
	// crm_sync
	CrmSync *CrmSync
	// cell
	RowID string
	Cell  *core.Cell
	// cell, run
	ColumnID string
	// run
	Done, Total int
	// Credits and ByProvider are what this run has spent so far; RunID names it.
	Credits    float64
	ByProvider map[string]float64
	RunID      string
	Running    bool
	// Budget is the column's credit cap; Stopped is "budget" when the run ended on reaching it.
	Budget  float64
	Stopped string
	// reload: columns, rows or the table itself changed shape; fetch a fresh snapshot.
	Reason string
}

// MarshalJSON writes the fields of the event's type, as the web app reads them.
func (e Event) MarshalJSON() ([]byte, error) {
	switch e.Type {
	case "signal":
		return json.Marshal(struct {
			Type   string           `json:"type"`
			Signal *core.SignalItem `json:"signal"`
		}{e.Type, e.Signal})
	case "push":
		return json.Marshal(struct {
			Type string               `json:"type"`
			Push *core.CrmPushSummary `json:"push"`
		}{e.Type, e.Push})
	case "crm_sync":
		return json.Marshal(struct {
			Type    string   `json:"type"`
			CrmSync *CrmSync `json:"crmSync"`
		}{e.Type, e.CrmSync})
	case "send":
		return json.Marshal(struct {
			Type string     `json:"type"`
			Send *SendState `json:"send"`
		}{e.Type, e.Send})
	case "cell":
		return json.Marshal(struct {
			Type     string     `json:"type"`
			RowID    string     `json:"rowId"`
			ColumnID string     `json:"columnId"`
			Cell     *core.Cell `json:"cell"`
		}{e.Type, e.RowID, e.ColumnID, e.Cell})
	case "run":
		return json.Marshal(struct {
			Type       string             `json:"type"`
			ColumnID   string             `json:"columnId"`
			Done       int                `json:"done"`
			Total      int                `json:"total"`
			Running    bool               `json:"running"`
			RunID      string             `json:"runId,omitempty"`
			Credits    float64            `json:"credits"`
			ByProvider map[string]float64 `json:"byProvider,omitempty"`
			Budget     float64            `json:"budget,omitempty"`
			Stopped    string             `json:"stopped,omitempty"`
		}{e.Type, e.ColumnID, e.Done, e.Total, e.Running, e.RunID, e.Credits, e.ByProvider, e.Budget, e.Stopped})
	default:
		return json.Marshal(struct {
			Type   string `json:"type"`
			Reason string `json:"reason"`
		}{e.Type, e.Reason})
	}
}

// Reload is a reload event.
func Reload(reason string) Event { return Event{Type: "reload", Reason: reason} }

// EventBus fans each table's events out to its listeners.
type EventBus struct {
	mu        sync.Mutex
	next      int
	listeners map[string]map[int]func(Event)
}

// NewEventBus makes an empty bus.
func NewEventBus() *EventBus { return &EventBus{listeners: map[string]map[int]func(Event){}} }

// Subscribe listens to a table's events until the returned function is called.
func (b *EventBus) Subscribe(tableID string, fn func(Event)) func() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.next++
	id := b.next
	if b.listeners[tableID] == nil {
		b.listeners[tableID] = map[int]func(Event){}
	}
	b.listeners[tableID][id] = fn
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		delete(b.listeners[tableID], id)
		if len(b.listeners[tableID]) == 0 {
			delete(b.listeners, tableID)
		}
	}
}

// Emit calls every listener of the table, in the caller's goroutine.
func (b *EventBus) Emit(tableID string, e Event) {
	b.mu.Lock()
	fns := make([]func(Event), 0, len(b.listeners[tableID]))
	for _, fn := range b.listeners[tableID] {
		fns = append(fns, fn)
	}
	b.mu.Unlock()
	for _, fn := range fns {
		fn(e)
	}
}

// maxPendingEvents is the most events held for one live connection between sends.
const maxPendingEvents = 5000

// eventQueue holds a live connection's events until they're sent. Past maxPendingEvents (a browser
// that stopped reading) it holds one reload instead, so memory stays bounded and the page re-reads
// the table.
type eventQueue struct {
	mu     sync.Mutex
	events []Event
	full   bool
}

func (q *eventQueue) add(e Event) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.full {
		return
	}
	if len(q.events) >= maxPendingEvents {
		q.events, q.full = []Event{Reload("too many changes to send one by one")}, true
		return
	}
	q.events = append(q.events, e)
}

func (q *eventQueue) take() []Event {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := q.events
	q.events, q.full = nil, false
	return out
}
