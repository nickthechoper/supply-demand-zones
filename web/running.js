const RUN_SIGNAL_NAMES = { rsi: 'RSI LONG', demand: 'Deep demand', insider: 'Insider cluster', shorts: 'Trapped shorts' };
const RUN_REFRESH_MS = 60 * 1000;

const runEls = {
  note: document.getElementById('run-note'),
  stats: document.getElementById('run-stats'),
  rows: document.getElementById('run-rows'),
  empty: document.getElementById('run-empty'),
  count: document.getElementById('count-running'),
  signal: document.getElementById('run-signal'),
};

let runData = null;
let runStarted = false;
let runSignal = load('running.signal', 'all');

function runLeft(exitAt) {
  const ms = exitAt * 1000 - Date.now();
  if (ms <= 0) return 'Sell now';
  const h = ms / 3600000;
  if (h < 24) return `${Math.max(1, Math.round(h))}h`;
  const d = Math.floor(h / 24);
  const rem = Math.round(h - d * 24);
  return rem ? `${d}d ${rem}h` : `${d}d`;
}

function runWhen(t, market) {
  const d = new Date(t * 1000);
  const opts = market === 'perps'
    ? { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }
    : { month: 'short', day: 'numeric', weekday: 'short' };
  return d.toLocaleString(undefined, opts);
}

function runStatCard(title, big, rows, cls = '') {
  return `<div class="bt-card"><h3>${escapeHtml(title)}</h3><div class="big ${cls}">${big}</div><dl>${rows.map(([k, v]) => `<dt>${escapeHtml(k)}</dt><dd>${v}</dd>`).join('')}</dl></div>`;
}

function renderRunning() {
  if (!runData) return;
  const all = runData.trades;
  runEls.count.textContent = all.length ? `(${all.length})` : '';
  const counts = {};
  for (const t of all) counts[t.signal] = (counts[t.signal] || 0) + 1;
  if (runSignal !== 'all' && !counts[runSignal]) runSignal = 'all';
  runEls.signal.innerHTML = [['all', `All signals (${all.length})`], ...Object.keys(RUN_SIGNAL_NAMES).filter(k => counts[k]).map(k => [k, `${RUN_SIGNAL_NAMES[k]} (${counts[k]})`])]
    .map(([v, label]) => `<option value="${v}"${v === runSignal ? ' selected' : ''}>${escapeHtml(label)}</option>`).join('');
  const trades = runSignal === 'all' ? all : all.filter(t => t.signal === runSignal);
  runEls.note.textContent = `Assuming the backtested method works: every signal below fired recently and is still inside its holding window. Sell at the close when the time runs out (perps: ${runData.perpsHold} after the 4h RSI LONG; stocks: ${runData.stocksHold}). There is no profit target or stop in the method; "Target" is the average backtested return for that signal, shown for reference. One position per asset at a time, as in the backtest. Not financial advice.${runData.errors?.length ? ` Note: ${runData.errors.join('; ')}.` : ''}`;

  const winning = trades.filter(t => t.returnPct > 0).length;
  const avg = trades.length ? trades.reduce((s, t) => s + t.returnPct, 0) / trades.length : 0;
  const soon = trades.filter(t => t.exitAt * 1000 - Date.now() < 24 * 3600000).length;
  runEls.stats.innerHTML = [
    runStatCard('Open positions', String(trades.length), [
      ['Perps', String(trades.filter(t => t.market === 'perps').length)],
      ['Stocks', String(trades.filter(t => t.market === 'stocks').length)],
    ]),
    runStatCard('Average return so far', `${fmt(avg, 2, true)}%`, [
      ['In profit', `${winning} of ${trades.length}`],
    ], avg >= 0 ? 'pos' : 'neg'),
    runStatCard('Sell within 24h', String(soon), [
      ['Next exit', trades.length ? `${escapeHtml(trades[0].asset)} · ${runLeft(trades[0].exitAt)}` : '—'],
    ]),
  ].join('');

  runEls.rows.innerHTML = trades.map(t => {
    const pct = Math.min(100, Math.round(t.held / t.hold * 100));
    const toGo = t.targetPct - t.returnPct;
    const target = t.samples
      ? `<span title="Backtest: ${t.samples} trades, ${fmt(t.winRate, 0)}% won, median ${fmt(t.medianPct, 1, true)}%">${fmt(t.targetPct, 1, true)}%</span><div class="muted">${toGo > 0 ? `${fmt(toGo, 1)}% to go` : 'reached'}</div>`
      : '<span class="muted">n/a</span>';
    const unit = t.market === 'perps' ? 'candles' : 'days';
    return `<tr>
      <td><strong>${escapeHtml(t.asset)}</strong><span class="run-market">${t.market === 'perps' ? 'perp' : 'stock'}</span>${t.title ? `<div class="muted">${escapeHtml(truncate(t.title, 28))}</div>` : ''}</td>
      <td><span class="badge long" title="${escapeHtml(t.reason)}">${escapeHtml(RUN_SIGNAL_NAMES[t.signal] || t.signal)}</span></td>
      <td>${escapeHtml(runWhen(t.entryTime, t.market))}</td>
      <td class="num">${fmtPrice(t.entryPrice)}</td>
      <td class="num">${fmtPrice(t.price)}</td>
      ${pctCell(t.returnPct)}
      <td class="num">${target}</td>
      <td>${escapeHtml(runWhen(t.exitAt, t.market))}</td>
      <td class="num"><span class="progress" title="${t.held} of ${t.hold} ${unit} held"><span class="fill" style="width:${pct}%"></span></span>${runLeft(t.exitAt)}</td>
    </tr>`;
  }).join('');
  runEls.empty.textContent = 'No running signals right now.';
  runEls.empty.classList.toggle('hidden', trades.length > 0);
}

async function refreshRunning() {
  try {
    const resp = await fetch('/api/running');
    if (!resp.ok) throw new Error(await resp.text());
    runData = await resp.json();
    renderRunning();
  } catch (err) {
    runEls.empty.textContent = `Error: ${err.message}`;
    runEls.empty.classList.remove('hidden');
  }
}

runEls.signal.addEventListener('change', () => {
  runSignal = runEls.signal.value;
  save('running.signal', runSignal);
  renderRunning();
});

window.openRunning = () => {
  if (runStarted) {
    renderRunning();
    return;
  }
  runStarted = true;
  refreshRunning();
  setInterval(refreshRunning, RUN_REFRESH_MS);
};

refreshRunning();
