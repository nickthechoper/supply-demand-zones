const STAR_KEY = 'perps.starred';
const FILTER_KEY = 'perps.filters';
const SIDE_RANK = { long: 6, short: 6, 'watch-long': 5, 'watch-short': 5, 'lean-long': 3, 'lean-short': 3, neutral: 1, insufficient: 0 };

const rowsEl = document.getElementById('rows');
const cardsEl = document.getElementById('cards');
const emptyEl = document.getElementById('empty');
const summaryEl = document.getElementById('summary');
const footEl = document.getElementById('foot');
const searchEl = document.getElementById('search');
const headers = [...document.querySelectorAll('th[data-key]')];
const filterButtons = [...document.querySelectorAll('[data-filter]')];

let data = { assets: [], params: {} };
let sortKey = 'rank';
let sortDir = -1;
let open = new Set();
let starred = new Set(load(STAR_KEY, []));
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
  return `<span class="rsi-bar" aria-hidden="true"><span class="lo" style="width:${p.Low}%"></span><span class="hi" style="width:${100 - p.High}%"></span><i style="left:calc(${Math.min(Math.max(v, 0), 100)}% - 1px)"></i></span>`;
}

function badge(sig) {
  return `<span class="badge ${sig.side}" title="${escapeHtml(sig.reason)}">${escapeHtml(sig.label)}</span>`;
}

function sortValue(a, key) {
  switch (key) {
    case 'name': return a.name;
    case 'rank': return (SIDE_RANK[a.closed.side] ?? 0) * 1000 + Math.abs((a.closed.rsi ?? 50) - 50);
    case 'live': return (SIDE_RANK[a.live.side] ?? 0) * 1000 + Math.abs((a.live.rsi ?? 50) - 50);
    case 'price': return a.price;
    case 'funding': return a.fundingRate;
    default: return a.live[key];
  }
}

function visible() {
  const q = searchEl.value.trim().toLowerCase();
  return data.assets.filter(a => {
    if (q && !a.name.toLowerCase().includes(q) && !a.category.toLowerCase().includes(q)) return false;
    if (filters.starred && !starred.has(a.name)) return false;
    if (filters.signals && (SIDE_RANK[a.closed.side] ?? 0) < 3 && (SIDE_RANK[a.live.side] ?? 0) < 3) return false;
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
    const pending = sig === a.live ? ' <span class="muted">(forming candle)</span>' : '';
    return `<div class="card ${sig.side}" data-name="${escapeHtml(a.name)}">
      <div class="top"><span class="nm">${escapeHtml(a.name)}</span>${badge(sig)}</div>
      <div class="num" style="text-align:left">${fmtPrice(a.price)} · RSI <span class="${rsiClass(sig.rsi)}">${fmt(sig.rsi)}</span> · MA ${fmt(sig.rsiMa)} · diff ${fmt(sig.diff, 1, true)}${pending}</div>
      <div class="why">${escapeHtml(sig.reason)}</div>
    </div>`;
  }).join('');
}

function render() {
  const shown = visible();
  const counts = data.assets.reduce((m, a) => (m[a.closed.side] = (m[a.closed.side] || 0) + 1, m), {});
  summaryEl.textContent = `${shown.length} of ${data.assets.length} assets · ${counts.long || 0} long · ${counts.short || 0} short · ${(counts['watch-long'] || 0) + (counts['watch-short'] || 0)} at an extreme`;
  emptyEl.classList.toggle('hidden', shown.length > 0);
  for (const b of filterButtons) b.setAttribute('aria-pressed', String(!!filters[b.dataset.filter]));
  for (const th of headers) {
    th.setAttribute('aria-sort', th.dataset.key === sortKey ? (sortDir > 0 ? 'ascending' : 'descending') : 'none');
  }

  rowsEl.innerHTML = shown.map(a => {
    const l = a.live;
    const row = `<tr class="row" data-name="${escapeHtml(a.name)}">
      <td><button class="star" type="button" aria-label="Star ${escapeHtml(a.name)}" aria-pressed="${starred.has(a.name)}">★</button><b>${escapeHtml(a.name)}</b> <span class="muted">${escapeHtml(a.category)}</span>${a.error ? ' <span class="warn" title="' + escapeHtml(a.error) + '">⚠</span>' : ''}</td>
      <td>${badge(a.closed)}</td>
      <td>${badge(l)}</td>
      <td class="num">${fmtPrice(a.price)}</td>
      <td class="num ${rsiClass(l.rsi)}">${fmt(l.rsi)}${rsiBar(l.rsi)}</td>
      <td class="num">${fmt(l.rsiMa)}</td>
      <td class="num ${l.diff == null ? '' : l.diff >= 0 ? 'pos' : 'neg'}">${fmt(l.diff, 1, true)}</td>
      ${pctCell(l.change4h)}${pctCell(l.change24h)}${pctCell(l.change7d)}
      <td class="num">${a.fundingRate ? (a.fundingRate * 100).toFixed(4) + '%' : '–'}</td>
    </tr>`;
    if (!open.has(a.name)) return row;
    return row + `<tr class="detail"><td colspan="11">
      <div><b>Closed 4h:</b> ${escapeHtml(a.closed.reason)}</div>
      <div><b>Live:</b> ${escapeHtml(l.reason)}</div>
      <canvas data-chart="${escapeHtml(a.name)}"></canvas>
      <div class="muted">${a.candles} candles loaded · <a href="https://polymarket.com/perps/asset/${encodeURIComponent(a.name.toLowerCase())}" target="_blank" rel="noopener">Open on Polymarket</a></div>
    </td></tr>`;
  }).join('');

  for (const c of rowsEl.querySelectorAll('canvas[data-chart]')) {
    drawChart(c, data.assets.find(a => a.name === c.dataset.chart));
  }
  renderCards();
}

function drawChart(canvas, asset) {
  if (!asset || !asset.history?.length) return;
  const css = getComputedStyle(document.documentElement);
  const dpr = window.devicePixelRatio || 1;
  const w = canvas.clientWidth, h = canvas.clientHeight;
  canvas.width = w * dpr;
  canvas.height = h * dpr;
  const ctx = canvas.getContext('2d');
  ctx.scale(dpr, dpr);
  const pts = asset.history;
  const priceH = h * 0.45, rsiTop = priceH + 12, rsiH = h - rsiTop - 4;
  const x = i => 8 + (i / Math.max(pts.length - 1, 1)) * (w - 16);

  const closes = pts.map(p => p.close);
  const lo = Math.min(...closes), hi = Math.max(...closes);
  const py = v => 4 + (1 - (v - lo) / ((hi - lo) || 1)) * (priceH - 8);
  ctx.strokeStyle = css.getPropertyValue('--accent');
  ctx.lineWidth = 1.5;
  ctx.beginPath();
  pts.forEach((p, i) => (i ? ctx.lineTo(x(i), py(p.close)) : ctx.moveTo(x(i), py(p.close))));
  ctx.stroke();

  const ry = v => rsiTop + (1 - v / 100) * rsiH;
  const p = data.params;
  ctx.fillStyle = 'rgba(79,209,197,.12)';
  ctx.fillRect(0, ry(p.Low), w, ry(0) - ry(p.Low));
  ctx.fillStyle = 'rgba(239,139,136,.12)';
  ctx.fillRect(0, ry(100), w, ry(p.High) - ry(100));
  ctx.strokeStyle = css.getPropertyValue('--border');
  ctx.lineWidth = 1;
  for (const lvl of [p.Low, 50, p.High]) {
    ctx.beginPath();
    ctx.moveTo(0, ry(lvl));
    ctx.lineTo(w, ry(lvl));
    ctx.stroke();
  }
  const line = (key, color, width) => {
    ctx.strokeStyle = color;
    ctx.lineWidth = width;
    ctx.beginPath();
    let started = false;
    pts.forEach((pt, i) => {
      if (pt[key] == null) return;
      started ? ctx.lineTo(x(i), ry(pt[key])) : ctx.moveTo(x(i), ry(pt[key]));
      started = true;
    });
    ctx.stroke();
  };
  line('rsiMa', css.getPropertyValue('--warn'), 1.2);
  line('rsi', css.getPropertyValue('--text'), 1.5);
  ctx.fillStyle = css.getPropertyValue('--muted');
  ctx.font = '11px sans-serif';
  ctx.fillText(`Price (last ${pts.length} × 4h)`, 8, 12);
  ctx.fillText(`RSI ${p.Period} (white) · MA ${p.MAPeriod} (amber) · ${p.Low}/${p.High}`, 8, rsiTop + 10);
}

rowsEl.addEventListener('click', e => {
  const tr = e.target.closest('tr.row');
  if (!tr) return;
  const name = tr.dataset.name;
  if (e.target.closest('.star')) {
    starred.has(name) ? starred.delete(name) : starred.add(name);
    save(STAR_KEY, [...starred]);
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

for (const th of headers) {
  th.querySelector('button').addEventListener('click', () => {
    const key = th.dataset.key;
    sortDir = key === sortKey ? -sortDir : key === 'name' ? 1 : -1;
    sortKey = key;
    render();
  });
}

async function refresh() {
  try {
    const resp = await fetch('/api/perps');
    if (!resp.ok) throw new Error(await resp.text());
    data = await resp.json();
    const p = data.params;
    const when = data.updatedAt ? new Date(data.updatedAt * 1000).toLocaleTimeString() : 'loading…';
    footEl.textContent = `Updated ${when}. 4h candles from Polymarket perps. RSI ${p.Period} with a ${p.MAPeriod}-period MA. LONG: RSI touched ≤ ${p.Low} in the last ${p.Window} candles and is now rising and turning up against its MA. SHORT: RSI touched ≥ ${p.High} and is rolling over. "Oversold/Overbought, wait for turn" means RSI is at the extreme but still moving with the trend. Lean long/short: RSI crossed its MA on the cheap/expensive side of 50. The Signal column uses only closed candles (these drive email alerts); Live includes the forming candle at the current mark price. Not financial advice.`;
    if (data.error) footEl.textContent = `Error: ${data.error}. ` + footEl.textContent;
    render();
    if (!data.updatedAt) setTimeout(refresh, 5000);
  } catch (err) {
    emptyEl.textContent = `Error: ${err.message}`;
    emptyEl.classList.remove('hidden');
  }
}

refresh();
setInterval(refresh, 60000);
