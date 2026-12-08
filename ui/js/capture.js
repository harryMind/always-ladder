// 模型连通页、日志页与顶部版本更新横幅

import {
  $, $$, esc, fmtB, S,
  setText, setCls, setW, show, toast, openModal,
} from './core.js';
import { api, act } from './api.js';

/* ── 更新横幅 ── */
export function renderUpdate() {
  const u = S.update, bar = $('#updBar');
  if (!u || !bar) { show(bar, false); return; }
  const L = u.latest || {}, st = u.state, p = u.progress || {};
  const dismissed = !!(S.updDismissed && L.version && S.updDismissed === L.version);
  const visible = (st === 'available' || st === 'downloading' || st === 'ready' || st === 'installing') || (st === 'error' && !!L.version);
  show(bar, visible && !dismissed);
  if (!visible) return;
  setCls(bar, 'err', st === 'error');
  const pct = p.total ? Math.min(100, Math.round(p.done / p.total * 100)) : 0;
  if (st === 'downloading') { setText($('#updTitle'), '正在下载 ' + (L.version || '')); setText($('#updSub'), fmtB(p.done) + ' / ' + fmtB(p.total) + ' · ' + pct + '%'); }
  else if (st === 'ready') { setText($('#updTitle'), '新版本 ' + (L.version || '') + ' 已下载'); setText($('#updSub'), '点「立即更新」静默安装并自动重启，订阅与设置保留'); }
  else if (st === 'installing') { setText($('#updTitle'), '正在安装 ' + (L.version || '')); setText($('#updSub'), '安装完成后自动启动新版本，请勿关闭窗口'); }
  else if (st === 'error') { setText($('#updTitle'), '更新失败'); setText($('#updSub'), u.message || ''); }
  else { setText($('#updTitle'), '发现新版本 ' + (L.version || '')); setText($('#updSub'), '当前 v' + (u.current || '') + ' · 不会打断代理，点「立即更新」才下载安装'); }
  show($('#updProg'), st === 'downloading');
  setW($('#updProgBar'), pct);
  setText($('#bUpdNow'), st === 'ready' ? '立即更新' : st === 'downloading' ? '下载中…' : st === 'installing' ? '安装中…' : '下载并更新');
  $('#bUpdNow').disabled = (st === 'downloading' || st === 'installing');
}

/* ── 日志页 ── */
export async function loadLogs() {
  try { S.logs = await api('GET', 'logs?n=300') || []; renderLogs(); }
  catch (e) { toast('日志加载失败：' + e.message, 'bad'); }
}

export function renderLogs() {
  const rows = S.logLevel ? S.logs.filter(x => x.level === S.logLevel) : S.logs;
  setText($('#logCount'), 'ladder.log · 显示 ' + rows.length + ' / ' + S.logs.length + ' 条');
  const box = $('#logBox'); if (!box) return;
  const sig = S.logLevel + '|' + rows.length + '|' + (rows[0] ? rows[0].at : '');
  if (box.__sig === sig) return;
  box.__sig = sig;
  const frag = document.createDocumentFragment();
  for (const x of rows) {
    const sp = document.createElement('span');
    sp.className = x.level;
    sp.textContent = new Date(x.at * 1000).toLocaleString('zh-CN', { hour12: false }) + ' ' + x.level.padEnd(7) + ' ' + String(x.mod || '').padEnd(6) + ' ' + x.msg + '\n';
    frag.appendChild(sp);
  }
  box.innerHTML = '';
  box.appendChild(frag);
}

/* ── 模型连通页 ── */
function capProvName(id) {
  const c = S.capture;
  if (!c) return id;
  const p = (c.providers || []).find(x => x.id === id);
  return p ? p.name : id;
}
function capProbeTag(pr) {
  if (!pr) return '<span class="tag">未探针</span>';
  if (pr.label === 'ok') return '<span class="tag ok">接通</span>';
  if (pr.label === 'blocked') return '<span class="tag warn">风控</span>';
  return '<span class="tag bad">不通</span>';
}

export function renderCapture() {
  const c = S.capture; if (!c) return;
  const provs = c.providers || [];
  $('#capProviders').innerHTML = provs.map(p => {
    const pr = (c.probes || {})[p.id];
    return '<div class="cap-card"><b>' + esc(p.name) + '</b><div>' + capProbeTag(pr) + (pr ? ' <span class="small mut">' + (pr.status == null ? '超时' : pr.status) + ' · ' + pr.ms + ' ms</span>' : '') + '</div><div><button class="btn sm" data-probe="' + p.id + '">探针</button></div></div>';
  }).join('');
  $('#capChips').innerHTML = [''].concat(provs.map(p => p.id)).map(id => '<button class="chip' + (S.capF === id ? ' on' : '') + '" data-capf="' + id + '">' + (id ? esc(capProvName(id)) : '全部') + '</button>').join('');
  const rows = (c.done || []).concat((c.active || []).map(a => Object.assign({}, a, { active: true })));
  const flt = rows.filter(r => !S.capF || r.provider === S.capF);
  setText($('#capCount'), '会话 ' + flt.length + ' / ' + rows.length + ' · 进行中 ' + (c.active || []).length);
  show($('#capEmpty'), !flt.length);
  $('#capBody').innerHTML = flt.slice(0, 120).map(r => {
    const res = r.active ? '<span class="tag warn">进行中</span>' : (r.result === 'ok' ? '<span class="tag ok">接通</span>' : '<span class="tag bad">无数据</span>');
    return '<tr><td class="small mut">' + new Date(r.first * 1000).toLocaleTimeString('zh-CN', { hour12: false }) + '</td><td>' + esc(capProvName(r.provider)) + '</td><td class="mono small">' + esc(r.host) + '</td><td class="small">' + esc(r.chain || '—') + '</td><td class="small">' + (r.active ? (r.age != null ? r.age + ' s' : '…') : (r.dur != null ? r.dur + ' s' : '—')) + '</td><td class="small mono">' + fmtB(r.up) + ' / ' + fmtB(r.down) + '</td><td>' + res + '</td></tr>';
  }).join('');
}

export function initCaptureAndLogs() {
  $('#bUpdNow').onclick = () => {
    const u = S.update || {};
    if (u.state === 'ready') {
      openModal('安装更新', '<p class="mut" style="font-size:13px">将静默安装 <b>' + esc(u.installer || '') + '</b> 并自动重启 ladder。安装期间代理会短暂中断；订阅、设置与节点画像保留。</p>',
        [{ label: '取消' }, { label: '安装并重启', primary: true, fn: () => act('update/install', {}, '正在安装并重启…') }]);
      return;
    }
    act('update/download', {}, '开始下载更新包…');
  };
  $('#bUpdLater').onclick = () => { const L = (S.update || {}).latest || {}; S.updDismissed = L.version || '1'; renderUpdate(); toast('已隐藏本次提示，可在设置页重新检查'); };
  $('#bUpdNotes').onclick = () => {
    const L = (S.update || {}).latest || {};
    openModal('更新说明 · ' + (L.version || ''), '<pre class="explain" style="white-space:pre-wrap;max-height:46vh;overflow:auto;font:12.5px/1.55 var(--font);margin:0">' + esc(L.notes || '（该版本没有发布说明）') + '</pre>', [{ label: '关闭', primary: true }]);
  };

  $('#bRefreshLog').onclick = loadLogs;
  $$('.chip[data-lv]').forEach(ch => {
    ch.onclick = () => {
      S.logLevel = ch.dataset.lv;
      $$('.chip[data-lv]').forEach(x => setCls(x, 'on', x === ch));
      renderLogs();
    };
  });

  document.addEventListener('click', e => {
    const pb = e.target.closest('[data-probe]');
    if (pb) {
      toast('探针进行中…');
      api('POST', 'capture/probe', { provider: pb.dataset.probe })
        .then(() => api('GET', 'capture'))
        .then(c => { S.capture = c; renderCapture(); toast('探针完成'); })
        .catch(err => toast('探针失败：' + err.message, 'bad'));
      return;
    }
    const cf = e.target.closest('[data-capf]');
    if (cf) { S.capF = cf.dataset.capf; renderCapture(); }
  });
  $('#bCapProbeAll').onclick = () => {
    toast('全厂商探针进行中…');
    api('POST', 'capture/probe', {})
      .then(() => api('GET', 'capture'))
      .then(c => { S.capture = c; renderCapture(); toast('全厂商探针完成'); })
      .catch(err => toast('探针失败：' + err.message, 'bad'));
  };
}
