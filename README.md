# Supply & Demand Zones

A self-hosted dashboard that maps **supply and demand zones** from volume profiles for the stocks you track, and flags the ones trading inside a zone. Around that core it adds an insider-trade feed, bond-yield alerts and macro bond-flow views. It is written in Go, stores everything in a local SQLite file and serves a plain HTML/JS frontend with no build step.

## Quick start

```bash
go run ./cmd/dashboard
```

Then open http://localhost:8080. It tracks `MCD,GRAB,JOBY` by default; the background worker downloads price history on first launch, so give it a moment.

```bash
go run ./cmd/dashboard -symbols AAPL,MSFT,NVDA
go run ./cmd/dashboard -symbols-csv my-tickers.csv
```

The CSV only needs a `Symbol` column. Symbols you add are remembered in the database.

On Windows, `scripts/start-dashboard.ps1` rebuilds and launches the dashboard, which suits a startup task.

## How the zones work

For each symbol the dashboard takes the last `-lookback` daily bars (500 by default) and builds a **volume profile**:

1. The full high-to-low price range is split into `-resolution` equal price bins (50 by default).
2. Each bar's volume is spread across the bins its high-low range overlaps, in proportion to the overlap.
3. Each bin ends up with the volume traded at that price level.

Zones are then read off the profile using `-threshold` (10% by default):

| Zone | Where it sits | How it is found |
| --- | --- | --- |
| **Supply** | Top of the range | Walk down from the highest price, adding up volume until it passes 10% of all volume. The zone runs from that bin up to the range high. |
| **Demand** | Bottom of the range | Walk up from the lowest price in the same way. The zone runs from the range low to the top of that bin. |
| **Equilibrium** | Middle of the range | The midpoint between range high and low, shown when both zones exist. |

Supply is where sellers have historically unloaded near the highs, and demand is where buyers have stepped in near the lows. A stock whose last close lands inside the demand zone is labelled `demand`, and one inside the supply zone is labelled `supply`.

**Deep demand** is the strongest signal: the price is in the bottom `-alert-depth` fraction of the demand zone (5% by default), close to the range low where past buyers were most active. Those are the ones that trigger email alerts.

Zones are recomputed from the stored bars on every request, so changing `-lookback`, `-threshold` or `-resolution` and restarting takes effect immediately. The logic lives in [internal/zones/zones.go](internal/zones/zones.go).

## Pages

| Page | What it shows |
| --- | --- |
| `list.html` (home) | Screener of every tracked symbol: current zone, position in the range, analyst rating and targets, with notes and favorites. |
| `chart.html` | Price chart with the supply and demand zones, an equilibrium line and the volume profile. Range buttons such as 2Y are available. |
| `insider.html` | Insider trades for a given symbol. |
| `feed.html` | Latest insider trades across the market, served from a daily-refreshed 30-day dataset saved in SQLite. |
| `steady.html` | Steady climbers: stocks with a smooth two-year uptrend and shallow drawdowns, with a toggle to filter to the steadiest. |
| `japan.html` | Japanese and US portfolio-investment flows by region and country, from BoJ and Treasury TIC data. |

## Alerts

Email alerts switch on when SMTP is configured. Without it, the dashboard still runs normally.

- **Demand zone alerts**: sent when a tracked stock enters the deep part of its demand zone.
- **Bond yield alerts**: sent when a company's headline bond yield moves by `-alert-bond-sigma` times its typical move (3x by default, and at least `-alert-bond-min-bp` basis points) over 1 or 5 trading days. Set sigma to `0` to turn these off.

Configure SMTP with `config/mail.json` (git-ignored):

```json
{ "host": "smtp.gmail.com", "port": 587, "user": "you@example.com", "pass": "app-password" }
```

Flags (`-alert-smtp-host`, `-alert-smtp-user`, `-alert-to`, `-alert-cc`, `-alert-bcc` and so on) override the file, and the `ALERT_SMTP_PASSWORD` environment variable overrides the password. With no `-alert-to`, alerts go to the sender address.

## Data sources

| Data | Source |
| --- | --- |
| Daily prices, company profile, fundamentals, analyst ratings, peers | Yahoo Finance |
| Insider trades | OpenInsider |
| Corporate bond trades | FINRA |
| Japan balance-of-payments portfolio flows | Bank of Japan |
| US cross-border securities holdings | US Treasury TIC |

All of it is public data fetched at a polite pace (`-fetch-pacing`, one second by default) and cached locally.

## Options

Run `go run ./cmd/dashboard -h` for the full list. The common ones:

| Flag | Default | Meaning |
| --- | --- | --- |
| `-symbols` | `MCD,GRAB,JOBY` | Tickers to track |
| `-symbols-csv` | | Import tickers from a CSV with a `Symbol` column |
| `-lookback` | `500` | Daily bars used to build zones |
| `-threshold` | `10` | Volume percentage that defines a zone edge |
| `-resolution` | `50` | Price bins in the volume profile |
| `-chart-bars` | `800` | Bars sent to the chart |
| `-fetch-range` | `5y` | Yahoo history range to download |
| `-addr` | `:8080` | Address to serve on |
| `-db` | `data/dashboard.db` | SQLite database path |
| `-log-file` | `data/dashboard.log` | Log file |

## Development

```bash
go test ./...
```

## Disclaimer

This is a research tool, not financial advice. Volume-profile zones describe where trading happened in the past and do not predict where price will go.
