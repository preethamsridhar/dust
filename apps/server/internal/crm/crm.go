// Package crm pushes table rows to CRMs (HubSpot, Salesforce).
package crm

import (
	"encoding/json"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// Objects a push can write.
var Objects = []string{"contacts", "companies"}

// Context is what a push needs: the token, an optional base URL (tests and proxies) and the HTTP
// plumbing shared with providers (Fetch, Timeout, Sleep).
type Context struct {
	core.ProviderContext
	Token   string
	BaseURL string
}

// Property is one CRM field a push can write.
type Property struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	// Type is the CRM's type (HubSpot: string, number, bool, date…; Salesforce: string, email, int, double…).
	Type string `json:"type"`
	// Salesforce only: longest text the field takes, and whether creates / updates may set it.
	MaxLength        *int  `json:"maxLength,omitempty"`
	Createable       *bool `json:"createable,omitempty"`
	Updateable       *bool `json:"updateable,omitempty"`
	RequiredOnCreate *bool `json:"requiredOnCreate,omitempty"`
	// Attio only: the attribute holds a list (email addresses, phone numbers, domains).
	Multiselect *bool `json:"multiselect,omitempty"`
}

// Prop is one property value: text for HubSpot, typed (string, float64, bool) for Salesforce.
type Prop struct {
	Name  string
	Value any
}

// Props are property values in their order; they marshal as a JSON object in that order.
type Props []Prop

// MarshalJSON writes the properties as an object, keeping their order.
func (p Props) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	for i, kv := range p {
		if i > 0 {
			b.WriteByte(',')
		}
		v, err := json.Marshal(kv.Value)
		if err != nil {
			return nil, err
		}
		b.WriteString(core.JSONString(kv.Name) + ":" + string(v))
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

// Get returns a property's value, or nil.
func (p Props) Get(name string) any {
	for _, kv := range p {
		if kv.Name == name {
			return kv.Value
		}
	}
	return nil
}

// With returns a copy with name set to v (replacing it in place, or added at the end).
func (p Props) With(name string, v any) Props {
	out := make(Props, 0, len(p)+1)
	set := false
	for _, kv := range p {
		if kv.Name == name {
			kv.Value, set = v, true
		}
		out = append(out, kv)
	}
	if !set {
		out = append(out, Prop{name, v})
	}
	return out
}

// Record is one row to push.
type Record struct {
	// Key is our row id; it comes back on the outcome.
	Key        string
	Properties Props
	// RemoteID is the CRM record this row was pushed to before, if any.
	RemoteID string
}

// Outcome is what happened to one record.
type Outcome struct {
	Key    string `json:"key"`
	Status string `json:"status"` // created, updated, failed, skipped
	ID     string `json:"id,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Error is a failure; a fatal one (bad token, missing scope) ends the whole push.
type Error struct {
	Message string
	Fatal   bool
}

func (e *Error) Error() string { return e.Message }

func text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		b, _ := json.Marshal(x)
		return core.JSNumber(string(b))
	}
	b, _ := json.Marshal(v)
	return string(b)
}
