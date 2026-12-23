const TABS = {
  perps: { url: '/api/perps', heading: 'Polymarket perps', star: 'perps.starred', sort: 'move3' },
  stocks: { url: '/api/rsi/stocks', heading: 'Your stocks', star: 'stocks.starred', sort: 'move0' },
};
const TAB_KEY = 'perps.tab';
const FILTER_KEY = 'perps.filters';
const SORT_BY_KEY = 'perps.sortBy';

const rowsEl = document.getElementById('rows');
const emptyEl = document.getElementById('empty');
const summaryEl = document.getElementById('summary');
const footEl = document.getElementById('foot');
const searchEl = document.getElementById('search');
const headers = [...document.querySelectorAll('th[data-key]')];
const filterButtons = [...document.querySelectorAll('[data-filter]')];
const tabButtons = [...document.querySelectorAll('[data-tab]')];
const sortByButtons = [...document.querySelectorAll('[data-sort-by]')];
const headingEl = document.getElementById('heading');

let tab = TABS[load(TAB_KEY, 'perps')] ? load(TAB_KEY, 'perps') : 'perps';
let cache = {};
let data = { assets: [], params: {}, moveLabels: [] };
let sortKey = TABS[tab].sort;
let sortDir = -1;
let sortBy = load(SORT_BY_KEY, 'zones') === 'moves' ? 'moves' : 'zones';
let open = new Set();
let starred = new Set(load(TABS[tab].star, []));
let filters = load(FILTER_KEY, { starred: false });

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

function listSymbol(asset) {
  if (asset.category === 'crypto') return `${asset.name}-USD`;
  return ['equity', 'stock'].includes(asset.category) ? asset.name : null;
}

function tickerLink(asset) {
  const symbol = listSymbol(asset);
  const name = escapeHtml(asset.name);
  if (!symbol) return name;
  return `<a class="ticker-link" href="list.html?symbol=${encodeURIComponent(symbol)}" title="Show ${escapeHtml(symbol)} in the list view">${name}</a>`;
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

const CATEGORY_LABELS = { pre_ipo: 'pre-IPO' };

function zonePill(zone, label) {
  if (zone == null) return '<span class="zone-pill muted">–</span>';
  const title = `${label} zone: 0% is the ${label} low, 100% is the ${label} high`;
  return `<span class="zone-pill ${zone < 50 ? 'demand' : 'supply'}" title="${escapeHtml(title)}">${Math.round(zone)}%</span>`;
}

function windowCell(move, zone, label) {
  if (move == null) return '<td class="num muted">–</td>';
  return `<td class="num">${zonePill(zone, label)}<span class="move ${move >= 0 ? 'pos' : 'neg'}">${fmt(move, 2, true)}%</span></td>`;
}

const ZONE_TAGS = { supply: 'Supply', demand: 'Demand' };

function zoneTag(zone) {
  if (!ZONE_TAGS[zone]) return '';
  return `<span class="zone-tag ${zone}" title="Price is inside the volume-based ${zone} zone">${ZONE_TAGS[zone]}</span>`;
}

const SETUPS = {
  'deep-demand': ['Deep demand', 'Closed in the bottom of its volume demand zone.'],
};

function setupChips(a) {
  return (a.setups || []).map(s => {
    const [label, title] = SETUPS[s] || [s, ''];
    return `<span class="setup" title="${escapeHtml(title)}">${escapeHtml(label)}</span>`;
  }).join('');
}

function sortValue(a, key) {
  return key.startsWith('move') ? a[sortBy]?.[+key.slice(4)] : a[key];
}

function visible() {
  const q = searchEl.value.trim().toLowerCase();
  return data.assets.filter(a => {
    if (q && ![a.name, a.title, a.category].some(v => v && v.toLowerCase().includes(q))) return false;
    if (filters.starred && !starred.has(a.name)) return false;
    return true;
  }).sort((a, b) => {
    const va = sortValue(a, sortKey), vb = sortValue(b, sortKey);
    if (typeof va === 'string') return va.localeCompare(vb) * sortDir;
    return ((va ?? -Infinity) - (vb ?? -Infinity)) * sortDir;
  });
}

function render() {
  const shown = visible();
  const setupCounts = data.assets.reduce((m, a) => ((a.setups || []).forEach(s => m[s] = (m[s] || 0) + 1), m), {});
  summaryEl.textContent = `${shown.length} of ${data.assets.length} assets`
    + (tab === 'stocks' ? ` · ${setupCounts['deep-demand'] || 0} deep demand` : '');
  emptyEl.classList.toggle('hidden', shown.length > 0);
  for (const b of filterButtons) b.setAttribute('aria-pressed', String(!!filters[b.dataset.filter]));
  for (const th of headers) {
    th.setAttribute('aria-sort', th.dataset.key === sortKey ? (sortDir > 0 ? 'ascending' : 'descending') : 'none');
  }
  for (const b of sortByButtons) b.setAttribute('aria-pressed', String(b.dataset.sortBy === sortBy));
  headingEl.textContent = TABS[tab].heading;
  const moveLabels = data.moveLabels || [];
  for (const b of document.querySelectorAll('[data-move]')) {
    b.textContent = moveLabels[+b.dataset.move] ?? '';
    b.closest('th').classList.toggle('hidden', +b.dataset.move >= moveLabels.length);
  }
  for (const b of tabButtons) {
    b.setAttribute('aria-selected', String(b.dataset.tab === tab));
    const c = cache[b.dataset.tab];
    document.getElementById(`count-${b.dataset.tab}`).textContent = c ? `(${c.assets.length})` : '';
  }

  rowsEl.innerHTML = shown.map(a => {
    const row = `<tr class="row" data-name="${escapeHtml(a.name)}">
      <td><button class="star" type="button" aria-label="Star ${escapeHtml(a.name)}" aria-pressed="${starred.has(a.name)}">★</button><b>${tickerLink(a)}</b> <span class="muted">${escapeHtml(tab === 'stocks' ? truncate(a.title, 28) : CATEGORY_LABELS[a.category] || a.category)}</span>${zoneTag(a.zone)}${setupChips(a)}${a.error ? ' <span class="warn" title="' + escapeHtml(a.error) + '">⚠</span>' : ''}</td>
      <td class="num">${fmtPrice(a.price)}</td>
      ${moveLabels.map((label, i) => windowCell(a.moves?.[i], a.zones?.[i], label)).join('')}
    </tr>`;
    if (!open.has(a.name)) return row;
    return row + `<tr class="detail"><td colspan="${2 + moveLabels.length}">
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
  if (e.target.closest('.ticker-link')) return;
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

for (const b of filterButtons) {
  b.addEventListener('click', () => {
    filters[b.dataset.filter] = !filters[b.dataset.filter];
    save(FILTER_KEY, filters);
    render();
  });
}

for (const b of sortByButtons) {
  b.addEventListener('click', () => {
    sortBy = b.dataset.sortBy;
    save(SORT_BY_KEY, sortBy);
    if (!sortKey.startsWith('move')) sortKey = TABS[tab].sort;
    render();
  });
}
searchEl.addEventListener('input', render);

for (const b of tabButtons) {
  b.addEventListener('click', () => {
    if (b.dataset.tab === tab) return;
    tab = b.dataset.tab;
    save(TAB_KEY, tab);
    if (sortKey.startsWith('move')) sortKey = TABS[tab].sort;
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

function footText() {
  const when = data.updatedAt ? new Date(data.updatedAt * 1000).toLocaleTimeString() : 'loading…';
  const source = tab === 'stocks'
    ? `Daily closes already downloaded from Yahoo for your tracked stocks; nothing extra is fetched.${data.excluded?.length ? ` ${data.excluded.length} stocks that trade as Polymarket perps (${data.excluded.join(', ')}) are only on the perps tab.` : ''}`
    : 'Changes compare the Polymarket mark price with its price that long ago. Dates before Polymarket listed the asset use daily closes from Yahoo; a dash means there is no price that far back.';
  return `Updated ${when}. ${source} The large number is the zone: where the price sits between that period’s low (0%) and high (100%). The price change over the period is below it. A Supply or Demand tag means the price is inside the zone built from daily trading volume. Click a row for its chart. Not financial advice.`;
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
    footEl.textContent = footText();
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

refresh();
setInterval(refresh, 60000);
