# Changelog

All notable changes to Dust are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and versions follow [Semantic Versioning](https://semver.org/).

## [0.1.0] - 2026-12-29

First public release.

### Added

- Spreadsheet UI: CSV import (up to 50,000 rows), inline editing, rows and columns, a virtualized grid, keyboard
  navigation, resizable columns, CSV export with formula-injection protection.
- Column types: text, formula (domain, first/last name, lower, trim, templates), enrichment and AI research.
- Waterfall enrichment with recipes for work email, person, company and email verification. Providers: company
  website, email pattern, MX check (free), Hunter, Apollo and People Data Labs.
- Per-cell provenance: every provider tried, its result, confidence, time and credits.
- AI research columns with Claude, optional web search, effort control and source citations.
- 30-day provider cache shared across columns, retries with backoff, per-provider concurrency limits.
- Live updates across tabs over Server-Sent Events.
- Bring-your-own-keys settings; keys never reach the browser. Optional `DUST_TOKEN` access token.
- SSRF protection for the website reader, response size limits.
- Docker image, Docker Compose file, CI with unit, smoke, browser and Docker checks.

[0.1.0]: https://github.com/preethamsridhar/dust/releases/tag/v0.1.0
