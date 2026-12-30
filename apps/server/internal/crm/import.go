package crm

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// Pulled is one CRM record read for an import: its record ID and the fields asked for, as text.
type Pulled struct {
	ID     string
	Values map[string]string
	// CreatedAt is when the CRM made the record (RFC 3339), "" when it didn't say.
	CreatedAt string
}

// MaxImport is the most records one import reads.
const MaxImport = 10_000

// HubspotList reads up to limit records of an object, oldest first, 100 per request.
func HubspotList(ctx context.Context, c *Context, object string, properties []string, limit int) ([]Pulled, error) {
	var out []Pulled
	after := ""
	for len(out) < limit {
		q := url.Values{"limit": {fmt.Sprint(min(100, limit-len(out)))}, "properties": {strings.Join(properties, ",")}, "archived": {"false"}}
		if after != "" {
			q.Set("after", after)
		}
		res, err := hsCall(ctx, c, "GET", "/crm/objects/"+hsVersion+"/"+object+"?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		if res.Status >= 400 {
			return nil, &Error{Message: "HubSpot: " + messageOf(res.Body, fmt.Sprintf("HTTP %d", res.Status))}
		}
		list := res.Body.Get("results")
		if list == nil || list.Kind != 'a' {
			break
		}
		for _, r := range list.Vals {
			p := Pulled{ID: textOf(r.Get("id")), Values: map[string]string{}, CreatedAt: str(r.Get("createdAt"))}
			props := r.Get("properties")
			for _, name := range properties {
				if v := props.Get(name); v != nil {
					p.Values[name] = textOf(v)
				}
			}
			out = append(out, p)
		}
		after = str(res.Body.Get("paging").Get("next").Get("after"))
		if after == "" || len(list.Vals) == 0 {
			break
		}
	}
	return out[:min(len(out), limit)], nil
}

// SalesforceList reads up to limit records of an object, newest first; leads leave out converted
// ones. Field names must come from SalesforceFields: they go into the query as they are.
func SalesforceList(ctx context.Context, c *SalesforceContext, object string, fields []string, limit int) ([]Pulled, error) {
	sobject := SObject[object]
	selected := "Id, " + strings.Join(fields, ", ")
	if !slices.Contains(fields, "CreatedDate") {
		selected += ", CreatedDate"
	}
	q := "SELECT " + selected + " FROM " + sobject
	if sobject == "Lead" {
		q += " WHERE IsConverted = false"
	}
	q += fmt.Sprintf(" ORDER BY CreatedDate DESC LIMIT %d", limit)
	records, err := sfQuery(ctx, c, q)
	if err != nil {
		return nil, err
	}
	out := make([]Pulled, 0, len(records))
	for _, r := range records {
		p := Pulled{ID: str(r.Get("Id")), Values: map[string]string{}, CreatedAt: str(r.Get("CreatedDate"))}
		for _, f := range fields {
			if v := r.Get(f); v != nil {
				p.Values[f] = textOf(v)
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// textOf is a value as text; a missing value is empty.
func textOf(n *core.JNode) string {
	if n == nil {
		return ""
	}
	return n.Text()
}
