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
  async function get(url, part) {
    try {
      const r = await fetch(url, { headers: { 'X-Live': part || '1' }, redirect: 'error' });
      if (r.status === 401) { location.href = '/login'; return null; }
      if (!r.ok) { offline('새 값을 가져오지 못했습니다. 화면의 값은 이전 것입니다.'); return null; }
      offline(); return r;
    } catch { offline('모니터링 서버에 연결할 수 없습니다. 화면의 값은 이전 것입니다.'); return null; }
  }
  const every = (sec, f) => { let busy = false; setInterval(async () => { if (document.hidden || busy) return; busy = true; try { await f(); } finally { busy = false; } }, sec * 1000); };
  for (const live of document.querySelectorAll('#live,#top[data-every]')) every(+live.dataset.every, async () => {
    const parts = [live, ...(live.dataset.with || '').split(' ').filter(Boolean).map(i => document.getElementById(i)).filter(Boolean)];
    // 글자를 고르거나 입력하는 중이면 바꾸지 않음
    if (String(getSelection()) || live.contains(document.activeElement) && document.activeElement.matches('input,select')) return;
    const r = await get(location.href, live.id); if (!r) return;
    const doc = new DOMParser().parseFromString(await r.text(), 'text/html');
    for (const p of parts) {
      const n = doc.getElementById(p.id); if (!n) continue;
      const sx = [...p.querySelectorAll('.scroll')].map(x => x.scrollLeft);
      const at = p.contains(document.activeElement) && document.activeElement.closest('a')?.getAttribute('href');
      p.replaceChildren(...n.childNodes);
      p.querySelectorAll('.scroll').forEach((x, i) => { x.scrollLeft = sx[i] || 0; });
      if (at) [...p.querySelectorAll('a')].find(a => a.getAttribute('href') === at)?.focus({ preventScroll: true });
    }
  });

  // ── 기간 ─────────────────────────────────────────────────
  // 화면의 시각은 전부 모니터링 서버 시간대. 브라우저 시간대가 다르면 그만큼 옮긴 Date 를 씀
  const two = n => String(n).padStart(2, '0');
  const tz = +document.body.dataset.tz || 0, same = tz === -60 * new Date().getTimezoneOffset();
  const at = t => { const d = new Date(t * 1000); return same ? d : new Date((t + tz + d.getTimezoneOffset() * 60) * 1000); };
  const when = document.querySelector('.when');
  // 기간을 바꾸면 화면을 새로 읽으므로 보던 위치를 기억했다가 돌아감
  const keep = () => { try { sessionStorage.setItem('y', location.pathname + ' ' + scrollY); } catch { /* 저장 못 하면 위로 */ } };
  const go = href => { keep(); location.href = href; };
  try { const [p, y] = (sessionStorage.getItem('y') || '').split(' '); sessionStorage.removeItem('y'); if (p === location.pathname) addEventListener('load', () => scrollTo(0, +y)); } catch { /* 없어도 됨 */ }
  when?.addEventListener('click', e => { if (e.target.closest('a')) keep(); });
  function pickRange(a, b) {
    const u = new URL(location.href), q = u.searchParams;
    q.delete('range'); q.delete('csv'); q.set('from', Math.floor(a)); q.set('to', Math.ceil(b)); go(u.href);
  }
  const pick = document.querySelector('.pick');
  if (pick) {
    const cal = pick.querySelector('.cal'), f = pick.querySelector('form'), from = f.elements.from, to = f.elements.to;
    const ymd = d => `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`;
    const today = ymd(at(Date.now() / 1000)), first = +cal.dataset.first ? ymd(at(+cal.dataset.first)) : '';
    let [Y, M] = (to.value || today).split('-').map(Number), half = false;
    const show = move => {
      const a = from.value.slice(0, 10), b = to.value.slice(0, 10) || (half ? a : today), head = el('div', 'calhead');
      const mv = (t, n, l) => { const x = el('button', 'small', t); x.type = 'button'; x.setAttribute('aria-label', l); x.onclick = () => { M += n; if (M < 1) { M = 12; Y--; } if (M > 12) { M = 1; Y++; } show(); cal.querySelector(`[aria-label="${l}"]`).focus(); }; return x; };
      head.append(mv('◀', -1, '이전 달'), el('b', '', `${Y}년 ${M}월`), mv('▶', 1, '다음 달'));
      const g = el('div', 'grid');
      for (const w of '월화수목금토일') g.append(el('span', 'w', w));
      const lead = (new Date(Y, M - 1, 1).getDay() + 6) % 7, last = new Date(Y, M, 0).getDate();
      for (let i = 0; i < lead; i++) g.append(el('span'));
      for (let d = 1; d <= last; d++) {
        const k = `${Y}-${two(M)}-${two(d)}`, x = el('button', '', d); x.type = 'button'; x.dataset.d = k;
        x.disabled = k > today; if (first && k < first) { x.classList.add('old'); x.title = '수집한 값이 없는 날'; }
        if (k === a || k === b) x.classList.add('end'); else if (k > a && k < b) x.classList.add('in');
        if (k === today) x.setAttribute('aria-current', 'date');
        x.setAttribute('aria-pressed', k >= a && k <= b);
        x.onclick = () => { // 첫 번째는 시작, 두 번째는 끝. 거꾸로 골라도 됨
          if (half) { const s = from.value.slice(0, 10), [p, q] = k < s ? [k, s] : [s, k]; from.value = p + 'T00:00'; to.value = q + 'T23:59'; half = false; }
          else { from.value = k + 'T00:00'; to.value = k + 'T23:59'; half = true; }
          show(k);
        };
        g.append(x);
      }
      cal.replaceChildren(head, g, el('p', 'dim', half ? '끝 날짜를 누르세요. 하루만 볼 거면 그대로 두세요.' : '시작 날짜를 누르세요.'));
      if (move) cal.querySelector(`[data-d="${move}"]`)?.focus();
    };
    show();
    from.addEventListener('change', () => { half = false; show(); }); to.addEventListener('change', () => { half = false; show(); });
    f.addEventListener('submit', () => { keep(); for (const x of f.querySelectorAll('input,select')) if (!x.value) x.disabled = true; });
    addEventListener('pageshow', () => f.querySelectorAll('input,select').forEach(x => { x.disabled = false; }));
    document.addEventListener('click', e => { if (pick.open && !e.composedPath().includes(pick)) pick.open = false; });
    document.addEventListener('keydown', e => { if (e.key === 'Escape' && pick.open) { pick.open = false; pick.querySelector('summary').focus(); } });
  }

  // ── 그래프 ───────────────────────────────────────────────
  const bytes = v => { const u = ['B', 'kB', 'MB', 'GB', 'TB']; let i = 0; while (v >= 1024 && i < 4) { v /= 1024; i++; } return (i ? v.toFixed(v < 10 && v % 1 ? 1 : 0) : v) + ' ' + u[i]; };
  const num = v => v == null ? '–' : Math.abs(v) >= 100 ? Math.round(v).toLocaleString('en') : String(+v.toFixed(v < 1 ? 2 : 1));
  const fmt = (v, u) => v == null ? '–' : u === 'B' ? bytes(v) : num(v) + (u === '%' ? '%' : u ? ' ' + u : '');
  const clock = t => { const d = at(t); return `${two(d.getMonth() + 1)}-${two(d.getDate())} ${two(d.getHours())}:${two(d.getMinutes())}`; };
  const all = []; let moving = false; addEventListener('pageshow', () => { moving = false; });
  const sync = window.uPlot && uPlot.sync('pgmonhub');

  // uPlot 은 null 이면 선을 끊고 undefined 면 잇는다. 짧게 빈 곳만 잇고, 길게 비면 끊어서 수집이 멈춘 것을 보여 줌
  function bridge(t, v, gap) {
    const o = v.slice(); let last = -1;
    for (let i = 0; i < o.length; i++) if (o[i] != null) { if (last >= 0 && i - last > 1 && t[i] - t[last] <= gap) o.fill(undefined, last + 1, i); last = i; }
    return o;
  }
  // series: {name, v, dash(지난 기간), c(색 번호)}. opt.stack 이면 쌓은 막대, opt.sess 는 누른 시각의 세션으로 갈 곳들
  function draw(box, t, series, events, gap, opt = {}) {
    const raw = series.map(s => s.v), col = k => series[k].c ?? k % 8 + 1;
    // 쌓은 막대: 위층부터 누적값으로 그리면 아래층이 덮어서 쌓인 것처럼 보임
    if (opt.stack) { series = series.map((s, k) => ({ ...s, c: k % 8 + 1, k, v: s.v.map((v, i) => v == null ? null : raw.slice(0, k + 1).reduce((a, r) => a + (r[i] || 0), 0)) })).reverse(); }
    else series = series.map((s, k) => ({ ...s, k, v: bridge(t, s.v, gap) }));
    const unit = box.dataset.unit, has = series.some(s => s.v.some(v => v != null));
    const data = [t, ...series.map(s => s.v)];
    const old = all.find(c => c.box === box);
    if (old && has && old.n === series.length) { if (old.pin) return; old.ev = events; old.raw = raw; old.u.setData(data); return; }
    if (old) { old.u.destroy(); all.splice(all.indexOf(old), 1); }
    box.replaceChildren();
    if (!has) { box.append(el('div', 'none', '이 기간에 수집한 값이 없습니다')); return; }
    const c = { box, n: series.length, ev: events, raw }, grid = css('--hair'), ink = css('--ink2'), font = '12px ' + getComputedStyle(document.body).fontFamily;
    const wide = (box.clientWidth - 90) / t.length >= 6; // 막대가 좁으면 사이를 띄우지 않음 (흐려 보임)
    const tip = el('div', 'tip'); tip.hidden = true;
    const axis = { stroke: ink, font, grid: { stroke: grid, width: 1 }, ticks: { show: false } };
    c.u = new uPlot({
      tzDate: at, width: box.clientWidth, height: 170, legend: { show: false }, padding: [8, 20, 0, 0],
      cursor: { y: false, sync: { key: sync.key }, points: { size: 8, show: !opt.stack }, drag: { x: !!when, y: false, setScale: false }, bind: { dblclick: () => () => { const w = document.getElementById('wide'); if (w) go(w.href); } } },
      scales: { y: { range: (u, lo, hi) => [0, unit === '%' ? Math.max(hi > 50 ? 100 : hi * 1.3, 5) : Math.max(hi * 1.15, unit === 'B' ? 1024 : 1)] } },
      axes: [{ ...axis, grid: { show: false }, space: 70, size: 26, values: (u, v) => { const long = t[t.length - 1] - t[0] > 90000; return v.map(x => { const d = at(x); return long ? `${d.getMonth() + 1}/${d.getDate()}` + (v[1] - v[0] < 86400 ? ` ${d.getHours()}시` : '') : two(d.getHours()) + ':' + two(d.getMinutes()); }); } },
        { ...axis, size: 62, space: 34, ...(unit === 'B' && { incrs: Array.from({ length: 44 }, (_, i) => 2 ** i) }), values: (u, v) => v.map(x => unit === 'B' ? bytes(x) : unit === '%' ? x + '%' : x >= 10000 ? (x / 1000) + 'K' : x) }],
      series: [{}, ...series.map((s, i) => ({ label: s.name, stroke: opt.stack ? wide ? css('--surface') : css('--s' + col(i)) : css('--s' + col(i)), width: opt.stack ? +wide : s.dash ? 1.5 : 2, spanGaps: false, ...(s.dash && { dash: [4, 4], alpha: .65 }),
        ...(opt.stack && { fill: css('--s' + col(i)), paths: uPlot.paths.bars({ size: [1, 40], gap: +wide }) }),
        // 양옆이 비어 선이 안 그려지는 값만 점으로
        points: { show: !opt.stack, size: 6, fill: css('--s' + col(i)), filter: (u, k) => u.data[k].flatMap((v, j, d) => v != null && (d[j - 1] === null || !j) && (d[j + 1] === null || j === d.length - 1) ? [j] : []) } }))],
      hooks: {
        setSelect: [u => { // 끌어서 고른 구간을 기간으로. 살짝 움직인 것은 클릭으로 봄. 같이 움직이는 다른 그래프에서도 불리므로 한 번만
          const s = u.select; if (s.width < 8) return;
          const a = u.posToVal(s.left, 'x'), b = u.posToVal(s.left + s.width, 'x');
          if (!moving) { moving = true; pickRange(a, b); }
        }],
        draw: [u => { // 알림이 생긴 시각
          const g = u.ctx; g.save();
          for (const e of c.ev || []) { const x = u.valToPos(e.t, 'x', true); if (x < u.bbox.left || x > u.bbox.left + u.bbox.width) continue; g.fillStyle = css(e.sev === 'CRIT' ? '--crit' : '--warn'); g.fillRect(Math.round(x), u.bbox.top, 2, u.bbox.height * .16); }
          g.restore();
        }],
        setCursor: [u => {
          if (c.pin) return;
          let i = u.cursor.idx; if (i == null || u.cursor.left < 0) { tip.hidden = true; return; }
          if (u.select.width >= 8) { // 끄는 중에는 값 대신 고른 구간을 보여 줌
            tip.replaceChildren(el('b', '', clock(u.posToVal(u.select.left, 'x')) + ' ~ ' + clock(u.posToVal(u.select.left + u.select.width, 'x')))); tip.hidden = false;
            tip.style.left = Math.max(0, Math.min(box.clientWidth - tip.offsetWidth, u.select.left + u.over.offsetLeft)) + 'px'; tip.style.top = '-34px'; return;
          }
          if (u.data.slice(1).every(v => v[i] == null)) for (const j of [i - 1, i + 1]) if (u.data.slice(1).some(v => v[j] != null)) { i = j; break; }
          tip.replaceChildren(el('b', '', clock(u.data[0][i])));
          if (opt.stack) tip.append(el('div', '', '합계 ' + fmt(c.raw.reduce((a, r) => a + (r[i] || 0), 0), unit)));
          series.forEach((s, k) => { const v = c.raw[s.k][i]; if (opt.stack && !v) return; const d = el('div', 's' + col(k)); d.append(el('i', s.dash ? 'dash' : ''), (series.length > 1 || box.dataset.key ? s.name + ' ' : '')); d.append(el('b', '', fmt(v, unit))); tip.append(d); });
          const step = (t[1] - t[0]) || 60;
          for (const e of (c.ev || []).filter(e => e.t >= u.data[0][i] && e.t < u.data[0][i] + step).slice(0, 3)) tip.append(el('div', 'e', e.text));
          tip.hidden = false;
          const over = box.getBoundingClientRect(), x = u.cursor.left + u.over.offsetLeft;
          tip.style.left = Math.max(0, x + 14 + tip.offsetWidth > over.width ? x - tip.offsetWidth - 14 : x + 14) + 'px'; tip.style.top = '6px';
        }]
      }
    }, data, box);
    box.append(tip); all.push(c);
    // 누르면 설명 상자를 고정하고 그 시각의 세션으로 가는 링크를 보여 줌. 다시 누르거나 Esc 로 닫음
    c.unpin = () => { c.pin = false; tip.classList.remove('pin'); tip.hidden = true; };
    let down = 0;
    c.u.over.addEventListener('mousedown', e => { down = e.clientX; });
    c.u.over.addEventListener('click', e => {
      if (Math.abs(e.clientX - down) > 4 || !opt.sess) return;
      const was = c.pin; all.forEach(x => x.pin && x.unpin()); if (was) return;
      const i = c.u.cursor.idx; if (i == null || tip.hidden) return;
      const at0 = c.u.data[0][i], span = (t[1] - t[0]) || 60, p = el('p', 'go', '이 시각의 세션');
      for (const s of opt.sess) { const a = el('a', '', s.name || '보기'); a.href = `${s.href}?at=${at0}&span=${span}`; p.append(' ', a); }
      tip.append(p); tip.classList.add('pin'); c.pin = true;
      const w = box.getBoundingClientRect().width, x = c.u.cursor.left + c.u.over.offsetLeft;
      tip.style.left = Math.max(0, x + 14 + tip.offsetWidth > w ? x - tip.offsetWidth - 14 : x + 14) + 'px';
    });
  }
  document.addEventListener('keydown', e => { if (e.key === 'Escape') all.forEach(c => c.pin && c.unpin()); });
  const legend = (box, names) => box.replaceChildren(...names.map((n, i) => { const s = el('span', 's' + (i % 8 + 1)); s.append(el('i'), n); return s; }));
  const grp = document.querySelector('.charts[data-src]');
  async function load() {
    const r = await get(grp.dataset.src); if (!r) return;
    const d = await r.json(), nodes = d.nodes.slice(0, 8), lg = document.getElementById('legend');
    legend(lg, nodes.map(n => n.name));
    const past = (d.past || []).slice(0, 8), sess = nodes.map(n => ({ name: n.name, href: `${grp.dataset.cluster}/db/${n.id}/sessions` }));
    if (past.length) { const s = el('span', 'past'); s.append(el('i', 'dash'), '비교한 기간'); lg.append(s); }
    if (d.events.length) { const s = el('span', 'ev ' + (d.events.some(e => e.sev === 'CRIT') ? 'sev-c' : 'sev-w')); s.append(el('i'), '알림 발생'); lg.append(s); }
    if (d.nodes.length > 8) lg.append(el('span', '', `DB ${d.nodes.length}개 중 8개만 그립니다`));
    grp.querySelectorAll('.chart').forEach(b => draw(b, d.t, [...nodes.map(n => ({ name: n.name, v: n.v[b.dataset.key] })), ...past.map((n, i) => ({ name: n.name + ' 전', v: n.v[b.dataset.key], dash: true, c: i + 1 }))], d.events, d.gap, { sess }));
  }
  const lds = document.querySelector('.charts[data-load]');
  async function loads() {
    const r = await get(lds.dataset.load); if (!r) return;
    const d = await r.json();
    lds.querySelectorAll('.chart').forEach(b => {
      const x = d[b.dataset.node]; if (!x) return;
      legend(document.getElementById('waits'), x.s.map(s => s.name));
      draw(b, x.t, x.s, [], x.gap, { stack: true, sess: [{ href: `${lds.dataset.cluster}/db/${b.dataset.node}/sessions` }] });
    });
  }
  if (window.uPlot) {
    if (lds) { loads(); if (lds.dataset.every) every(+lds.dataset.every, loads); }
    if (grp) { load(); if (grp.dataset.every) every(+grp.dataset.every, load); }
    document.querySelectorAll('.chart[data-chart]').forEach(b => {
      const d = JSON.parse(b.dataset.chart);
      if (d.s.length > 1) { const l = el('div', 'legend'); legend(l, d.s.map(s => s.name)); b.before(l); }
      const to = b.closest('[data-sess]')?.dataset.sess;
      draw(b, d.t, d.s, [], d.gap, { stack: !!b.dataset.stack, sess: to && [{ href: to }] });
    });
    let tm; addEventListener('resize', () => { clearTimeout(tm); tm = setTimeout(() => all.forEach(c => c.u.setSize({ width: c.box.clientWidth, height: 170 })), 120); });
    matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => location.reload());
  }
})();
