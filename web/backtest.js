const BT_HOLDS = {
  perps: [[1, '4 hours'], [3, '12 hours'], [6, '1 day'], [12, '2 days'], [18, '3 days'], [42, '1 week']],
  stocks: [[1, '1 trading day'], [2, '2 trading days'], [3, '3 trading days'], [5, '1 week'], [10, '2 weeks']],
};
const BT_KEY = 'backtest.settings';

const btEls = {
  market: document.getElementById('bt-market'),
  hold: document.getElementById('bt-hold'),
  stake: document.getElementById('bt-stake'),
  fee: document.getElementById('bt-fee'),
  note: document.getElementById('bt-note'),
  stats: document.getElementById('bt-stats'),
  assets: document.getElementById('bt-assets'),
  trades: document.getElementById('bt-trades'),
  tradesTitle: document.getElementById('bt-trades-title'),
  chart: document.getElementById('bt-equity-chart'),
};

let btChart = null;
let btSeries = null;
let btRequest = 0;
let btStarted = false;

function btSettings() {
  return load(BT_KEY, { market: 'perps', hold: { perps: 6, stocks: 1 }, stake: 100, fee: 0 });
}

function btFillHolds(market, selected) {
  btEls.hold.innerHTML = BT_HOLDS[market]
    .map(([v, label]) => `<option value="${v}"${v === selected ? ' selected' : ''}>${label}</option>`)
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
  const span = d.from && d.to ? `${btDate(d.from)} → ${btDate(d.to)}` : '';
  const unit = d.market === 'stocks' ? 'day' : '4h candle';
  btEls.note.textContent = `${d.assets} assets, ${span}. A trade opens at the close of every ${unit} where the closed-${unit} signal switches to LONG or SHORT (the same moments an alert email goes out), and closes ${d.holdLabel} later at that candle's close. RSI ${p.Period}, MA ${p.MAPeriod}, levels ${p.Low}/${p.High}, extreme window ${p.Window}. $${d.stake} per trade, ${d.feePct}% fee per side, no slippage or funding. ${s.openTrades ? `${s.openTrades} recent trade(s) still inside the hold period are left out.` : ''} Past results do not predict future ones.`;
  btEls.stats.innerHTML =
    btCard('All signals', s.all, `<dt>Max drawdown</dt><dd class="neg">${btMoney(-s.maxDrawdown)}</dd>`) +
    btCard('LONG signals', s.long) +
    btCard('SHORT signals', s.short);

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
      <td><span class="badge ${t.side}">${t.side === 'long' ? 'LONG' : 'SHORT'}</span></td>
      <td class="num">${fmtPrice(t.entryPrice)}</td>
      <td class="num">${fmtPrice(t.exitPrice)}${t.open ? ' <span class="muted">(open)</span>' : ''}</td>
      <td class="num ${btCls(t.returnPct)}">${btPct(t.returnPct)}</td>
      <td class="num ${btCls(pnl)}">${t.open ? '–' : btMoney(pnl)}</td>
    </tr>`;
  }).join('') : '<tr><td colspan="7" class="muted">No trades.</td></tr>';
}

async function btRun() {
  const settings = btSettings();
  const market = btEls.market.value;
  const hold = +btEls.hold.value;
  const stake = Math.max(+btEls.stake.value || 100, 1);
  const fee = Math.max(+btEls.fee.value || 0, 0);
  settings.market = market;
  settings.hold[market] = hold;
  settings.stake = stake;
  settings.fee = fee;
  save(BT_KEY, settings);

  const id = ++btRequest;
  btEls.note.textContent = 'Running backtest…';
  try {
    const resp = await fetch(`/api/backtest?market=${market}&hold=${hold}&stake=${stake}&fee=${fee}`);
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

window.openBacktest = () => {
  if (!btStarted) {
    btStarted = true;
    const settings = btSettings();
    btEls.market.value = settings.market;
    btFillHolds(settings.market, settings.hold[settings.market]);
    btEls.stake.value = settings.stake;
    btEls.fee.value = settings.fee;
    btEls.market.addEventListener('change', () => {
      btFillHolds(btEls.market.value, btSettings().hold[btEls.market.value]);
      btRun();
    });
    for (const el of [btEls.hold, btEls.stake, btEls.fee]) el.addEventListener('change', btRun);
  }
  btRun();
};
