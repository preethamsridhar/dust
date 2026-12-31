// Package server is Dust's HTTP server: the REST API, live events, the runner that fills columns,
// scheduled re-runs, signals, CRM pushes, inbound webhooks and the MCP server.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/preethamsridhar/dust/apps/server/internal/bqexport"
	"github.com/preethamsridhar/dust/apps/server/internal/sfexport"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/crm"
	"github.com/preethamsridhar/dust/apps/server/internal/gsheets"
	"github.com/preethamsridhar/dust/apps/server/internal/prospect"
	"github.com/preethamsridhar/dust/apps/server/internal/sending"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// DefaultAIModel is the model AI columns use unless Settings or DUST_AI_MODEL say otherwise.
const DefaultAIModel = "claude-opus-5-5"

// Settings reads API keys and options. A key saved in Settings wins over the environment.
type Settings struct {
	store *store.Store
	env   map[string]string

	// The Google Sheets client, kept while the key is the same so its access token is reused.
	sheetsMu  sync.Mutex
	sheets    *gsheets.Client
	sheetsKey string
	bq        *bqexport.Client
	bqKey     string
	sf        *sfexport.Client
	sfKey     string

	// The service account's Data Manager token for Google Ads, kept until a minute before it expires
	// or until Google turns it away. Its own lock: signing in shouldn't hold up Sheets.
	gadsMu    sync.Mutex
	gadsKey   string
	gadsToken string
	gadsUntil time.Time
}

// EnvMap is the process environment as a map.
func EnvMap() map[string]string {
	out := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	return out
}

// NewSettings reads settings from the store, falling back to env (nil means the process environment).
func NewSettings(s *store.Store, env map[string]string) *Settings {
	if env == nil {
		env = EnvMap()
	}
	return &Settings{store: s, env: env}
}

// first is the first non-empty value.
func first(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// ProviderKeys are the provider API keys by provider id.
func (s *Settings) ProviderKeys() map[string]string {
	keys := map[string]string{}
	for _, p := range core.ProviderList {
		info := p.Info()
		if info.KeyEnv == "" {
			continue
		}
		if k := first(s.store.GetSetting("key:"+info.ID), s.env[info.KeyEnv]); k != "" {
			keys[info.ID] = k
		}
	}
	// Sources only search uses (Ocean.io): their keys live beside the enrichment ones.
	for _, p := range prospect.Providers {
		if p.KeyEnv == "" {
			continue
		}
		if k := first(s.store.GetSetting("key:"+p.ID), s.env[p.KeyEnv]); k != "" {
			keys[p.ID] = k
		}
	}
	return keys
}

// SendingKey is a sending tool's API key: Settings first, then its environment variable.
func (s *Settings) SendingKey(id string) string {
	for _, t := range sending.Tools {
		if t.ID == id && !t.OAuth {
			return first(s.store.GetSetting("key:"+id), s.env[t.KeyEnv])
		}
	}
	return ""
}

// SendingReady says whether a sending tool can be used: it has a key, or (Outreach) is connected.
func (s *Settings) SendingReady(id string) bool {
	if id == "outreach" {
		return s.store.GetSetting(outreachTokensKey) != ""
	}
	if id == "googleads" && s.googleKey() == "" {
		return false
	}
	return s.SendingKey(id) != ""
}

// OutreachApp is the registered Outreach app's client ID and secret, or nil unless both are set.
func (s *Settings) OutreachApp() *OAuthApp {
	id := first(s.store.GetSetting("outreach_client_id"), s.env["OUTREACH_CLIENT_ID"])
	secret := first(s.store.GetSetting("key:outreach"), s.env["OUTREACH_CLIENT_SECRET"])
	if id == "" || secret == "" {
		return nil
	}
	return &OAuthApp{ClientID: id, ClientSecret: secret}
}

// OAuthApp is an OAuth app registered with a tool.
type OAuthApp struct{ ClientID, ClientSecret string }

// PostgresURL is the connection tables are exported to: Settings first, then DUST_POSTGRES_URL.
func (s *Settings) PostgresURL() string {
	return first(s.store.GetSetting("key:postgres"), s.env["DUST_POSTGRES_URL"])
}

// PostgresTarget is the connection without its password, as user@host:port/database, or "".
func (s *Settings) PostgresTarget() string {
	cfg, err := pgx.ParseConfig(s.PostgresURL())
	if s.PostgresURL() == "" || err != nil {
		return ""
	}
	return fmt.Sprintf("%s@%s:%d/%s", cfg.User, cfg.Host, cfg.Port, cfg.Database)
}

// AnthropicKey is the key AI columns use ("" lets the SDK look for its own).
func (s *Settings) AnthropicKey() string {
	return first(s.store.GetSetting("key:anthropic"), s.env["ANTHROPIC_API_KEY"])
}

var secretName = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

// Secret is DUST_SECRET_<name>, read from the server environment only, for {{secret:NAME}}.
func (s *Settings) Secret(name string) string {
	if !secretName.MatchString(name) {
		return ""
	}
	return s.env["DUST_SECRET_"+name]
}

// SecretNames lists the DUST_SECRET_* names that are set.
func (s *Settings) SecretNames() []string {
	names := []string{}
	for k, v := range s.env {
		if strings.HasPrefix(k, "DUST_SECRET_") && v != "" {
			names = append(names, strings.TrimPrefix(k, "DUST_SECRET_"))
		}
	}
	sort.Strings(names)
	return names
}

// AttioToken is the Attio access token. Settings wins over ATTIO_API_TOKEN.
func (s *Settings) AttioToken() string {
	return first(s.store.GetSetting("key:attio"), s.env["ATTIO_API_TOKEN"])
}

// PipedriveToken is the Pipedrive API token. Settings wins over PIPEDRIVE_API_TOKEN.
func (s *Settings) PipedriveToken() string {
	return first(s.store.GetSetting("key:pipedrive"), s.env["PIPEDRIVE_API_TOKEN"])
}

// CrmToken is the HubSpot service key. Settings wins over HUBSPOT_ACCESS_TOKEN.
func (s *Settings) CrmToken() string {
	return first(s.store.GetSetting("key:hubspot"), s.env["HUBSPOT_ACCESS_TOKEN"])
}

// SalesforceCredentials are the External Client App's My Domain, consumer key and secret, or nil
// unless all three are set.
func (s *Settings) SalesforceCredentials() *crm.SalesforceCredentials {
	domain := first(s.store.GetSetting("salesforce_domain"), s.env["SALESFORCE_DOMAIN"])
	id := first(s.store.GetSetting("salesforce_client_id"), s.env["SALESFORCE_CLIENT_ID"])
	secret := first(s.store.GetSetting("key:salesforce"), s.env["SALESFORCE_CLIENT_SECRET"])
	if domain == "" || id == "" || secret == "" {
		return nil
	}
	return &crm.SalesforceCredentials{Domain: domain, ClientID: id, ClientSecret: secret}
}

// AIModel is the model AI columns use by default.
func (s *Settings) AIModel() string {
	return first(s.store.GetSetting("ai_model"), s.env["DUST_AI_MODEL"], DefaultAIModel)
}

// SignalWebhook is where signals are POSTed. Settings wins over DUST_SIGNAL_WEBHOOK.
func (s *Settings) SignalWebhook() string {
	return first(s.store.GetSetting("signal_webhook"), s.env["DUST_SIGNAL_WEBHOOK"])
}

func (s *Settings) source(id, envName string) any {
	if s.store.GetSetting("key:"+id) != "" {
		return "settings"
	}
	if envName != "" && s.env[envName] != "" {
		return "env"
	}
	return nil
}

func orNil(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// Describe is what the UI may see: which keys exist and where from, never the keys.
func (s *Settings) Describe() map[string]any {
	providers := []map[string]any{}
	for _, p := range core.ProviderList {
		info := p.Info()
		var src any = "free"
		if info.KeyEnv != "" {
			src = s.source(info.ID, info.KeyEnv)
		}
		recipes := info.Recipes
		if recipes == nil {
			recipes = []string{}
		}
		providers = append(providers, map[string]any{
			"id": info.ID, "name": info.Name, "description": info.Description, "recipes": recipes,
			"needsKey": info.KeyEnv != "", "keyEnv": orNil(info.KeyEnv), "signupUrl": orNil(info.SignupURL), "keySource": src,
		})
	}
	var sfSource any
	if s.SalesforceCredentials() != nil {
		sfSource = s.source("salesforce", "SALESFORCE_CLIENT_SECRET")
	}
	var hookHost any
	if u, err := url.Parse(s.SignalWebhook()); err == nil && u.Host != "" {
		hookHost = u.Host
	}
	var hookSource any
	if s.store.GetSetting("signal_webhook") != "" {
		hookSource = "settings"
	} else if s.env["DUST_SIGNAL_WEBHOOK"] != "" {
		hookSource = "env"
	}
	search := []map[string]any{}
	for _, p := range prospect.Providers {
		if p.KeyEnv != "" {
			search = append(search, map[string]any{
				"id": p.ID, "name": p.Name, "description": p.Cost[prospect.Companies], "keyEnv": p.KeyEnv,
				"signupUrl": p.SignupURL, "keySource": s.source(p.ID, p.KeyEnv),
			})
		}
	}
	return map[string]any{
		"providers": providers,
		"search":    search,
		"ai":        map[string]any{"keySource": s.source("anthropic", "ANTHROPIC_API_KEY"), "model": s.AIModel()},
		"crm": []map[string]any{
			{
				"id": "hubspot", "name": "HubSpot", "description": "Push rows as contacts or companies.", "keyEnv": "HUBSPOT_ACCESS_TOKEN",
				"signupUrl": "https://developers.hubspot.com/docs/apps/developer-platform/build-apps/authentication/account-service-keys",
				"keySource": s.source("hubspot", "HUBSPOT_ACCESS_TOKEN"),
			},
			{
				"id": "salesforce", "name": "Salesforce", "description": "Push rows as leads, contacts or accounts.", "keyEnv": "SALESFORCE_CLIENT_SECRET",
				"signupUrl":    "https://help.salesforce.com/s/articleView?id=xcloud.external_client_apps.htm",
				"keySource":    sfSource,
				"domain":       orNil(first(s.store.GetSetting("salesforce_domain"), s.env["SALESFORCE_DOMAIN"])),
				"clientId":     orNil(first(s.store.GetSetting("salesforce_client_id"), s.env["SALESFORCE_CLIENT_ID"])),
				"secretSource": s.source("salesforce", "SALESFORCE_CLIENT_SECRET"),
			},
			{
				"id": "pipedrive", "name": "Pipedrive", "description": "Push rows as people or organizations.", "keyEnv": "PIPEDRIVE_API_TOKEN",
				"signupUrl": "https://support.pipedrive.com/en/article/how-can-i-find-my-personal-api-key",
				"keySource": s.source("pipedrive", "PIPEDRIVE_API_TOKEN"),
			},
			{
				"id": "attio", "name": "Attio", "description": "Push rows as people or companies.", "keyEnv": "ATTIO_API_TOKEN",
				"signupUrl": "https://attio.com/help/apps/other-apps/generating-an-api-key",
				"keySource": s.source("attio", "ATTIO_API_TOKEN"),
			},
		},
		"sending":             s.describeSending(),
		"postgres":            map[string]any{"source": s.source("postgres", "DUST_POSTGRES_URL"), "target": orNil(s.PostgresTarget())},
		"google":              map[string]any{"source": s.source("google", "DUST_GOOGLE_SERVICE_ACCOUNT"), "email": orNil(s.GoogleEmail())},
		"snowflake":           s.describeSnowflake(),
		"databricks":          s.describeDatabricks(),
		"signalWebhook":       hookHost,
		"signalWebhookSource": hookSource,
		"secrets":             s.SecretNames(),
	}
}

func (s *Settings) describeSending() []map[string]any {
	descriptions := map[string]string{
		"smartlead":   "Add rows to a Smartlead campaign.",
		"instantly":   "Add rows to an Instantly campaign.",
		"lemlist":     "Add rows to a Lemlist campaign.",
		"replyio":     "Add rows to a Reply.io sequence.",
		"mailshake":   "Add rows to a Mailshake campaign. Anyone already in it, or unsubscribed, is left alone.",
		"heyreach":    "Add rows to a HeyReach LinkedIn campaign, sent from one of your LinkedIn accounts.",
		"apollo":      "Add rows to an Apollo sequence, sent from one of your mailboxes.",
		"outreach":    "Add rows to an Outreach sequence, sent from one of your mailboxes.",
		"salesloft":   "Add rows to a Salesloft cadence, as the user who made the API key: each person is found by email or created (never overwritten), then added.",
		"meta":        "Add rows to a Meta (Facebook and Instagram) customer-list audience, matched by hashed email and name. Use a system user's access token with ads_management.",
		"linkedinads": "Add rows to a LinkedIn Matched Audience contact list, matched by hashed email. Needs a token with rw_dmp_segments and r_ads, which LinkedIn grants to apps it has approved for Matched Audiences.",
		"googleads":   "Add rows to a Google Ads Customer Match audience, matched by hashed email, through Google's Data Manager API. Dust uploads with the Google service account below: add its email as a user of the Google Ads account and turn on the Data Manager API in its Cloud project. Enter the Google Ads account id (or several, separated by commas).",
	}
	out := []map[string]any{}
	for _, t := range sending.Tools {
		d := map[string]any{"id": t.ID, "name": t.Name, "description": descriptions[t.ID], "keyEnv": t.KeyEnv,
			"signupUrl": t.SignupURL, "keySource": s.source(t.ID, t.KeyEnv)}
		// A data provider's own key (Apollo) serves its sequences too: Settings shows it once.
		for _, p := range core.ProviderList {
			if p.Info().ID == t.ID && p.Info().KeyEnv == t.KeyEnv {
				d["sharedKey"] = true
			}
		}
		if t.OAuth {
			// Connected with an app you register: its client ID, its secret (a key), and the sign-in.
			var tokens outreachTokens
			_ = json.Unmarshal([]byte(s.store.GetSetting(outreachTokensKey)), &tokens)
			d["oauth"] = true
			d["keyEnv"] = "OUTREACH_CLIENT_SECRET"
			d["clientId"] = orNil(first(s.store.GetSetting("outreach_client_id"), s.env["OUTREACH_CLIENT_ID"]))
			d["secretSource"] = s.source(t.ID, "OUTREACH_CLIENT_SECRET")
			d["keySource"] = d["secretSource"]
			d["connected"] = tokens.Access != ""
			d["connectedAt"] = orNil(tokens.ConnectedAt)
		}
		out = append(out, d)
	}
	return out
}

// SettingsPatch is a change from the Settings page. A nil field is left alone; a nil value in
// Keys, or an empty string anywhere, clears the setting.
type SettingsPatch struct {
	Keys          map[string]*string `json:"keys"`
	AIModel       *Opt               `json:"aiModel"`
	SignalWebhook *Opt               `json:"signalWebhook"`
	Salesforce    *struct {
		Domain   *Opt `json:"domain"`
		ClientID *Opt `json:"clientId"`
	} `json:"salesforce"`
	Outreach *struct {
		ClientID *Opt `json:"clientId"`
	} `json:"outreach"`
}

// Opt is a JSON field that can be absent (nil *Opt), null (Set with Value "") or a string.
type Opt struct{ Value string }

// UnmarshalJSON reads null as "".
func (o *Opt) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		o.Value = ""
		return nil
	}
	return jsonUnmarshal(b, &o.Value)
}

var (
	webhookURL = regexp.MustCompile(`(?i)^https?://[^\s/]+`)
	whitespace = regexp.MustCompile(`\s`)
)

// Update applies a change from the Settings page.
func (s *Settings) Update(p SettingsPatch) error {
	if p.Salesforce != nil && p.Salesforce.Domain != nil {
		raw := strings.TrimSpace(p.Salesforce.Domain.Value)
		v := ""
		if raw != "" {
			d, err := crm.SalesforceDomain(raw, false)
			if err != nil {
				return err
			}
			v = d
		}
		if err := s.store.SetSetting("salesforce_domain", v); err != nil {
			return err
		}
	}
	if p.Salesforce != nil && p.Salesforce.ClientID != nil {
		id := strings.TrimSpace(p.Salesforce.ClientID.Value)
		if id != "" && (len([]rune(id)) > 255 || whitespace.MatchString(id)) {
			return errors.New("the Salesforce consumer key looks wrong")
		}
		if err := s.store.SetSetting("salesforce_client_id", id); err != nil {
			return err
		}
	}
	if p.Outreach != nil && p.Outreach.ClientID != nil {
		id := strings.TrimSpace(p.Outreach.ClientID.Value)
		if id != "" && (len([]rune(id)) > 255 || whitespace.MatchString(id)) {
			return errors.New("the Outreach client ID looks wrong")
		}
		if err := s.store.SetSetting("outreach_client_id", id); err != nil {
			return err
		}
	}
	if p.SignalWebhook != nil {
		u := strings.TrimSpace(p.SignalWebhook.Value)
		if u != "" && !webhookURL.MatchString(u) {
			return errors.New("signal webhook must be an http:// or https:// URL")
		}
		if len(u) > 2000 {
			return errors.New("signal webhook URL is too long")
		}
		if err := s.store.SetSetting("signal_webhook", u); err != nil {
			return err
		}
	}
	allowed := map[string]bool{"anthropic": true, "hubspot": true, "salesforce": true, "pipedrive": true, "attio": true, "postgres": true, "google": true, "snowflake": true, "snowflake_key": true, "databricks": true, "databricks_token": true}
	for _, t := range sending.Tools {
		allowed[t.ID] = true
	}
	for _, p := range core.ProviderList {
		if p.Info().KeyEnv != "" {
			allowed[p.Info().ID] = true
		}
	}
	for _, p := range prospect.Providers {
		if p.KeyEnv != "" {
			allowed[p.ID] = true
		}
	}
	ids := make([]string, 0, len(p.Keys))
	for id := range p.Keys {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if !allowed[id] {
			return errors.New("unknown key: " + id)
		}
	}
	for _, id := range ids {
		v := ""
		if p.Keys[id] != nil {
			v = strings.TrimSpace(*p.Keys[id])
		}
		if id == "google" && v != "" {
			if _, err := gsheets.ParseKey(v); err != nil {
				return err
			}
		}
		if v != "" {
			if err := checkSnowflakeSetting(id, v); err != nil {
				return err
			}
			if err := checkDatabricksSetting(id, v); err != nil {
				return err
			}
		}
		if id == "postgres" && v != "" {
			if _, err := pgx.ParseConfig(v); err != nil || !strings.Contains(v, "://") {
				return errors.New("the Postgres connection URL is not valid: it looks like postgres://user:password@host:5432/database")
			}
		}
		if err := s.store.SetSetting("key:"+id, v); err != nil {
			return err
		}
	}
	if p.AIModel != nil {
		if err := s.store.SetSetting("ai_model", strings.TrimSpace(p.AIModel.Value)); err != nil {
			return err
		}
	}
	return nil
}

// googleKey is the Google service account's JSON key: Settings first, then
// DUST_GOOGLE_SERVICE_ACCOUNT (the JSON itself, or the path of the key file).
func (s *Settings) googleKey() string {
	if k := s.store.GetSetting("key:google"); k != "" {
		return k
	}
	v := strings.TrimSpace(s.env["DUST_GOOGLE_SERVICE_ACCOUNT"])
	if v != "" && !strings.HasPrefix(v, "{") {
		if b, err := os.ReadFile(v); err == nil {
			return string(b)
		}
	}
	return v
}

// GoogleEmail is the service account's address (to share sheets with), or "".
func (s *Settings) GoogleEmail() string {
	c, err := s.GoogleSheets()
	if err != nil || c.Key == nil {
		return ""
	}
	return c.Key.Email
}

// GoogleSheets is a Sheets client: with the service account when there is one, else one that
// reads sheets shared with anyone with the link. DUST_GOOGLE_SHEETS_URL and DUST_GOOGLE_DOCS_URL
// point it at stand-ins for tests.
func (s *Settings) GoogleSheets() (*gsheets.Client, error) {
	raw := s.googleKey()
	s.sheetsMu.Lock()
	defer s.sheetsMu.Unlock()
	if s.sheets != nil && s.sheetsKey == raw {
		return s.sheets, nil
	}
	c := &gsheets.Client{SheetsURL: s.env["DUST_GOOGLE_SHEETS_URL"], DocsURL: s.env["DUST_GOOGLE_DOCS_URL"]}
	if raw != "" {
		key, err := gsheets.ParseKey(raw)
		if err != nil {
			return nil, fmt.Errorf("the Google service account key: %w", err)
		}
		c.Key = key
	}
	s.sheets, s.sheetsKey = c, raw
	return c, nil
}

// errNoGoogleAdsKey says Google Ads has no service account to upload with.
var errNoGoogleAdsKey = httpErr(400, "Add a Google service account key in Settings first: Google Ads uploads with it, as a user of the Google Ads account.")

// GoogleAdsToken is a current Data Manager access token for the Google service account key.
func (s *Settings) GoogleAdsToken(ctx context.Context) (string, error) {
	raw := s.googleKey()
	if raw == "" {
		return "", errNoGoogleAdsKey
	}
	s.gadsMu.Lock()
	defer s.gadsMu.Unlock()
	if s.gadsKey == raw && s.gadsToken != "" && time.Now().Before(s.gadsUntil) {
		return s.gadsToken, nil
	}
	key, err := gsheets.ParseKey(raw)
	if err != nil {
		return "", httpErr(400, "the Google service account key: %v", err)
	}
	token, until, err := key.AccessToken(ctx, &http.Client{Timeout: 30 * time.Second}, sending.GoogleAdsScope)
	if err != nil {
		return "", httpErr(502, "%v", err)
	}
	s.gadsKey, s.gadsToken, s.gadsUntil = raw, token, until
	return token, nil
}

// forgetGoogleAdsToken drops the kept token after Google turns it away, so the next call signs in again.
func (s *Settings) forgetGoogleAdsToken(err error) {
	var pe *core.ProviderError
	if errors.As(err, &pe) && pe.Status == 401 {
		s.gadsMu.Lock()
		s.gadsToken = ""
		s.gadsMu.Unlock()
	}
}
