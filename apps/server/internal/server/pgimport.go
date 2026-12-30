package server

// Import from Postgres: one read-only query, run against the connection in Settings (or
// DUST_POSTGRES_URL), becomes a new table.

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
)

// ImportPostgres runs query and makes a table of its rows, named name or "Postgres import".
func (d *Ops) ImportPostgres(ctx context.Context, settings *Settings, query, name string) (core.Table, error) {
	url := settings.PostgresURL()
	if url == "" {
		return core.Table{}, httpErr(400, "%s", NoPostgresMessage)
	}
	ctx, cancel := context.WithTimeout(ctx, pgexport.QueryTimeout+15*time.Second)
	defer cancel()
	res, err := pgexport.Query(ctx, url, query, MaxRows)
	if err != nil {
		var bad pgexport.BadQuery
		if errors.As(err, &bad) {
			return core.Table{}, httpErr(400, "%s", err.Error())
		}
		return core.Table{}, httpErr(502, "%s", err.Error())
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Postgres import"
	}
	return d.TableFromRows(name, res.Columns, res.Rows)
}

// importPostgres makes a table from a query: {query, name?}.
func (a *app) importPostgres(w http.ResponseWriter, r *http.Request) error {
	body, err := ReadJSON(r, false)
	if err != nil {
		return err
	}
	query, _ := body["query"].(string)
	name, _ := body["name"].(string)
	t, err := a.ops.ImportPostgres(r.Context(), a.Settings, query, name)
	if err != nil {
		return err
	}
	return WriteJSON(w, 201, t)
}
