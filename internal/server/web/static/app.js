// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub
'use strict';
(() => {
  const css = n => getComputedStyle(document.documentElement).getPropertyValue(n).trim();
  const el = (t, c, x) => { const e = document.createElement(t); if (c) e.className = c; if (x != null) e.textContent = x; return e; };

  // 확인이 필요한 버튼 / 고르면 바로 저장되는 선택 상자
  document.addEventListener('click', e => { const b = e.target.closest('[data-confirm]'); if (b && !confirm(b.dataset.confirm)) e.preventDefault(); });
  document.addEventListener('change', e => { if (e.target.matches('[data-submit]')) e.target.form.submit(); });

  // ── 자동 갱신 ────────────────────────────────────────────
  let off;
  const offline = m => { if (!m) { off?.remove(); off = null; return; } if (!off) { off = el('p', 'offline'); off.setAttribute('role', 'alert'); document.body.append(off); } off.textContent = m; };
  async function get(url) {
    try {
      const r = await fetch(url, { headers: { 'X-Live': '1' }, redirect: 'error' });
      if (r.status === 401) { location.href = '/login'; return null; }
      if (!r.ok) { offline('새 값을 가져오지 못했습니다. 화면의 값은 이전 것입니다.'); return null; }
      offline(); return r;
    } catch { offline('모니터링 서버에 연결할 수 없습니다. 화면의 값은 이전 것입니다.'); return null; }
  }
  const every = (sec, f) => { let busy = false; setInterval(async () => { if (document.hidden || busy) return; busy = true; try { await f(); } finally { busy = false; } }, sec * 1000); };
  const live = document.getElementById('live');
  if (live) every(+live.dataset.every, async () => {
    // 글자를 고르거나 입력하는 중이면 바꾸지 않음
    if (String(getSelection()) || live.contains(document.activeElement) && document.activeElement.matches('input,select')) return;
    const r = await get(location.href); if (!r) return;
    const n = new DOMParser().parseFromString(await r.text(), 'text/html').getElementById('live');
    if (!n) return;
    const sx = [...live.querySelectorAll('.scroll')].map(x => x.scrollLeft);
    const at = document.activeElement?.closest?.('#live a')?.getAttribute('href');
    live.replaceChildren(...n.childNodes);
    live.querySelectorAll('.scroll').forEach((x, i) => { x.scrollLeft = sx[i] || 0; });
    if (at) [...live.querySelectorAll('a')].find(a => a.getAttribute('href') === at)?.focus({ preventScroll: true });
  });

  // ── 그래프 ───────────────────────────────────────────────
  const bytes = v => { const u = ['B', 'kB', 'MB', 'GB', 'TB']; let i = 0; while (v >= 1024 && i < 4) { v /= 1024; i++; } return (i ? v.toFixed(v < 10 && v % 1 ? 1 : 0) : v) + ' ' + u[i]; };
  const num = v => v == null ? '–' : Math.abs(v) >= 100 ? Math.round(v).toLocaleString('en') : String(+v.toFixed(v < 1 ? 2 : 1));
  const fmt = (v, u) => v == null ? '–' : u === 'B' ? bytes(v) : num(v) + (u === '%' ? '%' : u ? ' ' + u : '');
  const two = n => String(n).padStart(2, '0');
  const clock = t => { const d = new Date(t * 1000); return `${two(d.getMonth() + 1)}-${two(d.getDate())} ${two(d.getHours())}:${two(d.getMinutes())}`; };
  const all = [];
  const sync = window.uPlot && uPlot.sync('pgmonhub');

  // uPlot 은 null 이면 선을 끊고 undefined 면 잇는다. 짧게 빈 곳만 잇고, 길게 비면 끊어서 수집이 멈춘 것을 보여 줌
  function bridge(t, v, gap) {
    const o = v.slice(); let last = -1;
    for (let i = 0; i < o.length; i++) if (o[i] != null) { if (last >= 0 && i - last > 1 && t[i] - t[last] <= gap) o.fill(undefined, last + 1, i); last = i; }
    return o;
  }
  function draw(box, t, series, events, gap) {
    series = series.map(s => ({ name: s.name, v: bridge(t, s.v, gap) }));
    const unit = box.dataset.unit, has = series.some(s => s.v.some(v => v != null));
    const data = [t, ...series.map(s => s.v)];
    const old = all.find(c => c.box === box);
    if (old && has && old.n === series.length) { old.ev = events; old.u.setData(data); return; }
    if (old) { old.u.destroy(); all.splice(all.indexOf(old), 1); }
    box.replaceChildren();
    if (!has) { box.append(el('div', 'none', '이 기간에 수집한 값이 없습니다')); return; }
    const c = { box, n: series.length, ev: events }, grid = css('--hair'), ink = css('--ink2'), font = '12px ' + getComputedStyle(document.body).fontFamily;
    const tip = el('div', 'tip'); tip.hidden = true;
    const axis = { stroke: ink, font, grid: { stroke: grid, width: 1 }, ticks: { show: false } };
    c.u = new uPlot({
      width: box.clientWidth, height: 170, legend: { show: false }, padding: [8, 8, 0, 0],
      cursor: { y: false, sync: { key: sync.key }, points: { size: 8 }, drag: { x: false, y: false } },
      scales: { y: { range: (u, lo, hi) => [0, unit === '%' ? Math.max(hi > 50 ? 100 : hi * 1.3, 5) : Math.max(hi * 1.15, unit === 'B' ? 1024 : 1)] } },
      axes: [{ ...axis, grid: { show: false }, space: 70, size: 26, values: (u, v) => { const long = t[t.length - 1] - t[0] > 90000; return v.map(x => { const d = new Date(x * 1000); return long ? `${d.getMonth() + 1}/${d.getDate()}` + (v[1] - v[0] < 86400 ? ` ${d.getHours()}시` : '') : two(d.getHours()) + ':' + two(d.getMinutes()); }); } },
        { ...axis, size: 62, space: 34, ...(unit === 'B' && { incrs: Array.from({ length: 44 }, (_, i) => 2 ** i) }), values: (u, v) => v.map(x => unit === 'B' ? bytes(x) : unit === '%' ? x + '%' : x >= 10000 ? (x / 1000) + 'K' : x) }],
      series: [{}, ...series.map((s, i) => ({ label: s.name, stroke: css('--s' + (i % 8 + 1)), width: 2, spanGaps: false,
        // 양옆이 비어 선이 안 그려지는 값만 점으로
        points: { show: true, size: 6, fill: css('--s' + (i % 8 + 1)), filter: (u, k) => u.data[k].flatMap((v, j, d) => v != null && (d[j - 1] === null || !j) && (d[j + 1] === null || j === d.length - 1) ? [j] : []) } }))],
      hooks: {
        draw: [u => { // 알림이 생긴 시각
          const g = u.ctx; g.save();
          for (const e of c.ev || []) { const x = u.valToPos(e.t, 'x', true); if (x < u.bbox.left || x > u.bbox.left + u.bbox.width) continue; g.fillStyle = css(e.sev === 'CRIT' ? '--crit' : '--warn'); g.fillRect(Math.round(x), u.bbox.top, 2, u.bbox.height * .16); }
          g.restore();
        }],
        setCursor: [u => {
          let i = u.cursor.idx; if (i == null || u.cursor.left < 0) { tip.hidden = true; return; }
          if (u.data.slice(1).every(v => v[i] == null)) for (const j of [i - 1, i + 1]) if (u.data.slice(1).some(v => v[j] != null)) { i = j; break; }
          tip.replaceChildren(el('b', '', clock(u.data[0][i])));
          series.forEach((s, k) => { const d = el('div', 's' + (k % 8 + 1)); d.append(el('i'), (series.length > 1 || box.dataset.key ? s.name + ' ' : '')); d.append(el('b', '', fmt(u.data[k + 1][i], unit))); tip.append(d); });
          const step = (t[1] - t[0]) || 60;
          for (const e of (c.ev || []).filter(e => e.t >= u.data[0][i] && e.t < u.data[0][i] + step).slice(0, 3)) tip.append(el('div', 'e', e.text));
          tip.hidden = false;
          const over = box.getBoundingClientRect(), x = u.cursor.left + u.over.offsetLeft;
          tip.style.left = Math.max(0, x + 14 + tip.offsetWidth > over.width ? x - tip.offsetWidth - 14 : x + 14) + 'px'; tip.style.top = '6px';
        }]
      }
    }, data, box);
    box.append(tip); all.push(c);
  }
  const grp = document.querySelector('.charts[data-src]');
  async function load() {
    const r = await get(grp.dataset.src); if (!r) return;
    const d = await r.json(), nodes = d.nodes.slice(0, 8), lg = document.getElementById('legend');
    lg.replaceChildren(...nodes.map((n, i) => { const s = el('span', 's' + (i + 1)); s.append(el('i'), n.name); return s; }));
    if (d.events.length) { const s = el('span', 'ev ' + (d.events.some(e => e.sev === 'CRIT') ? 'sev-c' : 'sev-w')); s.append(el('i'), '알림 발생'); lg.append(s); }
    if (d.nodes.length > 8) lg.append(el('span', '', `DB ${d.nodes.length}개 중 8개만 그립니다`));
    grp.querySelectorAll('.chart').forEach(b => draw(b, d.t, nodes.map(n => ({ name: n.name, v: n.v[b.dataset.key] })), d.events, d.gap));
  }
  if (window.uPlot) {
    if (grp) { load(); every(+grp.dataset.every, load); }
    document.querySelectorAll('.chart[data-chart]').forEach(b => {
      const d = JSON.parse(b.dataset.chart);
      if (d.s.length > 1) { const l = el('div', 'legend'); d.s.forEach((s, i) => { const x = el('span', 's' + (i + 1)); x.append(el('i'), s.name); l.append(x); }); b.before(l); }
      draw(b, d.t, d.s, [], d.gap);
    });
    let tm; addEventListener('resize', () => { clearTimeout(tm); tm = setTimeout(() => all.forEach(c => c.u.setSize({ width: c.box.clientWidth, height: 170 })), 120); });
    matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => location.reload());
  }
})();
