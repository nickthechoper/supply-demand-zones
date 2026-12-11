const TABS = {
  perps: { url: '/api/perps', heading: 'Polymarket perps · 4h RSI', star: 'perps.starred' },
  stocks: { url: '/api/rsi/stocks', heading: 'Your stocks · daily RSI', star: 'stocks.starred' },
};
const TAB_KEY = 'perps.tab';
const FILTER_KEY = 'perps.filters';
const SIDE_RANK = { long: 6, short: 6, 'watch-long': 5, 'watch-short': 5, neutral: 1, insufficient: 0 };

const rowsEl = document.getElementById('rows');
const cardsEl = document.getElementById('cards');
const emptyEl = document.getElementById('empty');
const summaryEl = document.getElementById('summary');
const footEl = document.getElementById('foot');
const searchEl = document.getElementById('search');
const headers = [...document.querySelectorAll('th[data-key]')];
const filterButtons = [...document.querySelectorAll('[data-filter]')];
const tabButtons = [...document.querySelectorAll('[data-tab]')];
const headingEl = document.getElementById('heading');
const signalHeadEl = document.getElementById('signal-head');

let tab = TABS[load(TAB_KEY, 'perps')] ? load(TAB_KEY, 'perps') : 'perps';
let view = ['backtest', 'running', 'carry'].includes(load('perps.view', 'signals')) ? load('perps.view', 'signals') : 'signals';
const backtestTabEl = document.getElementById('backtest-tab');
const runningTabEl = document.getElementById('running-tab');
const carryTabEl = document.getElementById('carry-tab');

function showView(next) {
  view = next;
  save('perps.view', view);
  document.getElementById('signals-view').classList.toggle('hidden', view !== 'signals');
  document.getElementById('backtest-view').classList.toggle('hidden', view !== 'backtest');
  document.getElementById('running-view').classList.toggle('hidden', view !== 'running');
  document.getElementById('carry-view').classList.toggle('hidden', view !== 'carry');
  document.querySelector('.title-row .filters').classList.toggle('hidden', view !== 'signals');
  summaryEl.classList.toggle('hidden', view !== 'signals');
  backtestTabEl.setAttribute('aria-selected', String(view === 'backtest'));
  runningTabEl.setAttribute('aria-selected', String(view === 'running'));
  carryTabEl.setAttribute('aria-selected', String(view === 'carry'));
  for (const b of tabButtons) b.setAttribute('aria-selected', String(view === 'signals' && b.dataset.tab === tab));
  if (view === 'backtest') {
    headingEl.textContent = 'Backtest · P&L from past signals';
    window.openBacktest?.();
  } else if (view === 'carry') {
    headingEl.textContent = 'Funding & premium · Polymarket perps';
    window.openCarry?.();
  } else if (view === 'running') {
    headingEl.textContent = 'Running signals · open positions';
    window.openRunning?.();
  } else {
    if (view === 'signals') headingEl.textContent = TABS[tab].heading;
  }
}
let cache = {};
let data = { assets: [], params: {}, moveLabels: [] };
let sortKey = 'rank';
let sortDir = -1;
let open = new Set();
let starred = new Set(load(TABS[tab].star, []));
let filters = load(FILTER_KEY, { signals: false, starred: false });

function load(key, fallback) {
  try {
    const v = localStorage.getItem(key);
    return v ? JSON.parse(v) : fallback;
  } catch {
    return fallback;
  }
}

function save(key, value) {
  try {
    localStorage.setItem(key, JSON.stringify(value));
  } catch {}
}

function escapeHtml(s) {
  return String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
}

function fmtPrice(n) {
  if (n == null || !n) return '–';
  const abs = Math.abs(n);
  const digits = abs >= 1000 ? 1 : abs >= 1 ? 3 : abs >= 0.01 ? 5 : 8;
  return n.toLocaleString(undefined, { maximumFractionDigits: digits });
}

function fmt(n, digits = 1, signed = false) {
  if (n == null) return '–';
  return `${signed && n >= 0 ? '+' : ''}${n.toFixed(digits)}`;
}

function pctCell(n) {
  if (n == null) return '<td class="num muted">–</td>';
  return `<td class="num ${n >= 0 ? 'pos' : 'neg'}">${fmt(n, 2, true)}%</td>`;
}

function rsiClass(v) {
  const p = data.params;
  if (v == null) return 'muted';
  if (v <= p.Low) return 'pos';
  if (v >= p.High) return 'neg';
  return '';
}

function rsiBar(v) {
  if (v == null) return '';
  const p = data.params;
  const pct = Math.min(Math.max(v, 0), 100);
  const zone = v <= p.Low ? ' low' : v >= p.High ? ' high' : '';
  return `<span class="rsi-bar" title="RSI ${v.toFixed(1)} of 100 · oversold at ${p.Low}, overbought at ${p.High}"><span class="fill${zone}" style="width:${pct}%"></span><span class="tick" style="left:${p.Low}%"></span><span class="tick" style="left:${p.High}%"></span></span>`;
}

function badge(sig) {
  return `<span class="badge ${sig.side}" title="${escapeHtml(sig.reason)}">${escapeHtml(sig.label)}</span>`;
}

const SETUPS = {
  'deep-demand': ['Deep demand', 'Closed in the bottom of its volume demand zone. Backtested at about +2.8% over 20 trading days.'],
};

function setupChips(a) {
  return (a.setups || []).map(s => {
    const [label, title] = SETUPS[s] || [s, ''];
    return `<span class="setup" title="${escapeHtml(title)}">${escapeHtml(label)}</span>`;
  }).join('');
}

function sortValue(a, key) {
  switch (key) {
    case 'name': return a.name;
    case 'rank': return (SIDE_RANK[a.closed.side] ?? 0) * 1000 + Math.abs((a.closed.rsi ?? 50) - 50);
    case 'live': return (SIDE_RANK[a.live.side] ?? 0) * 1000 + Math.abs((a.live.rsi ?? 50) - 50);
    case 'price': return a.price;
    case 'funding': return a.fundingRate;
    case 'move0': case 'move1': case 'move2': return a.live.moves?.[+key.slice(4)];
    default: return a.live[key];
  }
}

function visible() {
  const q = searchEl.value.trim().toLowerCase();
  return data.assets.filter(a => {
    if (q && ![a.name, a.title, a.category].some(v => v && v.toLowerCase().includes(q))) return false;
    if (filters.starred && !starred.has(a.name)) return false;
    if (filters.signals && (SIDE_RANK[a.closed.side] ?? 0) < 3 && (SIDE_RANK[a.live.side] ?? 0) < 3 && !a.setups?.length) return false;
    return true;
  }).sort((a, b) => {
    const va = sortValue(a, sortKey), vb = sortValue(b, sortKey);
    if (typeof va === 'string') return va.localeCompare(vb) * sortDir;
    return ((va ?? -Infinity) - (vb ?? -Infinity)) * sortDir;
  });
}

function renderCards() {
  const hot = data.assets.filter(a => a.closed.side === 'long' || a.closed.side === 'short' || a.live.side === 'long' || a.live.side === 'short')
    .sort((a, b) => Math.abs((b.live.rsi ?? 50) - 50) - Math.abs((a.live.rsi ?? 50) - 50));
  cardsEl.innerHTML = hot.map(a => {
    const sig = a.closed.side === 'long' || a.closed.side === 'short' ? a.closed : a.live;
    const pending = sig === a.live ? ` <span class="muted">(${tab === 'stocks' ? 'today, not closed' : 'forming candle'})</span>` : '';
    return `<div class="card ${sig.side}" data-name="${escapeHtml(a.name)}">
      <div class="top"><span class="nm">${escapeHtml(a.name)}${a.title ? ` <span class="muted" style="font-size:12px;font-weight:400">${escapeHtml(truncate(a.title, 24))}</span>` : ''}</span>${badge(sig)}</div>
      <div class="num" style="text-align:left">${fmtPrice(a.price)} · RSI <span class="${rsiClass(sig.rsi)}">${fmt(sig.rsi)}</span> · MA ${fmt(sig.rsiMa)} · diff ${fmt(sig.diff, 1, true)}${pending}</div>
      <div class="why">${escapeHtml(sig.reason)}</div>
    </div>`;
  }).join('');
}

function render() {
  const shown = visible();
  const counts = data.assets.reduce((m, a) => (m[a.closed.side] = (m[a.closed.side] || 0) + 1, m), {});
  const setupCounts = data.assets.reduce((m, a) => ((a.setups || []).forEach(s => m[s] = (m[s] || 0) + 1), m), {});
  summaryEl.textContent = `${shown.length} of ${data.assets.length} assets · ${counts.long || 0} long · ${counts.short || 0} short · ${(counts['watch-long'] || 0) + (counts['watch-short'] || 0)} at an extreme`
    + (tab === 'stocks' ? ` · ${setupCounts['deep-demand'] || 0} deep demand` : '');
  emptyEl.classList.toggle('hidden', shown.length > 0);
  for (const b of filterButtons) b.setAttribute('aria-pressed', String(!!filters[b.dataset.filter]));
  for (const th of headers) {
    th.setAttribute('aria-sort', th.dataset.key === sortKey ? (sortDir > 0 ? 'ascending' : 'descending') : 'none');
  }
  if (view === 'signals') headingEl.textContent = TABS[tab].heading;
  signalHeadEl.textContent = tab === 'stocks' ? 'Signal (closed day)' : 'Signal (closed 4h)';
  for (const b of document.querySelectorAll('[data-move]')) b.textContent = data.moveLabels?.[+b.dataset.move] ?? '';
  for (const el of document.querySelectorAll('.funding-col')) el.classList.toggle('off', tab !== 'perps');
  for (const b of tabButtons) {
    b.setAttribute('aria-selected', String(view === 'signals' && b.dataset.tab === tab));
    const c = cache[b.dataset.tab];
    document.getElementById(`count-${b.dataset.tab}`).textContent = c ? `(${c.assets.length})` : '';
  }

  rowsEl.innerHTML = shown.map(a => {
    const l = a.live;
    const row = `<tr class="row" data-name="${escapeHtml(a.name)}">
      <td><button class="star" type="button" aria-label="Star ${escapeHtml(a.name)}" aria-pressed="${starred.has(a.name)}">★</button><b>${escapeHtml(a.name)}</b> <span class="muted">${escapeHtml(tab === 'stocks' ? truncate(a.title, 28) : a.category)}</span>${setupChips(a)}${a.error ? ' <span class="warn" title="' + escapeHtml(a.error) + '">⚠</span>' : ''}</td>
      <td>${badge(a.closed)}</td>
      <td>${badge(l)}</td>
      <td class="num">${fmtPrice(a.price)}</td>
      <td class="num ${rsiClass(l.rsi)}">${fmt(l.rsi)}${rsiBar(l.rsi)}</td>
      <td class="num">${fmt(l.rsiMa)}</td>
      <td class="num ${l.diff == null ? '' : l.diff >= 0 ? 'pos' : 'neg'}">${fmt(l.diff, 1, true)}</td>
      ${pctCell(l.moves?.[0])}${pctCell(l.moves?.[1])}${pctCell(l.moves?.[2])}
      <td class="num funding-col${tab === 'perps' ? '' : ' off'}">${a.fundingRate ? (a.fundingRate * 100).toFixed(4) + '%' : '–'}</td>
    </tr>`;
    if (!open.has(a.name)) return row;
    return row + `<tr class="detail"><td colspan="11">
      <div><b>Closed ${tab === 'stocks' ? 'day' : '4h'}:</b> ${escapeHtml(a.closed.reason)}</div>
      <div><b>Live:</b> ${escapeHtml(l.reason)}</div>
      <div class="chart-slot" data-slot="${escapeHtml(a.name)}"></div>
      <div class="muted">${a.candles} ${tab === 'stocks' ? 'daily bars' : 'candles'} loaded · ${tab === 'stocks'
        ? `<a href="chart.html?symbol=${encodeURIComponent(a.name)}">Open zone chart</a>`
        : `<a href="https://polymarket.com/perps/asset/${encodeURIComponent(a.name.toLowerCase())}" target="_blank" rel="noopener">Open on Polymarket</a>`}</div>
    </td></tr>`;
  }).join('');

  for (const slot of rowsEl.querySelectorAll('[data-slot]')) mountChart(slot, slot.dataset.slot);
  for (const key of [...charts.keys()]) {
    const [t, name] = key.split('|');
    if (t !== tab || !open.has(name)) destroyChart(key);
  }
  renderCards();
}

const charts = new Map();
const CHART_COLORS = { up: '#26a69a', down: '#ef5350', rsi: '#b39ddb', ma: '#ffd54f', grid: '#1c2128', border: '#2a3038', text: '#e6e6e6' };
const PRICE_SCALE_WIDTH = 80;
const tzOffset = () => -new Date().getTimezoneOffset() * 60;

function pricePrecision(v) {
  const abs = Math.abs(v || 0);
  return abs >= 1000 ? 1 : abs >= 10 ? 2 : abs >= 1 ? 3 : abs >= 0.01 ? 5 : 8;
}

function newPane(el, showTime) {
  return LightweightCharts.createChart(el, {
    autoSize: true,
    layout: { background: { color: '#0e1117' }, textColor: CHART_COLORS.text, fontSize: 11 },
    grid: { vertLines: { color: CHART_COLORS.grid }, horzLines: { color: CHART_COLORS.grid } },
    timeScale: { visible: showTime, borderColor: CHART_COLORS.border, timeVisible: tab === 'perps', secondsVisible: false },
    rightPriceScale: { borderColor: CHART_COLORS.border, minimumWidth: PRICE_SCALE_WIDTH },
    crosshair: { mode: LightweightCharts.CrosshairMode.Normal },
    handleScroll: { mouseWheel: false },
    handleScale: { mouseWheel: false, pinch: false },
  });
}

function fmtWhen(t) {
  const d = new Date((t - tzOffset()) * 1000);
  const opts = tab === 'perps'
    ? { weekday: 'short', day: 'numeric', month: 'short', year: '2-digit', hour: '2-digit', minute: '2-digit' }
    : { weekday: 'short', day: 'numeric', month: 'short', year: '2-digit' };
  return d.toLocaleString(undefined, opts);
}

function buildChart(name) {
  const el = document.createElement('div');
  el.className = 'detail-chart';
  el.innerHTML = `
    <div class="legend" data-legend></div>
    <div class="pane price-pane"></div>
    <div class="pane-label">RSI ${data.params.Period} <span style="color:${CHART_COLORS.rsi}">●</span> · MA ${data.params.MAPeriod} <span style="color:${CHART_COLORS.ma}">●</span> · ${data.params.Low} / ${data.params.High}</div>
    <div class="pane rsi-pane"></div>
    <div class="pane-label">RSI − MA</div>
    <div class="pane diff-pane"></div>
    <div class="muted chart-status">Loading chart…</div>`;
  const panes = [...el.querySelectorAll('.pane')];
  const price = newPane(panes[0], false);
  const rsiChart = newPane(panes[1], false);
  const diffChart = newPane(panes[2], true);

  const candles = price.addCandlestickSeries({
    upColor: CHART_COLORS.up, downColor: CHART_COLORS.down, borderVisible: false,
    wickUpColor: CHART_COLORS.up, wickDownColor: CHART_COLORS.down,
  });
  const rsiLine = rsiChart.addLineSeries({ color: CHART_COLORS.rsi, lineWidth: 2 });
  const maLine = rsiChart.addLineSeries({ color: CHART_COLORS.ma, lineWidth: 1 });
  const rsiRange = () => ({ priceRange: { minValue: 0, maxValue: 100 } });
  rsiLine.applyOptions({ autoscaleInfoProvider: rsiRange });
  maLine.applyOptions({ autoscaleInfoProvider: rsiRange });
  rsiChart.priceScale('right').applyOptions({ scaleMargins: { top: 0.06, bottom: 0.06 } });
  for (const [level, color] of [[data.params.Low, CHART_COLORS.up], [50, 'rgba(120,123,134,0.5)'], [data.params.High, CHART_COLORS.down]]) {
    rsiLine.createPriceLine({ price: level, color, lineWidth: 1, lineStyle: LightweightCharts.LineStyle.Dashed, axisLabelVisible: true, title: '' });
  }
  const diffSeries = diffChart.addBaselineSeries({
    baseValue: { type: 'price', price: 0 },
    topLineColor: 'rgba(38, 166, 154, 1)',
    topFillColor1: 'rgba(38, 166, 154, 0.28)',
    topFillColor2: 'rgba(38, 166, 154, 0.05)',
    bottomLineColor: 'rgba(239, 83, 80, 1)',
    bottomFillColor1: 'rgba(239, 83, 80, 0.05)',
    bottomFillColor2: 'rgba(239, 83, 80, 0.28)',
    lineWidth: 2,
  });

  const panesList = [price, rsiChart, diffChart];
  const seriesFor = new Map([[price, candles], [rsiChart, rsiLine], [diffChart, diffSeries]]);
  let syncing = false;
  for (const c of panesList) {
    c.timeScale().subscribeVisibleLogicalRangeChange(range => {
      if (syncing || !range) return;
      syncing = true;
      for (const other of panesList) if (other !== c) other.timeScale().setVisibleLogicalRange(range);
      syncing = false;
    });
  }

  const entry = { el, panes: panesList, candles, rsiLine, maLine, diffSeries, points: [], byTime: new Map(), loadedAt: 0 };
  const legend = el.querySelector('[data-legend]');
  entry.showLegend = t => {
    const pt = entry.byTime.get(t) ?? entry.points[entry.points.length - 1];
    if (!pt) { legend.textContent = ''; return; }
    const dp = pricePrecision(pt.close);
    const chg = pt.open ? (pt.close / pt.open - 1) * 100 : null;
    const diff = pt.rsi != null && pt.rsiMa != null ? pt.rsi - pt.rsiMa : null;
    legend.innerHTML = `<b>${escapeHtml(fmtWhen(pt.time))}</b>
      <span>O <b>${pt.open.toFixed(dp)}</b></span><span>H <b>${pt.high.toFixed(dp)}</b></span>
      <span>L <b>${pt.low.toFixed(dp)}</b></span><span>C <b>${pt.close.toFixed(dp)}</b></span>
      ${chg == null ? '' : `<span class="${chg >= 0 ? 'pos' : 'neg'}">${fmt(chg, 2, true)}%</span>`}
      <span style="color:${CHART_COLORS.rsi}">RSI <b>${fmt(pt.rsi)}</b></span>
      <span style="color:${CHART_COLORS.ma}">MA <b>${fmt(pt.rsiMa)}</b></span>
      <span class="${diff == null ? '' : diff >= 0 ? 'pos' : 'neg'}">RSI − MA <b>${fmt(diff, 1, true)}</b></span>`;
  };
  for (const c of panesList) {
    c.subscribeCrosshairMove(param => {
      if (syncing) return;
      syncing = true;
      const t = param.time;
      for (const other of panesList) {
        if (other === c) continue;
        const pt = t != null ? entry.byTime.get(t) : null;
        if (!pt) { other.clearCrosshairPosition(); continue; }
        const v = other === price ? pt.close : other === rsiChart ? pt.rsi : (pt.rsi != null && pt.rsiMa != null ? pt.rsi - pt.rsiMa : null);
        if (v == null) other.clearCrosshairPosition();
        else other.setCrosshairPosition(v, t, seriesFor.get(other));
      }
      syncing = false;
      entry.showLegend(t);
    });
  }
  return entry;
}

async function loadChart(key, entry, name) {
  const want = tab;
  entry.loadedAt = Date.now();
  const status = entry.el.querySelector('.chart-status');
  try {
    const resp = await fetch(`${TABS[want].url}?detail=${encodeURIComponent(name)}`);
    if (!resp.ok) throw new Error(await resp.text());
    const asset = (await resp.json()).assets?.[0];
    if (charts.get(key) !== entry) return;
    const shift = tzOffset();
    const pts = (asset?.history || []).map(p => ({ ...p, time: p.time + shift }));
    const first = entry.points.length === 0;
    entry.points = pts;
    entry.byTime = new Map(pts.map(p => [p.time, p]));
    const dp = pricePrecision(pts[pts.length - 1]?.close);
    entry.candles.applyOptions({ priceFormat: { type: 'price', precision: dp, minMove: Math.pow(10, -dp) } });
    entry.candles.setData(pts.map(p => ({ time: p.time, open: p.open, high: p.high, low: p.low, close: p.close })));
    const line = f => pts.map(p => {
      const v = f(p);
      return v == null ? { time: p.time } : { time: p.time, value: v };
    });
    entry.rsiLine.setData(line(p => p.rsi));
    entry.maLine.setData(line(p => p.rsiMa));
    entry.diffSeries.setData(line(p => (p.rsi != null && p.rsiMa != null ? p.rsi - p.rsiMa : null)));
    if (first && pts.length) {
      const span = Math.min(pts.length, want === 'perps' ? 120 : 180);
      for (const c of entry.panes) c.timeScale().setVisibleLogicalRange({ from: pts.length - span, to: pts.length + 2 });
    }
    entry.showLegend(null);
    status.textContent = `${pts.length} ${want === 'stocks' ? 'daily bars' : '4h candles'} · drag to pan, use the time axis to zoom`;
  } catch (err) {
    status.textContent = `Chart error: ${err.message}`;
  }
}

function mountChart(slot, name) {
  const key = `${tab}|${name}`;
  let entry = charts.get(key);
  if (!entry) {
    entry = buildChart(name);
    charts.set(key, entry);
  }
  slot.appendChild(entry.el);
  if (!entry.loadedAt || Date.now() - entry.loadedAt > 55000) loadChart(key, entry, name);
}

function destroyChart(key) {
  const entry = charts.get(key);
  if (!entry) return;
  for (const c of entry.panes) c.remove();
  entry.el.remove();
  charts.delete(key);
}

rowsEl.addEventListener('click', e => {
  const tr = e.target.closest('tr.row');
  if (!tr) return;
  const name = tr.dataset.name;
  if (e.target.closest('.star')) {
    starred.has(name) ? starred.delete(name) : starred.add(name);
    save(TABS[tab].star, [...starred]);
  } else {
    open.has(name) ? open.delete(name) : open.add(name);
  }
  render();
});

cardsEl.addEventListener('click', e => {
  const card = e.target.closest('.card');
  if (!card) return;
  open.add(card.dataset.name);
  searchEl.value = '';
  render();
  rowsEl.querySelector(`tr.row[data-name="${CSS.escape(card.dataset.name)}"]`)?.scrollIntoView({ behavior: 'smooth', block: 'center' });
});

for (const b of filterButtons) {
  b.addEventListener('click', () => {
    filters[b.dataset.filter] = !filters[b.dataset.filter];
    save(FILTER_KEY, filters);
    render();
  });
}

searchEl.addEventListener('input', render);

for (const b of tabButtons) {
  b.addEventListener('click', () => {
    if (view !== 'signals') showView('signals');
    if (b.dataset.tab === tab) return;
    tab = b.dataset.tab;
    save(TAB_KEY, tab);
    starred = new Set(load(TABS[tab].star, []));
    open = new Set();
    data = cache[tab] || { assets: [], params: {}, moveLabels: [] };
    render();
    refresh();
  });
}

function truncate(s, n) {
  s = s || '';
  return s.length > n ? s.slice(0, n - 1) + '…' : s;
}

for (const th of headers) {
  th.querySelector('button').addEventListener('click', () => {
    const key = th.dataset.key;
    sortDir = key === sortKey ? -sortDir : key === 'name' ? 1 : -1;
    sortKey = key;
    render();
  });
}

function footText(p) {
  const when = data.updatedAt ? new Date(data.updatedAt * 1000).toLocaleTimeString() : 'loading…';
  const unit = tab === 'stocks' ? 'trading days' : '4h candles';
  const source = tab === 'stocks'
    ? `Daily closes already downloaded from Yahoo for your tracked stocks; nothing extra is fetched and no emails are sent.${data.excluded?.length ? ` ${data.excluded.length} stocks that trade as Polymarket perps (${data.excluded.join(', ')}) are only on the perps tab.` : ''}`
    : '4h candles from Polymarket perps; new LONG/SHORT setups are emailed.';
  return `Updated ${when}. ${source} RSI ${p.Period} with a ${p.MAPeriod}-period MA. LONG: RSI touched ≤ ${p.Low} in the last ${p.Window} ${unit} and is now rising and turning up against its MA. SHORT: RSI touched ≥ ${p.High} and is rolling over. "Oversold/Overbought, wait for turn" means RSI is at the extreme but still moving with the trend. The Signal column uses only closed ${tab === 'stocks' ? 'days' : 'candles'}; Live includes the one still forming. Not financial advice.`;
}

async function refresh() {
  const want = tab;
  try {
    const resp = await fetch(TABS[want].url);
    if (!resp.ok) throw new Error(await resp.text());
    const body = await resp.json();
    cache[want] = body;
    if (want !== tab) return;
    data = body;
    footEl.textContent = footText(data.params);
    if (data.error) footEl.textContent = `Note: ${data.error}. ` + footEl.textContent;
    emptyEl.textContent = 'No assets match.';
    render();
    if (!data.updatedAt || data.error) setTimeout(() => want === tab && refresh(), 5000);
  } catch (err) {
    if (want !== tab) return;
    emptyEl.textContent = `Error: ${err.message}`;
    emptyEl.classList.remove('hidden');
  }
}

backtestTabEl.addEventListener('click', () => showView('backtest'));
runningTabEl.addEventListener('click', () => showView('running'));
carryTabEl.addEventListener('click', () => showView('carry'));

refresh();
setInterval(refresh, 60000);
window.addEventListener('DOMContentLoaded', () => showView(view));
