package server

// Import from a warehouse: one read-only query, run against Postgres (the connection in Settings or
// DUST_POSTGRES_URL), BigQuery (the Google service account) or Snowflake (its connection and key),
// becomes a new table.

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
	return d.tableFromQuery(res, err, name, "Postgres import")
}

// ImportBigQuery runs a GoogleSQL query in the service account's project and makes a table of its
// rows, named name or "BigQuery import".
func (d *Ops) ImportBigQuery(ctx context.Context, settings *Settings, query, name string) (core.Table, error) {
	c, err := settings.BigQuery()
	if err != nil {
		return core.Table{}, httpErr(400, "%s", err.Error())
	}
	if c == nil {
		return core.Table{}, httpErr(400, "%s", NoGoogleKeyMessage)
	}
	ctx, cancel := context.WithTimeout(ctx, pgexport.QueryTimeout+30*time.Second)
	defer cancel()
	res, err := c.Query(ctx, "", query, MaxRows)
	return d.tableFromQuery(res, err, name, "BigQuery import")
}

// ImportSnowflake runs a query as the Snowflake connection's user and makes a table of its rows, named name
// or "Snowflake import".
func (d *Ops) ImportSnowflake(ctx context.Context, settings *Settings, query, name string) (core.Table, error) {
	c, err := settings.Snowflake()
	if err != nil {
		return core.Table{}, httpErr(400, "%s", err.Error())
	}
	if c == nil {
		return core.Table{}, httpErr(400, "%s", NoSnowflakeMessage)
	}
	ctx, cancel := context.WithTimeout(ctx, pgexport.QueryTimeout+30*time.Second)
	defer cancel()
	res, err := c.Query(ctx, query, MaxRows)
	return d.tableFromQuery(res, err, name, "Snowflake import")
}

// tableFromQuery makes the table, or says what went wrong: a query to fix is a 400, a warehouse
// that failed a 502.
func (d *Ops) tableFromQuery(res pgexport.QueryResult, err error, name, fallback string) (core.Table, error) {
	if err != nil {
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
