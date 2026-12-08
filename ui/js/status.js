// 状态页：模式条、KPI、实时流量、链路、地区卡、手动选节点卡（含收藏置顶与大列表分批展开）

import {
  $, $$, esc, ago, fmtB, fmtRate, latTier, MODES, ARMS, S,
  setText, setHTML, setCls, setW, show, reconcile, scheduleRender,
  openModal, copyPlainText, proxyEnvCmd,
} from './core.js';
import { act, toggleFavorite, probeSingleNode } from './api.js';

export function renderTraffic() {
  const t = S.traffic;
  if (!t || !t.ok) {
    ['#kDown', '#kUp', '#kTotal', '#kConns'].forEach(i => setText($(i), '—'));
    setText($('#kDownSub'), '内核未运行');
    setText($('#kUpSub'), '—');
    setText($('#kTotalSub'), '—');
    setText($('#kConnsSub'), '—');
    return;
  }
  setText($('#kDown'), fmtRate(t.down));
  setText($('#kUp'), fmtRate(t.up));
  setText($('#kDownSub'), '峰值 ' + fmtRate(t.peakDown));
  setText($('#kUpSub'), '峰值 ' + fmtRate(t.peakUp));
  setText($('#kTotal'), fmtB((t.downTotal || 0) + (t.upTotal || 0)));
  setText($('#kTotalSub'), '↓ ' + fmtB(t.downTotal) + ' · ↑ ' + fmtB(t.upTotal));
  setText($('#kConns'), t.connections || 0);
  setText($('#kConnsSub'), '内存 ' + fmtB(t.memory || 0));
}

export function renderStatus() {
  const s = S.status;
  if (!s) return;
  const k = s.kernel, c = s.current, g = s.guard, p = s.probe;
  const md = MODES[k.mode] ? k.mode : 'rule';
  setText($('#topSummary'), MODES[md][0] + (md === 'direct' ? ' · 出口为本机网络' : ' · ' + (c.regionZh || '') + ' ' + (c.node || '—') + ' · ' + (c.exitIp || '—')));
  setCls($('#footDot'), 'off', !k.running);
  setText($('#footKernel'), k.running ? ('内核运行中 ' + (k.version || '')) : '内核已停止');

  /* 模式条 */
  const arm = (((S.settings || {}).kernel || {}).arm) || 'rule';
  const armOn = ARMS[arm] || ARMS.rule;
  setText($('#modeState'), md === 'direct' ? ('开启后：' + armOn[0]) : armOn[0]);
  setHTML($('#proxySwitchLabel'), md === 'direct' ? '<span class="bad">代理已关闭</span>' : '<span class="ok">代理已开启</span>');
  const sw = $('#proxySwitch');
  if (sw) sw.checked = md !== 'direct';
  setText($('#modeHint'), md === 'direct' ? (armOn[1] + ' 未开启也可先预选模式，再用开关接通。') : (armOn[1] + ' 开关关闭即回直连，预选保留。'));
  $$('#modeSeg button').forEach(b => setCls(b, 'on', b.dataset.arm === arm));

  /* KPI */
  setText($('#kExit'), md === 'direct' ? '直连' : (c.exitIp || '—'));
  setText($('#kExitSub'), md === 'direct' ? '代理已关闭，出口为本机网络' : ((c.country || '') + ' · ' + (c.node || '—') + (((s.policy || {}).selectMode === 'manual') ? ' · 手动选' : '')));
  setText($('#kLatency'), c.latencyMs ? c.latencyMs + ' ms' : '');
  setHTML($('#kKernel'), k.running ? '<span class="ok">运行中</span>' : '<span class="bad">已停止</span>');
  setText($('#kKernelSub'), 'pid ' + (k.pid || '—') + ' · ' + (k.version || '') + ' · 启动 ' + ago(Date.now() / 1000 - (k.uptime || 0)));
  const port = k.mixedPort || 7899;
  const lanTag = (k.allowLan && k.lanIps && k.lanIps.length) ? (' · 局域网 ' + k.lanIps[0] + ':' + port) : (k.allowLan ? ' · 局域网已开' : '');
  if (k.tun) {
    setHTML($('#kTun'), '<span class="ok">TUN 透明</span>');
    setText($('#kTunSub'), '整机流量透明接管' + lanTag);
  } else if (k.sysProxyActive) {
    setHTML($('#kTun'), '<span class="ok">系统代理</span>');
    setText($('#kTunSub'), '已接管 ' + (k.sysProxyServer || ('127.0.0.1:' + port)) + lanTag);
  } else {
    setHTML($('#kTun'), '<span class="mut">' + (md === 'direct' ? '未接管' : '仅本地口') + '</span>');
    setText($('#kTunSub'), (md === 'direct' ? '代理关闭（直连）' : '本地端口 127.0.0.1:' + port) + lanTag);
  }
  setHTML($('#kGuard'), g.ok === true ? '<span class="ok">正常</span>' : g.ok === false ? ('<span class="' + (g.locked ? 'bad' : 'warn') + '">' + (g.locked ? '熔断锁定' : '异常') + '</span>') : '<span class="mut">—</span>');
  setText($('#kGuardSub'), ago(g.at));

  /* 链路 */
  show($('#chainLive'), md !== 'direct');
  show($('#chainDirect'), md === 'direct');
  setText($('#hopTun'), k.tun ? '已开启' : '关闭');
  setText($('#hopRegion'), c.region || '—');
  setText($('#hopNode'), c.node || '—');
  setText($('#hopExit'), (c.exitIp || '—') + (c.country ? ' ' + c.country : ''));
  setText($('#chainStrategy'), '策略：' + (s.policy.smartSort !== false ? '智能（近1h均值+纯净度）' : (s.policy.strategy === 'fast' ? '延迟优先' : '稳定优先')));
  setHTML($('#chainFoot'), '选择器 PROXY 当前指向 <code>' + esc((s.plan && s.plan.selected) || '—') + '</code>　地区优先级 ' + esc(((s.plan && s.plan.order) || []).join(' › ') || '—'));

  /* 地区卡 & 手动选节点卡（互斥双选） */
  const isManual = s.policy.selectMode === 'manual';
  const curManualShell = s.policy.manualNode || '';
  const wantRegion = (s.policy.region || 'auto').toUpperCase();
  const planSel = (s.plan && s.plan.selected) || '';
  setCls($('#panelRegion'), 'active', !isManual);
  setCls($('#panelRegion'), 'inactive', isManual);
  setCls($('#panelManual'), 'active', isManual);
  setCls($('#panelManual'), 'inactive', !isManual);
  setHTML($('#regionModeBadge'), !isManual ? '生效中' : '未启用');
  setCls($('#regionModeBadge'), 'acc', !isManual);
  setCls($('#regionModeBadge'), 'mut', isManual);
  setHTML($('#manualModeBadge'), isManual ? '生效中' : '未启用');
  setCls($('#manualModeBadge'), 'acc', isManual);
  setCls($('#manualModeBadge'), 'mut', !isManual);

  const rs = S.regions || [];
  show($('#regionEmpty'), !rs.length);
  show($('#regionCards'), !!rs.length);
  reconcile($('#regionCards'), rs, r => r.iso, () => {
    const b = document.createElement('button');
    b.className = 'region';
    b.innerHTML = '<span class="k"><span class="zh"></span><span class="iso"></span></span><div class="v num"><span class="h"></span><em class="t"></em></div><div class="bar"><i></i></div><div class="s"></div>';
    b.onclick = () => act('region', { region: b.dataset.key }, '已切换为地区选择：' + b.dataset.key);
    return b;
  }, (el, r) => {
    setText(el.querySelector('.zh'), r.zh);
    setText(el.querySelector('.iso'), r.iso);
    setText(el.querySelector('.h'), r.healthy || 0);
    setText(el.querySelector('.t'), ' / ' + (r.total || 0) + ' 健康');
    setW(el.querySelector('.bar i'), r.total ? (r.healthy || 0) / r.total * 100 : 0);
    setText(el.querySelector('.s'), '合格 ' + (r.eligible || 0) + ' · 中位 ' + (r.medianLatency ? r.medianLatency + 'ms' : '—'));
    const activeReg = !isManual && (wantRegion === r.iso || (wantRegion === 'AUTO' && (planSel === r.iso || planSel === 'REGION-' + r.iso)));
    setCls(el, 'on', activeReg);
  });

  show($('#probeStrip'), !!(p.running || p.lastError));
  if (p.running || p.lastError) {
    setText($('#pProgress'), p.running ? ('探测中：' + (p.progress || '…')) : ('上次探测出错：' + p.lastError));
    setText($('#pProfiles'), '已画像 ' + (p.profiles ?? 0) + ' 个节点');
    const pm = (p.progress || '').match(/(\d+)\/(\d+)/);
    setW($('#pBar'), pm ? +pm[1] / +pm[2] * 100 : (p.running ? 12 : 100));
  }

  /* 手动选节点卡（含分批展开防超大节点池卡顿） */
  const allNodes = S.nodes || [];
  const mSel = $('#mRegion');
  if (mSel) {
    const prevVal = mSel.value;
    const optHtml = ['<option value="">全部地区</option>'].concat(rs.map(r => '<option value="' + esc(r.iso) + '">' + esc(r.zh) + ' (' + esc(r.iso) + ')</option>')).join('');
    if (mSel.__h !== optHtml) { mSel.__h = optHtml; mSel.innerHTML = optHtml; mSel.value = prevVal; }
  }
  const mfReg = (mSel && mSel.value) || '';
  const mfQ = (($('#mSearch') && $('#mSearch').value) || '').trim().toLowerCase();
  const mList = allNodes.filter(n => {
    if (n.pseudo && (s.policy && s.policy.filterPseudoNodes !== false)) return false;
    if (S.mFavOnly && !n.favorite) return false;
    if (mfReg && (n.region || '') !== mfReg) return false;
    if (mfQ && !(String(n.name || '').toLowerCase().includes(mfQ) || String(n.exitIp || '').toLowerCase().includes(mfQ) || String(n.regionZh || '').toLowerCase().includes(mfQ))) return false;
    return true;
  }).slice().sort((a, b) => {
    if (isManual && a.shell === curManualShell) return -1;
    if (isManual && b.shell === curManualShell) return 1;
    const fa = a.favorite ? 0 : 1, fb = b.favorite ? 0 : 1;
    if (fa !== fb) return fa - fb;
    const al = a.alive === false ? 1 : 0, bl = b.alive === false ? 1 : 0;
    if (al !== bl) return al - bl;
    const la = a.latencyMs || 99999, lb = b.latencyMs || 99999;
    if (la !== lb) return la - lb;
    return String(a.name || '').localeCompare(String(b.name || ''));
  });

  const shown = mList.slice(0, S.manualLimit);
  setText($('#manualCount'), '共 ' + mList.length + ' / ' + allNodes.length + ' 个节点');
  show($('#manualEmpty'), !mList.length);
  show($('#manualCards'), !!mList.length);
  reconcile($('#manualCards'), shown, n => n.shell, () => {
    const b = document.createElement('div');
    b.className = 'mnode'; b.setAttribute('role', 'button'); b.tabIndex = 0;
    b.innerHTML = '<div class="top"><button type="button" class="star-btn" title="收藏/取消置顶">☆</button><span class="tag acc reg"></span><span class="nm"></span><button type="button" class="lat lat-btn num" title="点击单独测试该节点延迟与纯净度"></button></div><div class="bot"><span class="pur"></span><span class="sp"></span><span class="use"></span></div>';
    b.onclick = e => {
      if (e.target.closest('.lat-btn') || e.target.closest('.star-btn')) return;
      const sh = b.dataset.key, nm = b.__nm || sh;
      act('select', { mode: 'manual', node: sh }, '已手动切换节点：' + nm);
    };
    b.onkeydown = e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); b.click(); } };
    b.querySelector('.star-btn').onclick = e => { e.stopPropagation(); toggleFavorite(b.dataset.key); };
    b.querySelector('.lat-btn').onclick = e => { e.stopPropagation(); probeSingleNode(b.dataset.key, b.__nm || b.dataset.key); };
    return b;
  }, (el, n) => {
    el.__nm = n.name;
    const picked = isManual && curManualShell === n.shell;
    setCls(el, 'on', picked);
    setCls(el, 'dead', n.alive === false);
    const stBtn = el.querySelector('.star-btn');
    setCls(stBtn, 'on', !!n.favorite);
    setText(stBtn, n.favorite ? '★' : '☆');
    setText(el.querySelector('.reg'), n.region || '?');
    const nmEl = el.querySelector('.nm');
    setText(nmEl, n.name); nmEl.title = n.name;
    const latEl = el.querySelector('.lat-btn');
    if (S.probing[n.shell]) { latEl.className = 'lat lat-btn testing'; setText(latEl, '测中…'); }
    else if (n.latencyMs) { latEl.className = 'lat lat-btn num ' + latTier(n.latencyMs); setText(latEl, n.latencyMs + ' ms'); }
    else if (n.alive === false) { latEl.className = 'lat lat-btn lat-slow'; setText(latEl, '超时'); }
    else { latEl.className = 'lat lat-btn mut'; setText(latEl, '未测'); }
    setHTML(el.querySelector('.pur'), n.purity && n.purity !== '未判定' && n.purity !== '未知' ? esc(n.purity) + (n.riskScore != null ? ' · ' + n.riskScore + '分' : '') : (n.sub ? esc(n.sub) : ''));
    setHTML(el.querySelector('.use'), picked ? '<span class="tag acc">使用中</span>' : '');
  });

  const moreBox = $('#manualMore');
  if (moreBox) {
    const rest = mList.length - shown.length;
    show(moreBox, rest > 0);
    if (rest > 0) setText($('#bManualMore'), '展开更多（还有 ' + rest + ' 个节点）');
  }
}

export function initStatus() {
  $$('#modeSeg button').forEach(b => {
    b.onclick = () => {
      const on = ((S.status || {}).kernel || {}).mode !== 'direct';
      act('arm', { arm: b.dataset.arm }, '已预选 ' + ARMS[b.dataset.arm][0] + (on ? '（开启中：立即热切换）' : '（打开开关后生效）'));
    };
  });
  $('#proxySwitch').onchange = e => act('proxy', { on: e.target.checked }, e.target.checked ? '代理已开启：按预选模式接通' : '代理已关闭：恢复直连');
  $('#bRegionAuto').onclick = () => act('region', { region: 'auto' }, '已切换为地区自动择优（选健康节点最多地区）');
  $('#bProbeDelay').onclick = () => act('probe', { scope: 'all' }, '已触发全部节点测试（延迟 + 纯净度），进度实时刷新');
  $('#mRegion').onchange = () => { S.manualLimit = 80; scheduleRender(); };
  $('#mSearch').oninput = () => { S.manualLimit = 80; scheduleRender(); };
  $('#bMFavOnly').onclick = () => { S.mFavOnly = !S.mFavOnly; S.manualLimit = 80; setCls($('#bMFavOnly'), 'on', S.mFavOnly); scheduleRender(); };
  const bm = $('#bManualMore');
  if (bm) bm.onclick = () => { S.manualLimit += 120; scheduleRender(); };

  $('#bCopyEnv').onclick = () => {
    const port = (((S.status || {}).kernel) || {}).mixedPort || 7899;
    const isWin = ((((S.status || {}).kernel) || {}).os || 'windows') === 'windows';
    const defKind = isWin ? 'ps' : 'sh';
    openModal('终端代理环境变量',
      '<p class="small mut" style="margin:0 0 10px">点击任意按钮即可复制，粘贴到终端后当前会话立即走 <code>127.0.0.1:' + port + '</code>：</p>' +
      '<div style="display:grid;gap:8px">' +
        '<div><div class="small mut" style="margin-bottom:3px">PowerShell</div><code style="display:block;padding:6px 8px;background:var(--layer);border-radius:4px;word-break:break-all;font-size:11.5px">' + esc(proxyEnvCmd('ps')) + '</code></div>' +
        '<div><div class="small mut" style="margin-bottom:3px">CMD</div><code style="display:block;padding:6px 8px;background:var(--layer);border-radius:4px;word-break:break-all;font-size:11.5px">' + esc(proxyEnvCmd('cmd')) + '</code></div>' +
        '<div><div class="small mut" style="margin-bottom:3px">Bash / Zsh (macOS / Linux / Git Bash)</div><code style="display:block;padding:6px 8px;background:var(--layer);border-radius:4px;word-break:break-all;font-size:11.5px">' + esc(proxyEnvCmd('sh')) + '</code></div>' +
      '</div>',
      [
        { label: '复制 PowerShell', primary: defKind === 'ps', fn: () => copyPlainText(proxyEnvCmd('ps'), '已复制 PowerShell 代理命令') },
        { label: '复制 CMD', fn: () => copyPlainText(proxyEnvCmd('cmd'), '已复制 CMD 代理命令') },
        { label: '复制 Bash/Zsh', primary: defKind === 'sh', fn: () => copyPlainText(proxyEnvCmd('sh'), '已复制 Bash/Zsh 代理命令') },
        { label: '关闭' },
      ]);
  };
}
