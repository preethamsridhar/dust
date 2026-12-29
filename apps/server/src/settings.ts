import { providerList, salesforceDomain, type SalesforceCredentials } from "@dust/core";
import type { Store } from "./db.ts";

export const DEFAULT_AI_MODEL = "claude-opus-5-5";

/**
 * API keys come from the environment (HUNTER_API_KEY, ...) or from the
 * Settings page. A key saved in Settings wins over the environment.
 */
export class Settings {
  constructor(
    private store: Store,
    private env: Record<string, string | undefined> = process.env,
  ) {}

  providerKeys(): Record<string, string | undefined> {
    const keys: Record<string, string | undefined> = {};
    for (const p of providerList()) {
      if (!p.keyEnv) continue;
      keys[p.id] = this.store.getSetting(`key:${p.id}`) ?? this.env[p.keyEnv] ?? undefined;
    }
    return keys;
  }

  anthropicKey(): string | undefined {
    return this.store.getSetting("key:anthropic") ?? this.env.ANTHROPIC_API_KEY ?? undefined;
  }

  /** {{secret:NAME}} in HTTP columns reads DUST_SECRET_NAME from the server environment only. */
  secret(name: string): string | undefined {
    return /^[A-Za-z0-9_]+$/.test(name) ? this.env[`DUST_SECRET_${name}`] || undefined : undefined;
  }

  secretNames(): string[] {
    return Object.keys(this.env)
      .filter((k) => k.startsWith("DUST_SECRET_") && this.env[k])
      .map((k) => k.slice("DUST_SECRET_".length))
      .sort();
  }

  /** HubSpot service key (or legacy private-app token). Settings wins over HUBSPOT_ACCESS_TOKEN. */
  crmToken(crm: "hubspot"): string | undefined {
    return this.store.getSetting(`key:${crm}`) ?? (this.env.HUBSPOT_ACCESS_TOKEN || undefined);
  }

  /**
   * Salesforce External Client App: My Domain URL, consumer key, consumer secret. Each comes from
   * Settings, else SALESFORCE_DOMAIN / SALESFORCE_CLIENT_ID / SALESFORCE_CLIENT_SECRET.
   */
  salesforceCredentials(): SalesforceCredentials | undefined {
    const domain = this.store.getSetting("salesforce_domain") ?? (this.env.SALESFORCE_DOMAIN || undefined);
    const clientId = this.store.getSetting("salesforce_client_id") ?? (this.env.SALESFORCE_CLIENT_ID || undefined);
    const clientSecret = this.store.getSetting("key:salesforce") ?? (this.env.SALESFORCE_CLIENT_SECRET || undefined);
    return domain && clientId && clientSecret ? { domain, clientId, clientSecret } : undefined;
  }

  aiModel(): string {
    return this.store.getSetting("ai_model") ?? this.env.DUST_AI_MODEL ?? DEFAULT_AI_MODEL;
  }

  /** What the UI may see: which keys exist and where from, never the keys. */
  describe() {
    const source = (id: string, envName?: string) =>
      this.store.getSetting(`key:${id}`) ? "settings" : envName && this.env[envName] ? "env" : null;
    return {
      providers: providerList().map((p) => ({
        id: p.id,
        name: p.name,
        description: p.description,
        recipes: p.recipes,
        needsKey: Boolean(p.keyEnv),
        keyEnv: p.keyEnv ?? null,
        signupUrl: p.signupUrl ?? null,
        keySource: p.keyEnv ? source(p.id, p.keyEnv) : "free",
      })),
      ai: { keySource: source("anthropic", "ANTHROPIC_API_KEY"), model: this.aiModel() },
      crm: [
        {
          id: "hubspot",
          name: "HubSpot",
          description: "Push rows as contacts or companies.",
          keyEnv: "HUBSPOT_ACCESS_TOKEN",
          signupUrl: "https://developers.hubspot.com/docs/apps/developer-platform/build-apps/authentication/account-service-keys",
          keySource: source("hubspot", "HUBSPOT_ACCESS_TOKEN"),
        },
        {
          id: "salesforce",
          name: "Salesforce",
          description: "Push rows as leads, contacts or accounts.",
          keyEnv: "SALESFORCE_CLIENT_SECRET",
          signupUrl: "https://help.salesforce.com/s/articleView?id=xcloud.external_client_apps.htm",
          // Ready only with all three; the secret's source is what the key row shows.
          keySource: this.salesforceCredentials() ? source("salesforce", "SALESFORCE_CLIENT_SECRET") : null,
          /** Not secret: shown so people can check which org and app they connected. */
          domain: this.store.getSetting("salesforce_domain") ?? (this.env.SALESFORCE_DOMAIN || null),
          clientId: this.store.getSetting("salesforce_client_id") ?? (this.env.SALESFORCE_CLIENT_ID || null),
          secretSource: source("salesforce", "SALESFORCE_CLIENT_SECRET"),
        },
      ],
      /** Only the host: webhook URLs (Slack's included) are secrets. */
      signalWebhook: (() => {
        const url = this.signalWebhook();
        try {
          return url ? new URL(url).host : null;
        } catch {
          return null;
        }
      })(),
      signalWebhookSource: this.store.getSetting("signal_webhook") ? "settings" : this.env.DUST_SIGNAL_WEBHOOK ? "env" : null,
      /** Names only, for the HTTP column editor. */
      secrets: this.secretNames(),
    };
  }

  /** Where signals are POSTed. Settings page wins over DUST_SIGNAL_WEBHOOK. */
  signalWebhook(): string | undefined {
    return this.store.getSetting("signal_webhook") ?? (this.env.DUST_SIGNAL_WEBHOOK || undefined);
  }

  update(patch: {
    keys?: Record<string, string | null>;
    aiModel?: string | null;
    signalWebhook?: string | null;
    salesforce?: { domain?: string | null; clientId?: string | null };
  }) {
    if (patch.salesforce?.domain !== undefined) {
      const raw = patch.salesforce.domain?.trim() || null;
      this.store.setSetting("salesforce_domain", raw && salesforceDomain(raw));
    }
    if (patch.salesforce?.clientId !== undefined) {
      const id = patch.salesforce.clientId?.trim() || null;
      if (id && (id.length > 255 || /\s/.test(id))) throw new Error("the Salesforce consumer key looks wrong");
      this.store.setSetting("salesforce_client_id", id);
    }
    if (patch.signalWebhook !== undefined) {
      const url = patch.signalWebhook?.trim() || null;
      if (url && !/^https?:\/\/[^\s/]+/i.test(url)) throw new Error("signal webhook must be an http:// or https:// URL");
      if (url && url.length > 2000) throw new Error("signal webhook URL is too long");
      this.store.setSetting("signal_webhook", url);
    }
    const allowed = new Set([...providerList().filter((p) => p.keyEnv).map((p) => p.id), "anthropic", "hubspot", "salesforce"]);
    for (const [id, value] of Object.entries(patch.keys ?? {})) {
      if (!allowed.has(id)) throw new Error(`unknown key: ${id}`);
      this.store.setSetting(`key:${id}`, value?.trim() || null);
    }
    if (patch.aiModel !== undefined) this.store.setSetting("ai_model", patch.aiModel?.trim() || null);
  }
}
