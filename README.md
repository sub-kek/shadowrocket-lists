# Shadowrocket Rulesets

[Русский](README.ru.md)

[![Update status](https://github.com/sub-kek/shadowrocket-lists/actions/workflows/update.yml/badge.svg)](https://github.com/sub-kek/shadowrocket-lists/actions/workflows/update.yml)
[![MIT license](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Ready-to-use domain rulesets for Shadowrocket, generated from [V2Fly domain-list-community](https://github.com/v2fly/domain-list-community). The lists supply match conditions. You choose the routing policy when adding each list.

## Quick Start

1. Copy a RAW link from the catalog below.
2. In your active Shadowrocket configuration, add a rule of type `RULE-SET`, paste the URL, and choose a policy such as `PROXY`, `DIRECT`, or `REJECT`.
3. Place specific rules above broader ones and keep `FINAL` last. Select **Config** in Global Routing.

Alternatively, paste these rules into the `[Rule]` section of your configuration. Remove an existing `FINAL` if you adopt the one shown here. Set up and select your own proxy before using `PROXY`.

```ini
[Rule]
RULE-SET,https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/category-ads-all.list,REJECT
RULE-SET,https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/youtube.list,PROXY
FINAL,DIRECT
```

This example rejects matching ad domains, proxies remaining YouTube matches, and connects directly for everything else. Domain-based blocking can also reject shared service hosts. Put any needed exceptions above the blocking rule.

### Popular rulesets

| Ruleset | Direct RAW link |
| --- | --- |
| Advertising | [category-ads-all.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/category-ads-all.list) |
| YouTube | [youtube.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/youtube.list) |
| Telegram | [telegram.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/telegram.list) |
| Apple Music | [apple-music.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/apple-music.list) |
| Google | [google.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/google.list) |
| Russia | [category-ru.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/category-ru.list) |

Browse the [complete ruleset catalog](shadowrocket/) or use the [machine-readable catalog](shadowrocket/manifest.json). Lists stay under `shadowrocket/` on `master`.

### Attribute-specific rulesets

Attribute lists contain entries carrying the named V2Fly tag. Use them with `RULE-SET` in the same way as the primary lists.

| Ruleset | Direct RAW link |
| --- | --- |
| Google advertising | [google/ads.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/attributes/google/ads.list) |
| Google `@cn` | [google/cn.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/attributes/google/cn.list) |
| Apple `@cn` | [apple/cn.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/attributes/apple/cn.list) |
| Microsoft telemetry | [microsoft/telemetry.list](https://raw.githubusercontent.com/sub-kek/shadowrocket-lists/refs/heads/master/shadowrocket/attributes/microsoft/telemetry.list) |

A tag such as `@!cn` is a literal upstream label. Its `!cn.list` contains explicitly tagged entries. V2Fly uses `@-cn` in source includes to require absence of `@cn` and resolves that filter before publishing its release.

### Example configurations

- [Minimal](examples/minimal.conf) proxies YouTube and connects directly for everything else.
- [Ads](examples/ads.conf) uses `REJECT` for advertising matches and connects directly for everything else.
- [Russia](russia-example.cfg) routes the listed local names and address ranges directly, uses `REJECT-DROP` to drop ad traffic, then routes Russian domain and `GEOIP,RU` matches directly. Everything else uses the proxy. The address rules with `no-resolve` use IPs already available to Shadowrocket. GEOIP depends on the app's IP database and may resolve a hostname.
- [Russia, selective proxy](examples/russia-selective.conf) proxies YouTube and Telegram and connects directly for everything else.

These are `[Rule]` examples. Merge them with your existing configuration to keep your DNS, fallback DNS, and IPv6 settings. The Russia example routes selected private IPv4 and IPv6 ranges inside the rules section. TUN exclusions are configured separately, so retain any your network requires. See the [Shadowrocket community configuration guide](https://github.com/free-nodes/shadowrocket/blob/main/docs/shadowrocket_manual.md).

## How lists are generated

| V2Fly | Shadowrocket | Match |
| --- | --- | --- |
| `full:` | `DOMAIN` | Exact hostname |
| `domain:` | `DOMAIN-SUFFIX` | Domain and its subdomains |
| `keyword:` | `DOMAIN-KEYWORD` | Substring in the hostname |

The generator downloads `dlc.dat_plain.yml` and its SHA-256 checksum from the same [V2Fly release](https://github.com/v2fly/domain-list-community/releases/latest). The YAML comes from upstream's compiled `dlc.dat`. It includes resolved includes and affiliations, and retains the tags needed for positive attribute selection. The generator filters by tag first, then removes duplicate rules and exact or suffix matches covered by a DNS label-boundary suffix. Keywords are deduplicated independently. Lists are sorted by match value and then by rule type.

V2Fly `regexp:` rules match hostnames. Shadowrocket documents URL regex and [hostname wildcards](https://t.me/s/ShadowrocketNews/966). URL matching has a different scope, and the published wildcard syntax does not establish equivalence for V2Fly expressions. Expressions are skipped and counted in the manifest, including combinations for which no list can be exported.

GitHub Actions is scheduled daily at **20:00 UTC** and can also be run manually. It publishes only after the Go checks, staged generation, and validation succeed.

## Local generation

Install the Go version in [go.mod](go.mod) or a newer supported version. From the repository root, run `go run .` to update `shadowrocket/`. To generate elsewhere or work offline with a saved V2Fly YAML export:

```sh
go run . --output ./preview
go run . --source ./dlc.dat_plain.yml --output ./preview
go run . --validate --output ./preview
```

Use a dedicated output directory. Successful generation replaces it as a unit and removes stale generated files. The generator retains the previous output if input, generation, or validation fails. A process killed during the directory swap can leave a `.<output>-stage-*/previous` backup and an `<output>.lock` directory beside the output. If the output is missing, restore the backup before clearing the lock. Clear the lock only after confirming that no generator is running.

### CLI reference

| Option | Behavior |
| --- | --- |
| `--source FILE` | Load a local V2Fly YAML export. The manifest records its computed checksum and identifies it as local. |
| `--release TAG` | Fetch a specific V2Fly release instead of the latest release. |
| `--output DIR` | Use a dedicated output directory. Default is `shadowrocket`. |
| `--validate` | Validate the existing manifest and lists offline. |
| `--verbose` | Print statistics for each generated or omitted ruleset. |
| `--max-drop PERCENT` | Set the allowed decrease in rule or ruleset counts. Default is 20%. The check applies to both primary counts and overall counts. |
| `--allow-large-drop` | Bypass the reduction check after reviewing an upstream change. The manual update workflow offers the same override. |
| `--help` | Show CLI usage. |

### Testing

```sh
gofmt -l *.go
go vet ./...
go test ./...
go test -race ./...
go build -o ./shadowrocket-lists .
```

Unit tests use fixed fixtures and a loopback HTTP server. To exercise a live release separately, generate into a new output directory and run `--validate` against it.

### Manifest

[`shadowrocket/manifest.json`](shadowrocket/manifest.json) records the schema version, source, release tag for a verified V2Fly download, and the source SHA-256. It lists each ruleset's relative path, byte size, checksum, rule counts by type, and skipped expression count. Attribute entries include the category and literal tag, and regex-only entries appear in `omitted_rulesets`. Totals count entries across all lists, so a rule occurring in both a primary list and an attribute list contributes to both. The manifest and lists are reproducible for identical input and settings.

## Credits and licensing

The generator is by **sub-kek** and is distributed under the [MIT license](LICENSE). Ruleset data comes from [V2Fly domain-list-community](https://github.com/v2fly/domain-list-community). Its MIT license and copyright notice are reproduced in [NOTICE](NOTICE).
