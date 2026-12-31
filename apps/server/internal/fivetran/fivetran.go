// Package fivetran sends a table to Fivetran's Webhooks connector, which loads what it receives
// into the warehouse that Fivetran connection writes to (Snowflake, BigQuery, Redshift, Databricks
// and the rest). Each row is one JSON object, column names as keys, posted in batches as a JSON
// array; Fivetran makes one warehouse row of each. Fivetran only appends, so each object carries
// the row's Dust id and the export time: the latest copy of a row is the one to keep.
// https://fivetran.com/docs/connectors/events/webhooks
package fivetran

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
)

// BatchRows is the most rows one request carries. Fivetran states no limit; this keeps a request
// well under the size webhook endpoints usually take.
const BatchRows = 500

const attempts = 4

// Target is a Fivetran webhook connection: its URL, and the header and secret it checks, if any.
type Target struct {
	URL    string
	Header string
	Secret string
}

var (
	hookPath   = regexp.MustCompile(`^/webhooks/[A-Za-z0-9_-]+$`)
	headerName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

// Check is the target cleaned up, or what is wrong with it.
func (t Target) Check() (Target, error) {
	t.URL, t.Header = strings.TrimSpace(t.URL), strings.TrimSpace(t.Header)
	u, err := url.Parse(t.URL)
	if err != nil || u.Scheme != "https" || u.Host != "webhooks.fivetran.com" || !hookPath.MatchString(u.Path) || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return t, errors.New("a Fivetran webhook URL looks like https://webhooks.fivetran.com/webhooks/<id>")
	}
	switch {
	case t.Header != "" && !headerName.MatchString(t.Header):
		return t, errors.New("the secret's header name can't have spaces or symbols other than - and _")
	case t.Header != "" && t.Secret == "":
		return t, fmt.Errorf("give the secret for the %s header, or leave both empty", t.Header)
	case t.Header == "" && t.Secret != "":
		return t, errors.New("name the header the secret goes in, as set in Fivetran")
	}
	return t, nil
}

// Result is how much was sent.
type Result struct {
	Rows    int `json:"rows"`
	Batches int `json:"batches"`
}

// Send posts every row to the webhook, BatchRows at a time. On a failure the batches already sent
// stay sent; the error says how far it got.
func Send(ctx context.Context, pc *core.ProviderContext, t Target, table string, columns []pgexport.Column, rows []pgexport.Row, now time.Time) (Result, error) {
	t, err := t.Check()
	if err != nil {
		return Result{}, err
	}
	keys := names(columns)
	at := now.UTC().Format(time.RFC3339)
	var res Result
	for start := 0; start < len(rows); start += BatchRows {
		batch := rows[start:min(start+BatchRows, len(rows))]
		objs := make([]map[string]any, len(batch))
		for i, r := range batch {
			o := map[string]any{"_dust_row_id": r.ID, "_dust_table": table, "_dust_exported_at": at}
			for j, v := range r.Values {
				if v != nil && j < len(keys) {
					o[keys[j]] = *v
				}
			}
			objs[i] = o
		}
		body, err := json.Marshal(objs)
		if err != nil {
			return res, err
		}
		if err := post(ctx, pc, t, body); err != nil {
			return res, fmt.Errorf("%w (%d of %d rows were sent)", err, res.Rows, len(rows))
		}
		res.Rows += len(batch)
		res.Batches++
	}
	return res, nil
}

// names are the keys the columns go under: their names, with " (2)" and on for a repeated one.
func names(columns []pgexport.Column) []string {
	out := make([]string, len(columns))
	seen := map[string]int{}
	for i, c := range columns {
		n := strings.TrimSpace(c.Name)
		if n == "" {
			n = c.Key
		}
		seen[strings.ToLower(n)]++
		if k := seen[strings.ToLower(n)]; k > 1 {
			n = fmt.Sprintf("%s (%d)", n, k)
		}
		out[i] = n
	}
	return out
}

// post sends one batch, retrying a rate limit, a server error or no answer.
func post(ctx context.Context, pc *core.ProviderContext, t Target, body []byte) error {
	for try := 1; ; try++ {
		req, err := http.NewRequestWithContext(ctx, "POST", t.URL, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "dust-fivetran/1")
		if t.Header != "" {
			req.Header.Set(t.Header, t.Secret)
		}
		res, err := pc.Do(req)
		status := 0
		if err == nil {
			status = res.StatusCode
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
			res.Body.Close()
			if status >= 200 && status < 300 {
				return nil
			}
			if status != 429 && status < 500 {
				return fmt.Errorf("Fivetran refused the rows (HTTP %d): check the webhook URL and secret", status)
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if try == attempts {
			if err != nil {
				return errors.New("Fivetran didn't answer")
			}
			return fmt.Errorf("Fivetran answered HTTP %d", status)
		}
		core.Pause(ctx, pc, time.Duration(try)*time.Second)
	}
}
