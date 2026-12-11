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

You can also add tickers while the dashboard runs, with no restart: type one into **Add ticker** on the list page, or click **+ Track** next to any company on the insider feed. Its price history downloads straight away, and the background worker fills in fundamentals, company data, insider trades, bonds and short volume within a minute or so. The worker refreshes prices every 5 minutes, insider trades and bonds every 6 hours, fundamentals every 12 hours and company data once a day, so a longer list does not multiply requests.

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
| `perps.html` | RSI long/short signals in two tabs. **Polymarket perps** shows every perp on 4h candles. **Your stocks** shows your other tracked stocks on daily bars. Each row has RSI, its moving average, the gap between them, recent moves and a recommendation. Click a row for a price and RSI chart; star assets to filter them. |

## Short selling

Every tracked stock gets three short-selling readings, on the screener and in a **Short Selling** card and pane on the chart page:

- **Short volume**: the share of the day's FINRA-reported volume marked as short sales, from FINRA's free daily Reg SHO file (published the same evening, around 6 to 8 pm New York time), next to its own 20-day average. Around 40–50% is normal, because market makers short to fill buy orders, so the screener highlights a day only when it is `-short-spike-pts` (10) points above the stock's own average. A background job downloads one file per trading day, newest first, and backfills `-short-history-days` (730 calendar days) on first run; each file covers every US ticker, but only tracked symbols are kept.
- **Short interest**: short % of float, days to cover and the change in shares short vs the prior month, from Yahoo's copy of the twice-monthly exchange report, so it lags by about two weeks.
- **SSR**: an `SSR` badge while the Short Sale Restriction (Reg SHO Rule 201) applies, computed from the daily bars: a low 10% or more under the prior close restricts short sales for the rest of that day and the next.

A **Trapped shorts** signal fires on a day when short volume spikes `-short-spike-pts` above its average on at least 1.5x the 20-day average volume, yet the stock closes up: heavy shorting failed to push it down. It shows as a badge on the screener, as arrows on the chart pane, and as a **Trapped shorts** option in the stock backtest on the perps page. No email alert goes out for it; check the backtest first.

## Alerts

Email alerts switch on when SMTP is configured. Without it, the dashboard still runs normally. By default only the position emails go out; every other alert below is off until you turn it on with its flag.

- **Position emails** (default): they follow the stock positions on the Running tab, so you only hear about trades the backtest would take. An **Opened** email goes out once when an RSI LONG or deep demand position opens at a daily close, with the entry price, the sell date and that signal's backtested average and win rate. A **Sell today** email goes out on the day its `-stock-alert-hold` (20) trading-day hold ends, with the return so far. Positions are checked every 15 minutes. On the first run only positions opened in the last 4 days get an Opened email; older ones still get their sell reminder. Turn them off with `-position-alerts=false`, which brings back the two older emails below.
- **Demand zone alerts** (only with `-position-alerts=false`): sent when a tracked stock's latest price enters the deep part of its demand zone, during the trading day.
- **Bond yield alerts** (only with `-bond-alerts`): sent when a company's headline bond yield (the daily median of its FINRA TRACE trades) makes a move worth a look. Two rules can fire, and the email says which one did and why:
  - **Building trend**: over the last `-alert-bond-trend-days` (10) trading days the yield moved at least `-alert-bond-trend-sigma` (2) times its typical move over that span and at least `-alert-bond-min-bp` (50) basis points, it moved that way on at least `-alert-bond-trend-share` (60%) of the days, the second half of the window moved at least as far as the first (the pace is picking up), and no single day makes up more than half of the move. Set the days to `0` to turn this rule off.
  - **Sharp jump**: the yield moved `-alert-bond-sigma` (3) times its typical move, and at least `-alert-bond-min-bp`, over 1 or 5 trading days, and the latest day's yield is the median of at least `-alert-bond-min-trades` (3) trades, so one odd trade cannot set it off. Set sigma to `0` to turn this rule off.

  The email shows the level before the move, the change and the new level, a small chart of the last month of daily yields (an inline PNG, so it shows without loading external images), the recent daily yields with trade counts, and a plain-text version. After an alert the bond stays quiet in that direction until the yield settles (no 1, 5, 10 or 20 trading day move of `-alert-bond-min-bp` or more), so one move sends one email.
- **Perps alerts** (only with `-perps-alerts`; the signal failed the honest backtest checks): one email per new 4h LONG setup on Polymarket perps (see below). After an alert, the same perp stays quiet for `-perps-alert-hold` (24h, the holding time that backtested best). SHORT setups lost money in backtests, so they are only emailed with `-perps-alert-shorts`. Add `-perps-alert-watch` to also be told when RSI first reaches an extreme.
- **Stock alerts** (only with `-position-alerts=false`): one email when a tracked stock's closed daily RSI signal turns LONG. The emails suggest holding about `-stock-alert-hold` (20) trading days. Turn them off with `-stock-alerts=false`. The first check of each stock after start-up only records its state, so a restart does not resend old signals.

Configure SMTP with `config/mail.json` (git-ignored):

```json
{ "host": "smtp.gmail.com", "port": 587, "user": "you@example.com", "pass": "app-password" }
```

Flags (`-alert-smtp-host`, `-alert-smtp-user`, `-alert-to`, `-alert-cc`, `-alert-bcc` and so on) override the file, and the `ALERT_SMTP_PASSWORD` environment variable overrides the password. With no `-alert-to`, alerts go to the sender address.

## Perps RSI signals

The perps watcher loads 4h candles for every Polymarket perp every `-perps-refresh` (10 minutes), computes RSI (`-perps-rsi-period`, 14) and a simple moving average of RSI (`-perps-rsi-ma`, 14), and labels each asset:

| Signal | Rule |
| --- | --- |
| **LONG** | RSI touched `-perps-rsi-low` (17) or lower within the last `-perps-window` candles (6 = 24h), and RSI is now rising and turning up against its MA. |
| **SHORT** | RSI touched `-perps-rsi-high` (83) or higher within the window, and RSI is now falling and rolling over against its MA. |
| Oversold / Overbought, wait for turn | RSI is at the extreme but still moving with the trend. |
| Neutral | None of the above. |

The signal column and the emails use closed candles only; the Live column includes the forming candle at the current mark price. An alert fires once per setup and re-arms when the asset leaves it. By default it watches BTC, ETH and XRP plus every stock (`equity`) perp. Change the symbols with `-perps-symbols BTC,ETH,SOL`, the categories watched in full with `-perps-categories equity,index` (empty for none), or turn it off with `-perps=false`.

The **Backtest** tab replays those rules over the loaded history: it opens a trade at the close of every candle where the closed-candle signal switches to LONG (or SHORT too, if you pick it) and closes it after the chosen hold period. For stocks you can also test deep demand (the close first reaching the bottom `-alert-depth` of the demand zone, with zones recomputed from past bars only), and trapped shorts, or all three together. With "One trade per asset at a time" (on by default), signals that arrive while a trade on the same asset is open are skipped, which is how the alerts behave. You set the stake per trade and a fee per side. It shows total P&L, win rate and average return for longs and shorts, a cumulative P&L curve, results per asset and every trade. Slippage and funding are not included. Perps backtests use every 4h candle the API has (paged 1000 at a time and kept in the database; `-perps-history` caps it); stock backtests use up to 1000 daily bars. Each asset's signals are cached against its latest bar, so changing the hold period or refreshing only recomputes assets that got new data.

Under the results, **honest checks** judge whether the signal looks real, using the fee you set. Perps trades are charged the actual hourly funding from the stored history (longs pay positive funding, shorts receive it). The checks are: the average trade after costs and its t-stat; a luck test that draws 2,000 sets of random entries on the same assets with the same hold and costs, and reports how often they did at least as well (under 5% is convincing); the edge over random entries in the first and second half of the period; and the average at half and double the hold. The verdict is *Promising* when every check passes, *Weak evidence* when the luck test is under 20% and trades still make money, *Looks like luck* otherwise, and *Too few trades to tell* below 30 closed trades. The stock universe is your current watch list, so delisted names are missing; the random-entry baseline uses the same stocks, which removes some but not all of that bias.

The **Funding** tab tracks the carry side of every perp. Each 10-minute refresh records the mark price, Polymarket's index price for the real asset, the funding rate, open interest and long/short account counts in `perp_ticks`. A background sync downloads each perp's hourly funding history back to its listing into `perp_funding` (slowly, to stay under the API's rate limit; the first full backfill takes about 40 minutes), then keeps it current. The tab shows funding as an APR (hourly rate × 8,760) now and averaged over 24h, 7d, 30d and since listing, the share of the last 30 days' hours where longs paid, the premium of the perp over its index now and over 24h, the largest gap in the last 7 days, and open interest. Funding history starts at listing; premium history starts when the tracker first ran.

The **Running** tab lists the trades those backtests still hold today, as if you had followed every signal: perps RSI LONG for `-perps-alert-hold` (24h) and the stock RSI LONG and deep demand signals (the two that pass the honest checks) for `-stock-alert-hold` (20 trading days), one position per asset at a time. Each row shows the entry, the current price and return, the backtested average return for that signal as a reference target, the sell date and the time left. The method has no profit target or stop: you sell at the close when the time runs out. Positions whose sell date passed more than 3 days ago are hidden, since that means the price data stopped updating.

The **Your stocks** tab applies the same rules to every tracked stock that is not a Polymarket stock or index perp, using the daily bars the dashboard already downloads, so it adds no fetching. Stocks in the bottom of their demand zone get a **Deep demand** tag; "Signals only" keeps those too. Today's bar counts as closed once the session is over. A stock that is listed on Polymarket appears only on the perps tab. `-stocks-rsi-window` (3 trading days) sets how far back an RSI extreme still counts; the levels and lengths follow the `-perps-rsi-*` flags.

## Data sources

| Data | Source |
| --- | --- |
| Daily prices, company profile, fundamentals, analyst ratings, peers | Yahoo Finance |
| Insider trades | OpenInsider |
| Corporate bond trades | FINRA |
| Daily short sale volume | FINRA Reg SHO daily files |
| Japan balance-of-payments portfolio flows | Bank of Japan |
| US cross-border securities holdings | US Treasury TIC |
| Perpetual futures prices and 4h candles | Polymarket perps public API |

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
