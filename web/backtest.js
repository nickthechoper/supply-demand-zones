const BT_HOLDS = {
  perps: [[1, '4 hours'], [3, '12 hours'], [6, '1 day'], [12, '2 days'], [18, '3 days'], [42, '1 week']],
  stocks: [[1, '1 trading day'], [2, '2 trading days'], [3, '3 trading days'], [5, '1 week'], [10, '2 weeks'], [20, '1 month (20 days)'], [40, '2 months (40 days)']],
};
const BT_SIGNALS = {
  perps: [['long', 'RSI LONG only (alerts)'], ['both', 'RSI LONG and SHORT']],
  stocks: [['rsi', 'RSI LONG (alerts)'], ['demand', 'Deep demand zone'], ['shorts', 'Trapped shorts'], ['all', 'All three']],
};
const BT_SIGNAL_NAMES = { rsi: 'RSI LONG', demand: 'Deep demand', shorts: 'Trapped shorts' };
const BT_KEY = 'backtest.settings.v2';

const btEls = {
  market: document.getElementById('bt-market'),
  hold: document.getElementById('bt-hold'),
  signal: document.getElementById('bt-signal'),
  single: document.getElementById('bt-single'),
  stake: document.getElementById('bt-stake'),
  fee: document.getElementById('bt-fee'),
  note: document.getElementById('bt-note'),
  stats: document.getElementById('bt-stats'),
  checks: document.getElementById('bt-checks'),
  assets: document.getElementById('bt-assets'),
  trades: document.getElementById('bt-trades'),
  tradesTitle: document.getElementById('bt-trades-title'),
  chart: document.getElementById('bt-equity-chart'),
};

let btChart = null;
let btSeries = null;
let btRequest = 0;
let btStarted = false;
const BT_REFRESH_MS = 5 * 60 * 1000;

function btSettings() {
  return load(BT_KEY, { market: 'perps', hold: { perps: 6, stocks: 20 }, signal: { perps: 'long', stocks: 'rsi' }, single: true, stake: 100, fee: 0 });
}

function btFill(market, settings) {
  btEls.hold.innerHTML = BT_HOLDS[market]
    .map(([v, label]) => `<option value="${v}"${v === settings.hold[market] ? ' selected' : ''}>${label}</option>`)
    .join('');
  btEls.signal.innerHTML = BT_SIGNALS[market]
    .map(([v, label]) => `<option value="${v}"${v === settings.signal[market] ? ' selected' : ''}>${label}</option>`)
    .join('');
}

function btMoney(v) {
  if (v == null) return '–';
  const sign = v > 0 ? '+' : v < 0 ? '−' : '';
  return `${sign}$${Math.abs(v).toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;
}

function btPct(v, digits = 2) {
  return v == null ? '–' : `${v > 0 ? '+' : v < 0 ? '−' : ''}${Math.abs(v).toFixed(digits)}%`;
}

function btCls(v) {
  return v > 0 ? 'pos' : v < 0 ? 'neg' : '';
}

function btDate(unixOrIso, withTime) {
  const d = typeof unixOrIso === 'number' ? new Date(unixOrIso * 1000) : new Date(unixOrIso);
  return d.toLocaleString(undefined, withTime
    ? { day: 'numeric', month: 'short', year: '2-digit', hour: '2-digit', minute: '2-digit' }
    : { day: 'numeric', month: 'short', year: 'numeric' });
}

function btRenderChecks(d) {
  const c = d.checks;
  btEls.checks.classList.toggle('hidden', !c || !c.trades);
  if (!c || !c.trades) return;
  const cls = { 'Promising': 'good', 'Weak evidence': 'weak' }[c.verdict] || 'bad';
  const pShare = (c.pValue * 100).toFixed(c.pValue < 0.01 ? 1 : 0);
  const halves = (c.halves || []).filter(h => h.trades).map((h, i) =>
    `<div>${i ? 'Second' : 'First'} half: <span class="${btCls(h.avgPct)}">${btPct(h.avgPct)}</span> avg, <span class="${btCls(h.edgePct)}">${btPct(h.edgePct)}</span> vs random <span class="sub">(${h.trades} trades, ${btDate(h.from)} → ${btDate(h.to)})</span></div>`).join('');
  const neighbors = (c.neighbors || []).map(n =>
    `<div>Hold ${escapeHtml(n.label)}: <span class="${btCls(n.avgPct)}">${btPct(n.avgPct)}</span> avg <span class="sub">(${n.trades} trades)</span></div>`).join('') || '<div class="sub">No other hold to compare.</div>';
  const funding = d.market === 'perps'
    ? `<div><h4>Funding</h4><div>Avg funding per trade: <span class="${btCls(-c.fundingPct)}">${btPct(-c.fundingPct, 3)}</span></div><div class="sub">Already included in every return above. History covers ${c.fundingCoveredPct.toFixed(0)}% of trades${c.fundingCoveredPct < 99 ? '; the rest count as zero funding until the history finishes downloading' : ''}.</div></div>`
    : '';
  btEls.checks.innerHTML = `
    <div class="head"><span class="verdict ${cls}">${escapeHtml(c.verdict)}</span><span class="sub">Honest checks on ${c.trades} closed trades, after the fee you set${d.market === 'perps' ? ' and funding' : ''}.</span></div>
    ${c.reasons?.length ? `<ul>${c.reasons.map(r => `<li>${escapeHtml(r)}</li>`).join('')}</ul>` : '<ul><li>Beats random entries, makes money after costs, holds up in both halves and at nearby holds.</li></ul>'}
    <div class="grid">
      <div><h4>After costs</h4><div>Avg trade: <span class="${btCls(c.meanPct)}">${btPct(c.meanPct)}</span></div><div class="sub">t-stat ${c.tStat.toFixed(2)} (about 2 or more is meaningful)</div></div>
      <div><h4>Could it be luck?</h4><div>Random entries, same assets and hold: <span class="${btCls(c.randomMeanPct)}">${btPct(c.randomMeanPct)}</span></div><div>Edge: <span class="${btCls(c.edgePct)}">${btPct(c.edgePct)}</span> per trade</div><div class="sub">Random picks did at least this well in ${pShare}% of ${c.iterations.toLocaleString()} tries (under 5% is convincing).</div></div>
      <div><h4>Stable over time?</h4>${halves}</div>
      <div><h4>Depends on the exact hold?</h4>${neighbors}</div>
      ${funding}
    </div>`;
}

function btCard(title, s, extra = '') {
  if (!s.trades) return `<div class="bt-card"><h3>${title}</h3><div class="big muted">No trades</div></div>`;
  return `<div class="bt-card">
    <h3>${title}</h3>
    <div class="big ${btCls(s.pnl)}">${btMoney(s.pnl)}</div>
    <dl>
      <dt>Trades</dt><dd>${s.trades}</dd>
      <dt>Winners</dt><dd>${s.wins} (${s.winRate.toFixed(1)}%)</dd>
      <dt>Average per trade</dt><dd class="${btCls(s.avgPct)}">${btPct(s.avgPct)}</dd>
      <dt>Median per trade</dt><dd class="${btCls(s.medianPct)}">${btPct(s.medianPct)}</dd>
      <dt>Best / worst</dt><dd><span class="pos">${btPct(s.bestPct, 1)}</span> / <span class="neg">${btPct(s.worstPct, 1)}</span></dd>
      ${extra}
    </dl>
  </div>`;
}

function btEnsureChart() {
  if (btChart) return;
  btChart = LightweightCharts.createChart(btEls.chart, {
    autoSize: true,
    layout: { background: { color: '#0e1117' }, textColor: '#e6e6e6', fontSize: 11 },
    grid: { vertLines: { color: '#1c2128' }, horzLines: { color: '#1c2128' } },
    timeScale: { borderColor: '#2a3038', timeVisible: true, secondsVisible: false },
    rightPriceScale: { borderColor: '#2a3038', minimumWidth: 80 },
    handleScroll: { mouseWheel: false },
    handleScale: { mouseWheel: false, pinch: false },
  });
  btSeries = btChart.addBaselineSeries({
    baseValue: { type: 'price', price: 0 },
    topLineColor: 'rgba(38, 166, 154, 1)',
    topFillColor1: 'rgba(38, 166, 154, 0.28)',
    topFillColor2: 'rgba(38, 166, 154, 0.05)',
    bottomLineColor: 'rgba(239, 83, 80, 1)',
    bottomFillColor1: 'rgba(239, 83, 80, 0.05)',
    bottomFillColor2: 'rgba(239, 83, 80, 0.28)',
    lineWidth: 2,
    priceFormat: { type: 'custom', formatter: v => btMoney(v) },
  });
}

function btRender(d) {
  const s = d.summary;
  const p = d.params;
  const span = d.from && d.to ? `${btDate(d.from)} → ${btDate(d.to, d.market === 'perps')}` : '';
  const ran = d.runAt ? `Run at ${new Date(d.runAt * 1000).toLocaleTimeString()}, refreshes every 5 minutes. ` : '';
  const unit = d.market === 'stocks' ? 'day' : '4h candle';
  const what = {
    long: `the closed-${unit} RSI signal switches to LONG (the same moments an alert email goes out)`,
    both: `the closed-${unit} RSI signal switches to LONG or SHORT`,
    rsi: `the closed-${unit} RSI signal switches to LONG (the same moments an alert email goes out)`,
    demand: 'the close first lands in the bottom of its volume demand zone',
    shorts: `the FINRA short volume share jumps ${d.shortSpikePts} or more points above its 20-day average on at least 1.5x average volume, yet the stock closes up`,
    all: 'any of RSI LONG, deep demand or trapped shorts starts',
  }[d.signal];
  const rsiNote = ['demand', 'shorts'].includes(d.signal) ? '' : ` RSI ${p.Period}, MA ${p.MAPeriod}, levels ${p.Low}/${p.High}, extreme window ${p.Window}.`;
  const shortsNote = d.signal === 'shorts' || d.signal === 'all' ? ' Short volume covers only trades reported to FINRA, and only as far back as the dashboard has downloaded.' : '';
  const overlap = d.single ? ' While a trade is open, new signals on the same asset are skipped.' : ' Signals that come while a trade is open on the same asset start extra, overlapping trades.';
  btEls.note.textContent = `${ran}${d.assets} assets, ${span}. A trade opens at the close of every ${unit} where ${what}, and closes ${d.holdLabel} later at that ${unit}'s close.${overlap}${rsiNote}${shortsNote} $${d.stake} per trade, ${d.feePct}% fee per side, ${d.market === 'perps' ? 'hourly funding included, no slippage' : 'no slippage'}. ${s.openTrades ? `${s.openTrades} recent trade(s) still inside the hold period are left out.` : ''} Past results do not predict future ones.`;
  const allCard = btCard('All trades', s.all, `<dt>Max drawdown</dt><dd class="neg">${btMoney(-s.maxDrawdown)}</dd>`);
  if (d.market === 'perps') {
    btEls.stats.innerHTML = allCard + btCard('LONG signals', s.long) + (d.signal === 'both' ? btCard('SHORT signals', s.short) : '');
  } else {
    const keys = d.signal === 'all' ? ['rsi', 'demand', 'shorts'] : [];
    btEls.stats.innerHTML = allCard + keys.map(k => btCard(BT_SIGNAL_NAMES[k], d.bySignal?.[k] || { trades: 0 })).join('');
  }

  btRenderChecks(d);
  btEnsureChart();
  const shift = tzOffset();
  btSeries.setData((s.equity || []).map(pt => ({ time: pt.time + shift, value: pt.equity })));
  btChart.timeScale().fitContent();

  btEls.assets.innerHTML = d.perAsset.length ? d.perAsset.map(a => `<tr>
    <td><b>${escapeHtml(a.name)}</b>${a.title ? ` <span class="muted">${escapeHtml(truncate(a.title, 22))}</span>` : ''}</td>
    <td class="num">${a.stats.trades}${a.open ? ` <span class="muted">+${a.open} open</span>` : ''}</td>
    <td class="num">${a.stats.trades ? a.stats.winRate.toFixed(0) + '%' : '–'}</td>
    <td class="num ${btCls(a.stats.avgPct)}">${a.stats.trades ? btPct(a.stats.avgPct) : '–'}</td>
    <td class="num ${btCls(a.stats.pnl)}">${btMoney(a.stats.pnl)}</td>
  </tr>`).join('') : '<tr><td colspan="5" class="muted">No signals in this period.</td></tr>';

  const withTime = d.market === 'perps';
  btEls.tradesTitle.textContent = `Trades, newest first${d.truncated ? ' (latest 1000)' : ''}`;
  btEls.trades.innerHTML = d.trades.length ? d.trades.map(t => {
    const pnl = t.open ? null : t.returnPct / 100 * d.stake;
    return `<tr title="${escapeHtml(t.reason)}">
      <td>${btDate(t.entryTime, withTime)}</td>
      <td><b>${escapeHtml(t.asset)}</b></td>
      <td><span class="badge ${t.side}">${t.side === 'long' ? 'LONG' : 'SHORT'}</span>${d.market === 'stocks' ? ` <span class="muted">${escapeHtml(BT_SIGNAL_NAMES[t.signal] || t.signal)}</span>` : ''}</td>
      <td class="num">${fmtPrice(t.entryPrice)}</td>
      <td class="num">${fmtPrice(t.exitPrice)}${t.open ? ' <span class="muted">(open)</span>' : ''}</td>
      <td class="num ${btCls(t.returnPct)}">${btPct(t.returnPct)}</td>
      <td class="num ${btCls(pnl)}">${t.open ? '–' : btMoney(pnl)}</td>
    </tr>`;
  }).join('') : '<tr><td colspan="7" class="muted">No trades.</td></tr>';
}

async function btRun(quiet) {
  const settings = btSettings();
  const market = btEls.market.value;
  const hold = +btEls.hold.value;
  const signal = btEls.signal.value;
  const single = btEls.single.checked;
  const stake = Math.max(+btEls.stake.value || 100, 1);
  const fee = Math.max(+btEls.fee.value || 0, 0);
  settings.market = market;
  settings.hold[market] = hold;
  settings.signal[market] = signal;
  settings.single = single;
  settings.stake = stake;
  settings.fee = fee;
  save(BT_KEY, settings);

  const id = ++btRequest;
  if (!quiet) btEls.note.textContent = 'Running backtest…';
  try {
    const resp = await fetch(`/api/backtest?market=${market}&signal=${signal}&single=${single ? 1 : 0}&hold=${hold}&stake=${stake}&fee=${fee}`);
    if (!resp.ok) throw new Error(await resp.text());
    const d = await resp.json();
    if (id !== btRequest) return;
    if (d.error) {
      btEls.note.textContent = d.error;
      if (d.error.includes('loading')) setTimeout(() => id === btRequest && btRun(), 5000);
      return;
    }
    btRender(d);
  } catch (err) {
    if (id === btRequest) btEls.note.textContent = `Backtest error: ${err.message}`;
  }
}

setInterval(() => {
  if (btStarted && !document.hidden && !document.getElementById('backtest-view').classList.contains('hidden')) btRun(true);
}, BT_REFRESH_MS);

window.openBacktest = () => {
  if (!btStarted) {
    btStarted = true;
    const settings = btSettings();
    btEls.market.value = settings.market;
    btFill(settings.market, settings);
    btEls.single.checked = settings.single;
    btEls.stake.value = settings.stake;
    btEls.fee.value = settings.fee;
    btEls.market.addEventListener('change', () => {
      btFill(btEls.market.value, btSettings());
      btRun();
    });
    for (const el of [btEls.hold, btEls.signal, btEls.single]) el.addEventListener('change', () => btRun());
    let typing = 0;
    for (const el of [btEls.stake, btEls.fee]) {
      el.addEventListener('input', () => {
        clearTimeout(typing);
        if (el.value !== '' && el.checkValidity()) typing = setTimeout(() => btRun(), 500);
      });
      el.addEventListener('change', () => {
        clearTimeout(typing);
        btRun();
      });
    }
  }
  btRun();
};
