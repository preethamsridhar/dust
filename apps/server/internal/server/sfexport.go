package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
	"github.com/preethamsridhar/dust/apps/server/internal/sfexport"
)

// NoSnowflakeMessage tells someone how to let Dust reach Snowflake.
const NoSnowflakeMessage = "No Snowflake connection: add one in Settings (the connection and a private key) or set DUST_SNOWFLAKE_URL and DUST_SNOWFLAKE_PRIVATE_KEY"

// lastSFExport is where a table was last exported to in Snowflake.
type lastSFExport struct {
	Database string `json:"database"`
	Schema   string `json:"schema"`
	Table    string `json:"table"`
	Rows     int    `json:"rows"`
	At       string `json:"at"`
}

func (a *app) lastSnowflakeExport(tableID string) *lastSFExport {
	raw := a.Store.GetSetting("sf_export:" + tableID)
	if raw == "" {
		return nil
	}
	var l lastSFExport
	if json.Unmarshal([]byte(raw), &l) != nil {
		return nil
	}
	return &l
}

// snowflakeURL is the connection: Settings first, then DUST_SNOWFLAKE_URL.
func (s *Settings) snowflakeURL() string {
	return first(s.store.GetSetting("key:snowflake"), strings.TrimSpace(s.env["DUST_SNOWFLAKE_URL"]))
}

// snowflakeKey is the private key: Settings first, then DUST_SNOWFLAKE_PRIVATE_KEY (the PEM itself,
// or the path of the key file).
func (s *Settings) snowflakeKey() string {
	if k := s.store.GetSetting("key:snowflake_key"); k != "" {
		return k
	}
	v := strings.TrimSpace(s.env["DUST_SNOWFLAKE_PRIVATE_KEY"])
	if v != "" && !strings.HasPrefix(v, "-----") {
		if b, err := os.ReadFile(v); err == nil {
			return string(b)
		}
	}
	return v
}

// Snowflake is a client for the connection and key, or nil without both. It is kept while they are
// the same so its token is reused. DUST_SNOWFLAKE_API_URL points it at a stand-in for tests.
func (s *Settings) Snowflake() (*sfexport.Client, error) {
	rawURL, rawKey := s.snowflakeURL(), s.snowflakeKey()
	if rawURL == "" || rawKey == "" {
		return nil, nil
	}
	s.sheetsMu.Lock()
	defer s.sheetsMu.Unlock()
	if s.sf != nil && s.sfKey == rawURL+"\x00"+rawKey {
		return s.sf, nil
	}
	conn, err := sfexport.ParseURL(rawURL)
	if err != nil {
		return nil, err
	}
	key, err := sfexport.ParseKey(rawKey)
	if err != nil {
		return nil, err
	}
	s.sf, s.sfKey = &sfexport.Client{Conn: conn, Key: key, BaseURL: s.env["DUST_SNOWFLAKE_API_URL"]}, rawURL+"\x00"+rawKey
	return s.sf, nil
}

// describeSnowflake is what Settings may show: where the connection and key come from, the
// connection without secrets, and the public key and its fingerprint (to set on the user).
func (s *Settings) describeSnowflake() map[string]any {
	out := map[string]any{"source": s.source("snowflake", "DUST_SNOWFLAKE_URL"), "keySource": s.source("snowflake_key", "DUST_SNOWFLAKE_PRIVATE_KEY")}
	if conn, err := sfexport.ParseURL(s.snowflakeURL()); err == nil {
		out["target"] = conn.String()
	}
	if key, err := sfexport.ParseKey(s.snowflakeKey()); err == nil {
		out["fingerprint"], out["publicKey"] = sfexport.Fingerprint(key), sfexport.PublicKey(key)
	}
	return out
}

func checkSnowflakeSetting(id, v string) error {
	switch id {
	case "snowflake":
		_, err := sfexport.ParseURL(v)
		return err
	case "snowflake_key":
		_, err := sfexport.ParseKey(v)
		return err
	}
	return nil
}

// sfExportInfo says whether Snowflake is set up, as whom, the table's last export and the default
// target.
func (a *app) sfExportInfo(w http.ResponseWriter, r *http.Request) error {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return err
	}
	c, cerr := a.Settings.Snowflake()
	out := map[string]any{
		"configured":    c != nil,
		"defaultSchema": "DUST",
		"defaultTable":  strings.ToUpper(pgexport.TableName(t.Name)),
		"last":          a.lastSnowflakeExport(t.ID),
	}
	if cerr != nil {
		out["problem"] = cerr.Error()
	}
	if c != nil {
		out["database"], out["user"], out["account"] = c.Conn.Database, strings.ToUpper(c.Conn.User), c.Conn.Account
		out["fingerprint"] = sfexport.Fingerprint(c.Key)
	}
	return WriteJSON(w, 200, out)
}

// sfExport mirrors the table into Snowflake: {database?, schema?, table?}, defaulting to the last
// export's target, else DUST.<TABLE NAME> in the connection's database.
func (a *app) sfExport(w http.ResponseWriter, r *http.Request) error {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return err
	}
	body, err := ReadJSON(r, true)
	if err != nil {
		return err
	}
	target := sfexport.Target{Schema: "DUST", Table: strings.ToUpper(pgexport.TableName(t.Name))}
	if last := a.lastSnowflakeExport(t.ID); last != nil {
		target = sfexport.Target{Database: last.Database, Schema: last.Schema, Table: last.Table}
	}
	for k, dst := range map[string]*string{"database": &target.Database, "schema": &target.Schema, "table": &target.Table} {
		if v, ok := body[k].(string); ok && strings.TrimSpace(v) != "" {
			*dst = strings.TrimSpace(v)
		}
	}
	if err := target.Check(); err != nil {
		return httpErr(400, "%s", err.Error())
	}
	c, err := a.Settings.Snowflake()
	if err != nil {
		return httpErr(400, "%s", fmt.Sprintf("the Snowflake settings: %v", err))
	}
	if c == nil {
		return httpErr(400, "%s", NoSnowflakeMessage)
	}
	if target.Database == "" {
		// Remembered as the database it went to, so changing the connection later doesn't move it.
		target.Database = c.Conn.Database
	}
	header, rows, err := a.exportRows(t.ID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	res, err := c.Export(ctx, target, header, rows)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return err
		}
		return httpErr(502, "%s", err.Error())
	}
	last, _ := json.Marshal(lastSFExport{Database: strings.ToUpper(target.Database), Schema: strings.ToUpper(target.Schema), Table: strings.ToUpper(target.Table), Rows: res.Rows, At: time.Now().UTC().Format(time.RFC3339)})
	if err := a.Store.SetSetting("sf_export:"+t.ID, string(last)); err != nil {
		return err
	}
	return WriteJSON(w, 200, res)
}
