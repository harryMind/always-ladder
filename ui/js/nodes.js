// 节点矩阵页：筛选、排序、收藏、近 1h 延迟均值（超时=10000ms）、单测、详情弹窗与大列表分批展开

import {
  $, $$, esc, ago, latTier, purityTag, S,
  setText, setHTML, setCls, show, reconcile, scheduleRender, openModal,
} from './core.js';
import { act, toggleFavorite, probeSingleNode } from './api.js';

function capOk(n) {
  const c = S.cap;
  if (c.fav && !n.favorite) return false;
  if (c.resi && n.hosting !== false) return false;
  if (c.pure && n.purity !== '纯净') return false;
  if (c.fast && !(n.latencyMs && n.latencyMs < 150)) return false;
  if (c.speed && !(n.speedMbps >= 20)) return false;
  return true;
}

function calcAvg1h(n) {
  if (n.avg1h != null) return { avg: n.avg1h, cnt: n.count1h || 0, to: n.timeouts1h || 0 };
  const h = n.history;
  if (!h || !Array.isArray(h.ms) || !h.ms.length) return null;
  const now = Date.now() / 1000, cutoff = now - 3600;
  let sum = 0, cnt = 0, to = 0;
  for (let i = 0; i < h.ms.length; i++) {
    if (Array.isArray(h.t) && h.t[i] != null && h.t[i] < cutoff) continue;
    cnt++;
    if (h.ms[i] == null) { sum += 10000; to++; } else { sum += Number(h.ms[i]) || 0; }
  }
  if (!cnt) return null;
  return { avg: Math.round(sum / cnt), cnt, to };
}

function renderAvg1h(n) {
  const r = calcAvg1h(n);
  if (!r) return '<span class="mut">—</span>';
  const sub = r.cnt ? ('<span class="sub2">' + r.cnt + '次' + (r.to ? ' · <span style="color:var(--bad-ink)">超时×' + r.to + '</span>' : '') + '</span>') : '';
  return '<span class="num ' + latTier(r.avg) + '" title="最近 1 小时平均延迟（超时按 10000 ms 计入）">' + r.avg + '</span><span class="small mut"> ms</span>' + sub;
}

export function renderSpeed() {
  const sp = S.speed || {}, el = $('#speedState');
  if (!sp.running) { setText(el, sp.at ? ('上次测速 ' + ago(sp.at)) : ''); return; }
  setText(el, '测速中 ' + (sp.done || 0) + ' / ' + (sp.total || 0) + (sp.shell ? ' · ' + (sp.shell.split('-').pop() || '') : ''));
}

export function renderNodes() {
  const s = S.status, rs = S.regions || [];
  if (!s) return;
  const sel = $('#fRegion');
  const sig = rs.map(r => r.iso + ':' + (r.healthy || 0)).join(',');
  if (sel.__sig !== sig) {
    sel.__sig = sig; const v = sel.value;
    sel.innerHTML = '<option value="">全部地区</option>' + rs.map(r => '<option value="' + esc(r.iso) + '">' + esc(r.zh) + ' ' + esc(r.iso) + ' (' + (r.healthy || 0) + ')</option>').join('');
    sel.value = v;
  }
  const subs = (s && s.subscriptions) || [];
  const selSub = $('#fSub');
  const sigSub = subs.map(x => x.id + ':' + (x.count || 0) + ':' + (x.enabled === false ? 0 : 1)).join(',');
  if (selSub.__sig !== sigSub) {
    selSub.__sig = sigSub; const v = selSub.value;
    selSub.innerHTML = '<option value="">全部订阅</option>' + subs.map(x => '<option value="' + esc(x.id) + '">' + esc(x.name || x.id) + ' (' + (x.count || 0) + ')</option>').join('');
    selSub.value = v;
  }

  const manual = (s.policy || {}).selectMode === 'manual';
  const q = S.q.trim().toLowerCase();
  const INFO = /^(剩余流量|套餐到期|距离下次重置|过期时间|官网|订阅)/;
  const filterPseudo = !(s.policy && s.policy.filterPseudoNodes === false);
  const info = S.nodes.filter(n => n.pseudo || INFO.test(n.name || ''));
  let rows = S.nodes.filter(n =>
    (!filterPseudo || (!n.pseudo && !INFO.test(n.name || ''))) &&
    (!S.fRegion || n.region === S.fRegion || n.region === 'REGION-' + S.fRegion) &&
    (!S.fSub || n.sub === S.fSub) &&
    (!q || (n.name + ' ' + (n.exitIp || '') + ' ' + (n.isp || '')).toLowerCase().includes(q)) &&
    capOk(n));

  const k = S.sort.k, d = S.sort.d;
  rows = rows.slice().sort((a, b) => {
    if (k === 'region') { const fa = a.favorite ? 0 : 1, fb = b.favorite ? 0 : 1; if (fa !== fb) return fa - fb; }
    const va = a[k] ?? ((k === 'latencyMs' || k === 'avg1h') ? 1e9 : '');
    const vb = b[k] ?? ((k === 'latencyMs' || k === 'avg1h') ? 1e9 : '');
    return (va > vb ? 1 : va < vb ? -1 : 0) * d;
  });

  $$('#nodeTable th').forEach(th => {
    const arrow = th.dataset.k === k ? (d > 0 ? '▲' : '▼') : '';
    let sp = th.querySelector('.dir');
    if (!sp) { sp = document.createElement('span'); sp.className = 'dir'; th.appendChild(sp); }
    setText(sp, arrow);
  });

  const cur = s.plan && s.plan.selected;
  const realTotal = S.nodes.length - info.length;
  setText($('#nodeHint'), '共 ' + realTotal + ' 个节点 · 匹配 ' + rows.length + ' 个 · ' + (manual ? '当前为手动选节点模式' : '当前为地区自动选择（' + (cur || '—') + '）') + (info.length ? ' · 已过滤信息行 ' + info.length + ' 条' : ''));

  const empty = !rows.length;
  show($('#nodeEmpty'), empty);
  const wrap = $('#nodeTable').closest('.table-wrap');
  if (wrap) wrap.style.display = empty ? 'none' : '';
  if (empty) {
    const filtered = realTotal > 0;
    setText($('#nodeEmptyTitle'), filtered ? '没有匹配的节点' : '没有节点');
    setText($('#nodeEmptyText'), filtered ? '当前筛选（地区 / 订阅 / 搜索词）下没有结果，放宽条件试试。' : '到「订阅」页添加订阅链接，内核解析后节点会出现在这里。');
    show($('#nodeEmptyBtn'), !filtered);
  }

  const shown = rows.slice(0, S.nodeLimit);
  reconcile($('#nodeBody'), shown, n => n.sub + '|' + n.name, () => {
    const tr = document.createElement('tr');
    tr.innerHTML = '<td class="c-region"></td><td class="c-name"></td><td class="opt c-ip"></td>' +
      '<td class="n c-lat"></td><td class="n opt c-spd"></td><td class="opt c-pur"></td>' +
      '<td class="n opt c-ok"></td><td class="n opt c-trend"></td><td class="c-st"></td>';
    tr.onclick = e => { if (e.target.closest('button')) return; nodeDetail(tr.__node); };
    return tr;
  }, (el, n) => {
    el.__node = n;
    const isCurManual = manual && n.shell === (s.policy && s.policy.manualNode);
    setCls(el, 'dim', n.alive === false);
    setCls(el, 'cur', isCurManual || (!manual && n.inRegionGroup && (n.region === cur || n.region === 'REGION-' + cur) && n.name === (s.current && s.current.node)));
    setHTML(el.querySelector('.c-region'), '<span class="tag acc">' + esc(n.regionZh || '?') + '</span>' + (n.regionSource === 'exit' ? '' : '<span class="mut" title="尚未探测，地区来自节点名"> *</span>') + (n.mult ? ' <span class="small mut num">' + n.mult + 'x</span>' : ''));
    setHTML(el.querySelector('.c-name'), '<button type="button" class="star-btn' + (n.favorite ? ' on' : '') + '" data-favnode="' + esc(n.shell) + '" title="收藏/置顶">' + (n.favorite ? '★' : '☆') + '</button><span title="' + esc(n.name) + '">' + esc(n.name) + '</span><span class="sub2">' + esc(n.sub || '') + '</span>');
    setHTML(el.querySelector('.c-ip'), esc(n.exitIp || '—') + '<span class="sub2">' + esc(n.isp || '') + '</span>');
    const latBtnCls = S.probing[n.shell] ? 'lat-btn testing' : (n.latencyMs ? 'lat-btn num ' + latTier(n.latencyMs) : (n.alive === false ? 'lat-btn lat-slow' : 'lat-btn mut'));
    const latTxt = S.probing[n.shell] ? '测中…' : (n.latencyMs ? n.latencyMs + ' ms' : (n.alive === false ? '超时' : '点击测延迟'));
    setHTML(el.querySelector('.c-lat'), '<button type="button" class="' + latBtnCls + '" data-probenode="' + esc(n.shell) + '" data-probename="' + esc(n.name) + '" title="点击单独测试该节点延迟与纯净度">' + latTxt + '</button>');
    setHTML(el.querySelector('.c-spd'), n.speedMbps != null ? '<span class="num">' + n.speedMbps + '</span><span class="small mut"> Mbps</span>' + (n.speedAt ? '<span class="sub2">' + ago(n.speedAt) + '</span>' : '') : (n.speedError ? '<span class="small" style="color:var(--bad-ink)" title="' + esc(n.speedError) + '">失败</span>' : '<span class="mut">—</span>'));
    setHTML(el.querySelector('.c-trend'), renderAvg1h(n));
    setHTML(el.querySelector('.c-pur'), purityTag(n.purity) + (n.riskScore != null ? '<span class="sub2 num">纯净分 ' + n.riskScore + '</span>' : ''));
    setHTML(el.querySelector('.c-ok'), (n.okStreak ?? '—') + (n.failCount ? '<span class="sub2" style="color:var(--bad-ink)">失败×' + n.failCount + '</span>' : ''));
    setHTML(el.querySelector('.c-st'), (n.alive === false ? '<span class="tag bad">离线</span>' : n.inRegionGroup ? '<span class="tag">在线</span>' : '<span class="tag mut">未测</span>') + '<span class="sub2">' + ago(n.checkedAt) + '</span>');
  });

  const moreBox = $('#nodeMore');
  if (moreBox) {
    const rest = rows.length - shown.length;
    show(moreBox, rest > 0);
    if (rest > 0) setText($('#bNodeMore'), '加载更多（已显示 ' + shown.length + ' / ' + rows.length + ' 个）');
  }
}

function nodeDetail(n) {
  if (!n) return;
  const row = (k, v) => '<dt>' + k + '</dt><dd>' + v + '</dd>';
  openModal(n.name,
    '<dl class="kv">' +
    row('订阅', esc(n.sub || '—')) +
    row('地区', esc(n.regionZh || '') + ' <code>' + esc(n.region || '') + '</code>' + (n.regionSource === 'exit' ? '（出口实测）' : '（来自节点名，未探测）')) +
    row('出口 IP', '<span class="mono">' + esc(n.exitIp || '—') + '</span> ' + esc(n.country || '')) +
    row('ISP', esc(n.isp || '—')) +
    row('延迟', n.latencyMs ? '<span class="' + latTier(n.latencyMs) + '">' + n.latencyMs + ' ms</span>' : (n.alive === false ? '<span class="lat-slow">超时</span>' : '—')) +
    row('纯净度', esc(n.purity || '未判定') + (n.riskScore != null ? ' · 纯净分 ' + n.riskScore + ' / 100' : '')) +
    row('机房 / 代理标记', (n.hosting == null ? '未判定' : n.hosting ? '是' : '否') + ' / ' + (n.proxyFlag ? '有' : '无')) +
    row('连续成功 / 失败', (n.okStreak ?? '—') + ' / ' + (n.failCount || 0)) +
    row('状态', n.alive === false ? '离线' : n.inRegionGroup ? '在线（已入地区组）' : '未探测') +
    row('上次画像', ago(n.checkedAt)) +
    row('时区错位', n.tzMismatch === true ? '<span class="tag warn">错位</span> IP ' + (n.ipTimezone || '未测') + ' ↔ 设备本机' : n.tzMismatch === false ? '<span class="tag">一致</span>' : '<span class="tag mut">未测</span>') +
    row('中转延迟', n.relayMs != null ? '本机↔出口约 ' + n.relayMs + ' ms' + (n.relayVia === 'cf-meta' ? '（全程减出口 TCP 往返）' : '（节点服务器 TCP 握手）') : '—') +
    row('出口 TCP 往返', n.cfTcpRtt != null ? n.cfTcpRtt + ' ms（Cloudflare 边缘测）' : '—') +
    '</dl>',
    [{ label: '测延迟+纯净度', fn: () => probeSingleNode(n.shell, n.name) }, { label: '关闭', primary: true }]);
}

export function initNodes() {
  $$('.chip.cap').forEach(ch => {
    const flip = () => {
      const k = ch.dataset.cap;
      S.cap[k] = !S.cap[k];
      S.nodeLimit = 150;
      setCls(ch, 'on', S.cap[k]);
      ch.setAttribute('aria-checked', !!S.cap[k]);
      scheduleRender();
    };
    ch.onclick = flip;
    ch.onkeydown = e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); flip(); } };
  });
  $('#bCapClear').onclick = () => {
    S.cap = {}; S.nodeLimit = 150;
    $$('.chip.cap').forEach(ch => { setCls(ch, 'on', false); ch.setAttribute('aria-checked', false); });
    scheduleRender();
  };
  $('#bSpeedAll').onclick = () => act('speed', { shells: null }, '开始测速（逐个节点，约 8 秒/个）', 1200);
  $('#bProbeNodes').onclick = () => act('probe', { scope: 'all' }, '已触发全部节点测试（延迟 + 纯净度），逐行刷新');
  $('#fRegion').onchange = e => { S.fRegion = e.target.value; S.nodeLimit = 150; scheduleRender(); };
  $('#fSub').onchange = e => { S.fSub = e.target.value; S.nodeLimit = 150; scheduleRender(); };
  $('#fSearch').oninput = e => { S.q = e.target.value; S.nodeLimit = 150; scheduleRender(); };
  $$('#nodeTable th').forEach(th => {
    th.onclick = () => {
      const k = th.dataset.k;
      if (!k) return;
      S.sort = { k, d: S.sort.k === k ? -S.sort.d : 1 };
      scheduleRender();
    };
  });
  const bn = $('#bNodeMore');
  if (bn) bn.onclick = () => { S.nodeLimit += 200; scheduleRender(); };

  document.addEventListener('click', e => {
    const fb = e.target.closest('[data-favnode]');
    if (fb) { e.stopPropagation(); toggleFavorite(fb.dataset.favnode); return; }
    const pb = e.target.closest('[data-probenode]');
    if (pb) { e.stopPropagation(); probeSingleNode(pb.dataset.probenode, pb.dataset.probename); return; }
    const b = e.target.closest('[data-usenode]');
    if (b) { e.stopPropagation(); act('select', { mode: 'manual', node: b.dataset.usenode }, '已手动选用该节点'); }
  }, true);
}
