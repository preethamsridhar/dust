package server

// Import from a warehouse: one read-only query, run against Postgres (the connection in Settings or
// DUST_POSTGRES_URL), BigQuery (the Google service account), Snowflake (its connection and key) or
// Databricks (its SQL warehouse and token),
// becomes a new table.

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
)

// ImportPostgres runs query and makes a table of its rows, named name or "Postgres import".
func (d *Ops) ImportPostgres(ctx context.Context, settings *Settings, query, name string) (core.Table, error) {
	return d.importFrom(ctx, settings, "postgres", query, name)
}

// ImportBigQuery runs a GoogleSQL query in the service account's project and makes a table of its
// rows, named name or "BigQuery import".
func (d *Ops) ImportBigQuery(ctx context.Context, settings *Settings, query, name string) (core.Table, error) {
	return d.importFrom(ctx, settings, "bigquery", query, name)
}

// ImportSnowflake runs a query as the Snowflake connection's user and makes a table of its rows,
// named name or "Snowflake import".
func (d *Ops) ImportSnowflake(ctx context.Context, settings *Settings, query, name string) (core.Table, error) {
	return d.importFrom(ctx, settings, "snowflake", query, name)
}

// ImportDatabricks runs a query on the Databricks SQL warehouse and makes a table of its rows, named
// name or "Databricks import".
func (d *Ops) ImportDatabricks(ctx context.Context, settings *Settings, query, name string) (core.Table, error) {
	return d.importFrom(ctx, settings, "databricks", query, name)
}

// importFrom makes a table from a query in source and remembers the query, so the table can be
// refreshed, matched on the first column whose values are all there and all different.
func (d *Ops) importFrom(ctx context.Context, settings *Settings, source, query, name string) (core.Table, error) {
	res, err := warehouseQuery(ctx, settings, source, query)
	t, err := d.tableFromQuery(res, err, name, warehouseNames[source]+" import")
	if err != nil {
		return t, err
	}
	ref := WarehouseRefresh{Source: source, Query: strings.TrimSpace(query), Key: guessKey(columnNames(res.Columns, res.Rows), res.Rows)}
	return t, saveRefresh(d.Store, t.ID, ref)
}

// tableFromQuery makes the table, or says what went wrong: a query to fix is a 400, a warehouse
// that failed a 502.
func (d *Ops) tableFromQuery(res pgexport.QueryResult, err error, name, fallback string) (core.Table, error) {
	if err != nil {
		var he *HTTPError
		if errors.As(err, &he) {
			return core.Table{}, err
		}
		var bad pgexport.BadQuery
		if errors.As(err, &bad) {
			return core.Table{}, httpErr(400, "%s", err.Error())
		}
		return core.Table{}, httpErr(502, "%s", err.Error())
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = fallback
	}
	return d.TableFromRows(name, res.Columns, res.Rows)
}

// importQuery makes a table from a query: {query, name?}.
func (a *app) importQuery(run func(context.Context, *Settings, string, string) (core.Table, error)) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		body, err := ReadJSON(r, false)
		if err != nil {
			return err
		}
		query, _ := body["query"].(string)
		name, _ := body["name"].(string)
		t, err := run(r.Context(), a.Settings, query, name)
		if err != nil {
			return err
		}
		return WriteJSON(w, 201, t)
	}
}
