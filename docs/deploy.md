# Deploy Dust for your team

This guide puts Dust on a small server of your own, at an address like `https://dust.yourcompany.com`, so your team
can sign in from anywhere. It assumes no server experience: if you can copy commands into a terminal, you can do it.
It takes about 30 minutes.

Just trying Dust on your own computer? You don't need any of this: see [Run it](../README.md#run-it) in the README.

## What you need, and what it costs

Dust itself is free (MIT license): no license fee, no per-seat charge. What you pay for is:

| What | Why | Roughly per month |
| --- | --- | --- |
| **A small server** | Runs Dust. 2 GB of memory is a comfortable start for a small team. | **€6 to $12** |
| **A domain name** | The address your team opens, with HTTPS. You may already own one: a subdomain of it is free. | ~$1 (~$10 to $15 a year) |
| **Data providers** (optional) | Hunter, Apollo, Prospeo and the rest. You bring your own keys and pay each one directly, on its own plan; many have free tiers. Dust adds nothing on top. | $0 and up |
| **AI columns** (optional) | Paid per use to Anthropic, by how many rows you run. | $0 and up |

So a team can run Dust for about **$7 to $15 a month**, plus whatever data it chooses to buy.

**No database to rent.** Dust keeps everything in one SQLite file inside its container. You don't need Amazon RDS,
Google Cloud SQL or any managed database; those would only add cost.

### Which server?

Any Linux server with Docker works. These are simple, fixed-price options (prices seen in early 2027; check the
provider's own page before you buy):

| Provider | Plan | Specs | Price |
| --- | --- | --- | --- |
| [Hetzner](https://www.hetzner.com/cloud) | CX23 | 2 vCPU, 4 GB | about €6 a month with its IPv4 address (sometimes out of stock) |
| [DigitalOcean](https://www.digitalocean.com/pricing/droplets) | Basic, 2 GB | 1 vCPU, 2 GB | about $12 a month |
| [AWS Lightsail](https://aws.amazon.com/lightsail/pricing/) | 2 GB | 2 vCPU, 2 GB | about $12 a month with an IPv4 address |

**AWS or Google Cloud?** Neither is needed, and both are harder to start with: their general-purpose virtual
machines (EC2, Compute Engine) bill storage and traffic separately, so the monthly total is harder to predict. If
your company is already on AWS, use **Lightsail**, its fixed-price option. Otherwise Hetzner or DigitalOcean is the
simplest.

Pick **Ubuntu 24.04** (or newer) as the operating system when you create the server.

## 1. Create the server

At your provider: create a server with Ubuntu, 2 GB of memory or more, and add your SSH key (the provider's page
explains how). Note its **public IP address**.

If the provider has a firewall, allow only ports **22** (SSH), **80** and **443** (the web). On Lightsail, add
HTTPS (443) under *Networking*; port 80 is open by default.

## 2. Point your domain at it

Where you manage your domain, add a DNS record:

| Type | Name | Value |
| --- | --- | --- |
| `A` | `dust` (for `dust.yourcompany.com`) | the server's IP address |

It can take a few minutes to work. Check with `ping dust.yourcompany.com` from your computer: it should show the
server's IP.

## 3. Install Docker and Dust

Connect to the server (`ssh root@<server IP>`, or the user your provider gave you), then:

```bash
# Docker, with its official install script
curl -fsSL https://get.docker.com | sh

# Dust
git clone https://github.com/preethamsridhar/dust.git
cd dust
cp .env.example .env
```

## 4. Set your domain and a token

Make a long random token, which stands in for an admin password until the first account exists:

```bash
openssl rand -hex 32
```

Open `.env` (`nano .env`; save with Ctrl+O, Enter, then Ctrl+X) and set:

```bash
DUST_DOMAIN=dust.yourcompany.com
DUST_TOKEN=<the token you just made>
```

Keep the token somewhere safe, like a password manager. You can add provider keys here too, or later in Dust's
Settings.

## 5. Start it

```bash
docker compose -f docker-compose.yml -f docker-compose.server.yml up -d
```

This builds Dust (a few minutes the first time) and starts it with [Caddy](https://caddyserver.com) in front.
Caddy gets a free HTTPS certificate for your domain and renews it by itself.

Open **https://dust.yourcompany.com**. If the page doesn't load yet, wait a minute for the certificate, and check
that step 2 works.

## 6. Create the first admin

1. Dust asks for the server's token: paste your `DUST_TOKEN`.
2. Open **People** in the left menu and add yourself: this first account is an admin.
3. Add your team, each with a role: **viewer** (reads), **editor** (edits and runs, which spends credits) or
   **admin** (also settings, keys and people).

From now on everyone signs in with their email and password. The token keeps working for scripts and the
command line. Single sign-on (Okta, Microsoft Entra ID, Google Workspace) is in
[Team accounts](../README.md#-team-accounts-viewers-editors-and-admins).

## 7. Back up every night

Everything is in one database file, so back it up. On the server, `crontab -e`, and add this line (use the full path
to your `dust` folder):

```bash
0 3 * * * cd /root/dust && docker compose -f docker-compose.yml -f docker-compose.server.yml exec -T dust sh -c 'mkdir -p /data/backups && /app/dust backup --dir /data/backups && find /data/backups -name "dust-backup-*.db" -mtime +14 -delete'
```

Every night at 3:00 it saves a consistent copy (`dust-backup-<time>.db`) while Dust keeps running, and keeps the
last 14 days. Those copies are on the same server, so also turn on your provider's **server backups or snapshots**
(about 20% of the server's price), or copy the files elsewhere. An admin can also download a backup any time from
**Settings → Download a backup**.

To restore one, see [Backups](../README.md#-backups).

## Updating

```bash
cd dust
git pull
docker compose -f docker-compose.yml -f docker-compose.server.yml up -d --build
```

Your data stays: it's in the `dust-data` volume, not in the container. Read the [changelog](../CHANGELOG.md) first.

## When something's wrong

| Problem | What to do |
| --- | --- |
| The page doesn't load | `docker compose -f docker-compose.yml -f docker-compose.server.yml ps`: both `dust` and `caddy` should be *running*. Check the DNS record (step 2) and that ports 80 and 443 are open. |
| "Your connection is not private" | Caddy couldn't get a certificate: usually DNS isn't pointing at the server yet, or port 80 is closed. `docker compose -f docker-compose.yml -f docker-compose.server.yml logs caddy` says why. |
| `set DUST_DOMAIN` or `set DUST_TOKEN` when starting | Fill that line in `.env` (step 4). |
| "With no sign-in, Dust only answers its own pages" | `DUST_TOKEN` isn't set: add it to `.env` and run step 5 again. |
| Anything else | `docker compose -f docker-compose.yml -f docker-compose.server.yml logs dust` |

## How big a server?

2 GB of memory is a comfortable start for a small team. Tables are virtualized in the browser, and one CSV import
takes up to 50,000 rows. Dust hasn't been load-tested with large teams yet: if it feels slow, resize the server to
the next plan (your provider does this in a few clicks, keeping the disk), and please
[open an issue](https://github.com/preethamsridhar/dust/issues) with what you see.
