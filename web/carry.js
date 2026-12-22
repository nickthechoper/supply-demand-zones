const CARRY_REFRESH_MS = 60 * 1000;

const carryEls = {
  note: document.getElementById('carry-note'),
  stats: document.getElementById('carry-stats'),
  rows: document.getElementById('carry-rows'),
  empty: document.getElementById('carry-empty'),
  head: [...document.querySelectorAll('th[data-ckey]')],
};

let carryData = null;
let carryStarted = false;
let carrySort = load('carry.sort', { key: 'apr30d', dir: -1 });

function carryStatCard(title, big, rows, cls = '') {
  return `<div class="stat-card"><h3>${escapeHtml(title)}</h3><div class="big ${cls}">${big}</div><dl>${rows.map(([k, v]) => `<dt>${escapeHtml(k)}</dt><dd>${v}</dd>`).join('')}</dl></div>`;
}

function carryValue(a, key) {
  if (key === 'name') return a.name;
  if (key === 'oi') return a.openInterestUsd;
  if (key === 'ls') return a.shorts ? a.longs / a.shorts : a.longs;
  if (key === 'premiumMax7d') return a.premiumMax7d;
  return a[key];
}

function carryPct(v, digits = 1) {
  if (v == null) return '<td class="num muted">–</td>';
  const cls = Math.abs(v) < 1e-9 ? 'muted' : v > 0 ? 'pos' : 'neg';
  return `<td class="num ${cls}">${fmt(v, digits, true)}%</td>`;
}

function carryMoney(v) {
  if (!v) return '–';
  if (v >= 1e6) return `$${(v / 1e6).toFixed(1)}M`;
  if (v >= 1e3) return `$${(v / 1e3).toFixed(0)}K`;
  return `$${v.toFixed(0)}`;
}

function renderCarry() {
  if (!carryData) return;
  const assets = [...carryData.assets].sort((a, b) => {
    const x = carryValue(a, carrySort.key);
    const y = carryValue(b, carrySort.key);
    if (x == null && y == null) return 0;
    if (x == null) return 1;
    if (y == null) return -1;
    if (typeof x === 'string') return x.localeCompare(y) * carrySort.dir;
    const absKeys = ['aprNow', 'apr24h', 'apr7d', 'apr30d', 'aprAll', 'premiumNow', 'premium24h'];
    return absKeys.includes(carrySort.key) ? (Math.abs(x) - Math.abs(y)) * carrySort.dir : (x - y) * carrySort.dir;
  });
  for (const th of carryEls.head) {
    th.setAttribute('aria-sort', th.dataset.ckey === carrySort.key ? (carrySort.dir > 0 ? 'ascending' : 'descending') : 'none');
  }

  const loading = carryData.assets.filter(a => !a.historyDone).length;
  const premiumSince = carryData.premiumSince ? new Date(carryData.premiumSince * 1000).toLocaleString() : 'now';
  carryEls.note.textContent = `Funding is paid every hour between longs and shorts: a positive rate means longs pay shorts. APR = hourly rate × 8,760, before fees. A carry trade holds the real asset and shorts the perp (or the reverse) to collect funding with little price exposure; it only works if the rate stays on one side, so look for steady 7d/30d rates and a high or low "Longs paid" share, not one hourly spike. Premium is the perp's mark price against Polymarket's own index price for the real asset; for stock perps, big gaps tend to open when the stock market is closed. Premium history is recorded from ${premiumSince} every 10 minutes.${loading ? ` Funding history is still downloading for ${loading} perp(s); their long-window numbers will fill in over the next hour or so.` : ''} Not financial advice.`;

  const with30 = carryData.assets.filter(a => a.apr30d != null);
  const top = [...with30].sort((a, b) => Math.abs(b.apr30d) - Math.abs(a.apr30d))[0];
  const steady = with30.filter(a => a.positive30d != null && (a.positive30d >= 90 || a.positive30d <= 10) && Math.abs(a.apr30d) >= 10).length;
  const gap = [...carryData.assets].filter(a => a.premiumNow != null).sort((a, b) => Math.abs(b.premiumNow) - Math.abs(a.premiumNow))[0];
  carryEls.stats.innerHTML = [
    carryStatCard('Highest 30d funding', top ? `${fmt(top.apr30d, 1, true)}%` : '–', [['Perp', top ? tickerLink(top) : '–'], ['Longs paid', top ? `${fmt(top.positive30d, 0)}% of hours` : '–']], top && top.apr30d >= 0 ? 'pos' : 'neg'),
    carryStatCard('Steady carry candidates', String(steady), [['Rule', '|30d APR| ≥ 10% and one side paid ≥ 90% of hours']]),
    carryStatCard('Biggest premium now', gap ? `${fmt(gap.premiumNow, 2, true)}%` : '–', [['Perp', gap ? tickerLink(gap) : '–'], ['Mark / index', gap ? `${fmtPrice(gap.mark)} / ${fmtPrice(gap.index)}` : '–']], gap && gap.premiumNow >= 0 ? 'pos' : 'neg'),
  ].join('');

  carryEls.rows.innerHTML = assets.map(a => `<tr>
      <td><strong>${tickerLink(a)}</strong><span class="category">${escapeHtml(a.category)}</span>${a.historyDone ? '' : '<div class="muted">history loading…</div>'}</td>
      ${carryPct(a.aprNow)}
      ${carryPct(a.apr24h)}
      ${carryPct(a.apr7d)}
      ${carryPct(a.apr30d)}
      ${carryPct(a.aprAll)}
      <td class="num">${a.positive30d == null ? '–' : `${fmt(a.positive30d, 0)}%`}</td>
      ${carryPct(a.premiumNow, 2)}
      ${carryPct(a.premium24h, 2)}
      <td class="num">${a.premiumMax7d == null ? '–' : `${fmt(a.premiumMax7d, 2)}%`}</td>
      <td class="num">${carryMoney(a.openInterestUsd)}</td>
      <td class="num">${a.longs} : ${a.shorts}</td>
    </tr>`).join('');
  carryEls.empty.textContent = 'No perps loaded yet.';
  carryEls.empty.classList.toggle('hidden', assets.length > 0);
}

async function refreshCarry() {
  try {
    const resp = await fetch('/api/perps/carry');
    if (!resp.ok) throw new Error(await resp.text());
    carryData = await resp.json();
    renderCarry();
  } catch (err) {
    carryEls.empty.textContent = `Error: ${err.message}`;
    carryEls.empty.classList.remove('hidden');
  }
}

for (const th of carryEls.head) {
  th.querySelector('button').addEventListener('click', () => {
    const key = th.dataset.ckey;
    carrySort = carrySort.key === key ? { key, dir: -carrySort.dir } : { key, dir: key === 'name' ? 1 : -1 };
    save('carry.sort', carrySort);
    renderCarry();
  });
}

window.openCarry = () => {
  if (carryStarted) {
    renderCarry();
    return;
  }
  carryStarted = true;
  refreshCarry();
  setInterval(refreshCarry, CARRY_REFRESH_MS);
};
