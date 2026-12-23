# Supply & Demand Zones

A self-hosted dashboard that maps **supply and demand zones** from volume profiles for the stocks you track, and flags the ones trading inside a zone. Around that core it adds an insider-trade feed, bond yields and macro bond-flow views. It is written in Go, stores everything in a local SQLite file and serves a plain HTML/JS frontend with no build step.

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

You can also add tickers while the dashboard runs, with no restart: type one into **Add ticker** on the list page, or click **+ Track** next to any company on the insider feed. Its price history downloads straight away, and the background worker fills in fundamentals, company data, insider trades, bonds and short volume within a minute or so. The worker refreshes prices every 5 minutes, insider trades and bonds every 6 hours, fundamentals every 12 hours and company data once a day, so a longer list does not multiply requests.

On Windows, `scripts/start-dashboard.ps1` rebuilds and launches the dashboard, which suits a startup task.

## How the zones work

For each symbol the dashboard takes the last `-lookback` daily bars (500 by default) and splits their full high-to-low price range into `-resolution` equal levels (50 by default). It then counts volume the way the LuxAlgo Supply and Demand indicator does on a daily chart:

- For **supply**, a day's whole volume counts at the level that holds its **high**.
- For **demand**, a day's whole volume counts at the level that holds its **low**.
- A high or low exactly on the edge of a level is not counted, so the days that set the range high and low add nothing to their own zone. The oldest bar in the lookback counts only toward the range and the total volume.

Zones are where that count passes `-threshold` (10% by default) of all volume:

| Zone | Where it sits | How it is found |
| --- | --- | --- |
| **Supply** | Top of the range | Walk down from the highest price, adding up the volume of days whose high is in each level, until it passes the threshold. The zone runs from that level up to the range high. |
| **Demand** | Bottom of the range | Walk up from the lowest price in the same way, using each day's low. The zone runs from the range low to the top of that level. |
| **Equilibrium** | Middle of the range | The midpoint between range high and low, shown when both zones exist. |

Supply is where sellers have historically unloaded near the highs, and demand is where buyers have stepped in near the lows. A stock whose last close lands inside the demand zone is labelled `demand`, and one inside the supply zone is labelled `supply`. The screener and both tabs of the perps page show this as a **Supply** or **Demand** tag. It is separate from the zone percentage, which only says where the price sits between the low and the high and does not use volume.

Polymarket perps are tagged by comparing the mark price with zones built from Yahoo daily bars for the same ticker. A perp without matching Yahoo history, such as a private company, gets no tag.

**Deep demand** is the strongest signal: the price is in the bottom `-alert-depth` fraction of the demand zone (5% by default), close to the range low where past buyers were most active. The screener flags it, and the perps page tags it **Deep demand**.

Zones are recomputed from the stored bars on every request, so changing `-lookback`, `-threshold` or `-resolution` and restarting takes effect immediately. The logic lives in [internal/zones/zones.go](internal/zones/zones.go).

## Pages

| Page | What it shows |
| --- | --- |
| `list.html` (home) | Screener of every tracked symbol: current zone, position in the range, analyst rating and targets, with notes and favorites. |
| `chart.html` | Price chart with the supply and demand zones, an equilibrium line and the volume profile. Range buttons such as 2Y are available. |
| `feed.html` | Latest insider trades across the market, served from a daily-refreshed 30-day dataset saved in SQLite. |
| `steady.html` | Steady climbers: stocks with a smooth two-year uptrend and shallow drawdowns, with a toggle to filter to the steadiest. |
| `japan.html` | Japanese and US portfolio-investment flows by region and country, from BoJ and Treasury TIC data. |
| `perps.html` | Price changes in two tabs. **Polymarket perps** shows every perp on 4h candles. **Your stocks** shows your other tracked stocks on daily bars. Each row has zones (the position in each period's price range) and price changes from the last hour (or day, for stocks) up to two years. Click a row for a price and RSI chart; star assets to filter them. |

Clicking a ticker on any page opens the list view scrolled to that stock, with its row highlighted. If the stock is not tracked yet, the list view offers to add it. On the list view itself, a ticker opens its chart. Crypto perps open as their Yahoo pair, such as `BTC-USD`.

## Short selling

Every tracked stock gets three short-selling readings, on the screener and in a **Short Selling** card and pane on the chart page:

- **Short volume**: the share of the day's FINRA-reported volume marked as short sales, from FINRA's free daily Reg SHO file (published the same evening, around 6 to 8 pm New York time), next to its own 20-day average. Around 40–50% is normal, because market makers short to fill buy orders, so the screener highlights a day only when it is `-short-spike-pts` (10) points above the stock's own average. A background job downloads one file per trading day, newest first, and backfills `-short-history-days` (730 calendar days) on first run; each file covers every US ticker, but only tracked symbols are kept.
- **Short interest**: short % of float, days to cover and the change in shares short vs the prior month, from Yahoo's copy of the twice-monthly exchange report, so it lags by about two weeks.
- **SSR**: an `SSR` badge while the Short Sale Restriction (Reg SHO Rule 201) applies, computed from the daily bars: a low 10% or more under the prior close restricts short sales for the rest of that day and the next.

A **Trapped shorts** signal fires on a day when short volume spikes `-short-spike-pts` above its average on at least 1.5x the 20-day average volume, yet the stock closes up: heavy shorting failed to push it down. It shows as a badge on the screener and as arrows on the chart pane.

## Perps

The perps watcher loads 4h candles for every Polymarket perp every `-perps-refresh` (10 minutes), computes RSI (`-perps-rsi-period`, 14) and a simple moving average of RSI (`-perps-rsi-ma`, 14). The latest value includes the forming candle at the current mark price. RSI appears in the chart that opens when you click a row, with lines at `-perps-rsi-low` (17) and `-perps-rsi-high` (83).

The change columns, **1h** to **2y**, compare the current mark price with the price that long ago. Up to 7d they use a week of 15-minute candles kept in memory, and beyond that the 4h candles. For dates before Polymarket listed the asset they use Yahoo daily closes for the same ticker, fetched twice a day and ignored when the latest close is more than 25% away from the mark price. An asset with no price that far back shows a dash.

Each column leads with the **zone** for that period, with the price change below it. The zone is where the price sits between the period's low (0%) and high (100%), orange below 50% and blue from 50% up. It uses the same candles as the change. Clicking a column sorts by zone, or by change if you flip the **Sort columns by** switch.

By default it watches BTC, ETH and XRP plus every stock (`equity`) and private company (`pre_ipo`, such as OPENAI) perp. The list of perps is reloaded on every refresh, so new listings in those categories appear on their own. Change the symbols with `-perps-symbols BTC,ETH,SOL`, the categories watched in full with `-perps-categories equity,pre_ipo,index` (empty for none), or turn it off with `-perps=false`.

The **Your stocks** tab shows changes from **1d** to **2y** for every tracked stock that is not a Polymarket stock or index perp, using the daily bars the dashboard already downloads, so it adds no fetching. Stocks in the bottom of their demand zone get a **Deep demand** tag. A stock that is listed on Polymarket appears only on the perps tab. Its columns count trading days (1m is 21, 1y is 252). The RSI levels and lengths in its charts follow the `-perps-rsi-*` flags.

## Data sources

| Data | Source |
| --- | --- |
| Daily prices, company profile, fundamentals, analyst ratings, peers | Yahoo Finance |
| Insider trades | OpenInsider |
| Corporate bond trades | FINRA |
| Daily short sale volume | FINRA Reg SHO daily files |
| Japan balance-of-payments portfolio flows | Bank of Japan |
| US cross-border securities holdings | US Treasury TIC |
| Perpetual futures prices and candles | Polymarket perps public API |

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
| `-short-history-days` | `730` | Calendar days of FINRA daily short volume to backfill (0 turns it off) |
| `-short-spike-pts` | `10` | Points above its 20-day average that count as a short volume spike |

## Development

```bash
go test ./...
```

## Disclaimer

This is a research tool, not financial advice. Volume-profile zones describe where trading happened in the past and do not predict where price will go.
