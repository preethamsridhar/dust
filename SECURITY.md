# Security policy

## Reporting a vulnerability

Please **don't open a public issue** for security problems. Use GitHub's private vulnerability reporting
(**Security → Report a vulnerability** on the repository). You'll get a reply within a week.

## How Dust is meant to be deployed

Dust is single-user, self-hosted software that holds API keys for paid services. Treat it like a database:

- By default it listens on `127.0.0.1` only, and the Docker Compose file publishes the port on localhost only.
- If anyone other than you can reach it, set `DUST_TOKEN` and put it behind HTTPS (a reverse proxy such as
  Caddy or nginx).
- Keys entered on the Settings page are stored in the SQLite file in plain text. Protect that file, or set keys
  through environment variables instead, which are never written to disk by Dust.

## What Dust does to protect you

- API keys never leave the server, and responses only say *whether* a key is set.
- The company-website reader only fetches public hosts: every redirect hop is resolved and refused if it points
  at a private, loopback, link-local or cloud-metadata address. Bodies are capped at 1 MB.
- The access token is compared in constant time.
- CSV exports neutralise spreadsheet formula injection.

Known limitation: the host check and the fetch resolve DNS separately, so a DNS-rebinding attacker who controls
a domain in your list could in theory race them. Run Dust where its network can't reach sensitive services if
that matters to you.
