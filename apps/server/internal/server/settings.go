// Package server is Dust's HTTP server: the REST API, live events, the runner that fills columns,
// scheduled re-runs, signals, CRM pushes, inbound webhooks and the MCP server.
package server

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/crm"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// DefaultAIModel is the model AI columns use unless Settings or DUST_AI_MODEL say otherwise.
const DefaultAIModel = "claude-opus-5-5"

// Settings reads API keys and options. A key saved in Settings wins over the environment.
type Settings struct {
	store *store.Store
	env   map[string]string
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
	return keys
}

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
	return map[string]any{
		"providers": providers,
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
		},
		"postgres":            map[string]any{"source": s.source("postgres", "DUST_POSTGRES_URL"), "target": orNil(s.PostgresTarget())},
		"signalWebhook":       hookHost,
		"signalWebhookSource": hookSource,
		"secrets":             s.SecretNames(),
	}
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
	allowed := map[string]bool{"anthropic": true, "hubspot": true, "salesforce": true, "postgres": true}
	for _, p := range core.ProviderList {
		if p.Info().KeyEnv != "" {
			allowed[p.Info().ID] = true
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
