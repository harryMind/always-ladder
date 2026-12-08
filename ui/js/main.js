// 应用入口：编排各模块初始化、页面切换、Wails 事件订阅、增量渲染与按需轮询

import {
  $, $$, TITLES, ARMS, THEME_LABELS, S, hooks,
  setText, setCls, show, scheduleRender, toast, openModal, closeModal,
  wailsBridge, copyPlainText, applyTheme,
} from './core.js';
import { api, act, initDemo, getDemo } from './api.js';
import { initStatus, renderStatus, renderTraffic } from './status.js';
import { initNodes, renderNodes, renderSpeed } from './nodes.js';
import { initAudit, renderAudit } from './audit.js';
import { initConns, renderConns, renderScenarios, renderRulePresets, renderRuleProviders, renderRules } from './conns.js';
import { initSubs, renderSubs } from './subs.js';
import { initSettings, renderSettings } from './settings.js';
import { initCaptureAndLogs, renderCapture, renderUpdate, loadLogs } from './capture.js';

const ALL_TABS = ['status', 'nodes', 'capture', 'conns', 'subs', 'settings', 'logs'];

function renderConn() {
  const c = $('#conn');
  if (S.demo) { c.className = 'conn'; setText($('#connText'), '演示模式'); return; }
  if (!S.lastOk) { c.className = 'conn'; setText($('#connText'), '连接中'); return; }
  const age = Math.round((Date.now() - S.lastOk) / 1000);
  if (S.failStreak >= 3) { c.className = 'conn down'; setText($('#connText'), '连接中断 · 缓存 ' + age + 's 前'); }
  else if (age > 12) { c.className = 'conn stale'; setText($('#connText'), '更新于 ' + age + 's 前'); }
  else { c.className = 'conn'; setText($('#connText'), '实时 · ' + age + 's 前'); }
}

function render() {
  if (!S.status) return;
  if (S.settings && S.settings.ui && S.settings.ui.theme && S.theme !== S.settings.ui.theme) {
    applyTheme(S.settings.ui.theme);
  }
  renderStatus();
  if (S.tab === 'status') { renderTraffic(); renderAudit(); }
  if (S.tab === 'nodes') { renderNodes(); renderSpeed(); }
  if (S.tab === 'conns') { renderConns(); renderScenarios(); renderRulePresets(); renderRuleProviders(); renderRules(); }
  if (S.tab === 'subs') renderSubs();
  if (S.tab === 'settings') renderSettings();
}

function enterDemoOrError(e) {
  const forceLive = new URLSearchParams(location.search).get('live') === '1';
  if (forceLive) {
    show($('#st-loading'), false);
    show($('#st-error'), true);
    setText($('#errMsg'), '无法连接本地控制面（' + e.message + '），请尝试重启 ladder。');
    return;
  }
  S.demo = true;
  initDemo();
  show($('#demoBadge'), true);
  show($('#demoCtl'), true);
  setTimeout(() => tick(true), 0);
}

async function tick(force) {
  if (S.inFlight) return;
  if (!force && document.visibilityState !== 'visible') return;
  S.inFlight = true;
  try {
    const jobs = [api('GET', 'status')];
    const needNodes = S.tab === 'nodes' || S.tab === 'status' || S.tab === 'conns';
    if (needNodes) { jobs.push(api('GET', 'nodes')); jobs.push(api('GET', 'regions')); }
    const needSettings = S.tab === 'settings' || S.tab === 'subs' || S.tab === 'conns' || !S.settings;
    if (needSettings) jobs.push(api('GET', 'settings'));
    if (S.tab === 'status' && !S.audit) api('GET', 'audit').then(a => { S.audit = a; renderAudit(); }).catch(() => {});
    if (S.tab === 'capture') api('GET', 'capture').then(c => { S.capture = c; renderCapture(); }).catch(() => {});
    api('GET', 'update').then(u => { S.update = u; renderUpdate(); }).catch(() => {});

    const out = await Promise.all(jobs);
    S.status = out[0];
    if (needNodes) { S.nodes = out[1] || []; S.regions = out[2] || []; }
    if (needSettings) S.settings = out[needNodes ? 3 : 1];
    S.lastOk = Date.now(); S.failStreak = 0;
    if (!S.booted) {
      S.booted = true;
      show($('#st-loading'), false);
      show($('#st-error'), false);
      ALL_TABS.forEach(t => show($('#page-' + t), t === S.tab));
    }
    scheduleRender();
  } catch (e) {
    S.failStreak++;
    if (!S.booted && S.failStreak >= 1) enterDemoOrError(e);
    else if (S.booted && S.failStreak === 3) toast('与服务连接中断，正在显示缓存数据', 'warn');
  } finally {
    S.inFlight = false;
    renderConn();
  }
}

function switchTab(tab) {
  S.tab = tab;
  $$('.side a').forEach(a => setCls(a, 'on', a.dataset.tab === tab));
  setText($('#pageTitle'), TITLES[tab]);
  ALL_TABS.forEach(t => show($('#page-' + t), S.booted && t === tab && !S.forcedState));
  if (S.booted && !S.forcedState) { show($('#st-loading'), false); show($('#st-error'), false); }
  if (tab === 'logs' && !S.logs.length) loadLogs();
  if (tab === 'settings' && !S.settings) api('GET', 'settings').then(s => { S.settings = s; scheduleRender(); }).catch(() => {});
  if (tab === 'conns' && !S.settings) api('GET', 'settings').then(s => { S.settings = s; renderRules(); }).catch(() => {});
  tick(true);
}

function forceState(name) {
  S.forcedState = name === 'data' ? '' : name;
  const DEMO = getDemo();
  if (name === 'empty') {
    if (S.demo && DEMO && !DEMO.__subs) { DEMO.__subs = DEMO.status.subscriptions; DEMO.status.subscriptions = []; }
    switchTab('subs');
    show($('#page-subs'), true); show($('#st-loading'), false); show($('#st-error'), false);
    scheduleRender(); return;
  }
  if (S.demo && DEMO && DEMO.__subs) { DEMO.status.subscriptions = DEMO.__subs; DEMO.__subs = null; }
  ALL_TABS.forEach(t => show($('#page-' + t), name === 'data' && t === S.tab));
  show($('#st-loading'), name === 'loading');
  show($('#st-error'), name === 'error');
  if (name === 'data') scheduleRender();
}

async function pollFast() {
  if (!S.booted || document.visibilityState !== 'visible') return;
  try {
    if (S.tab === 'status' && !S.wsTraffic) { S.traffic = await api('GET', 'traffic'); renderTraffic(); }
    else if (S.tab === 'conns') {
      S.conns = await api('GET', 'connections');
      try { S.rulestats = await api('GET', 'rulestats'); } catch (e) {}
      renderConns(); renderRules();
    }
    if (S.tab === 'nodes') { S.speed = await api('GET', 'speed'); renderSpeed(); }
  } catch (e) {}
}

/* ── 注册跨模块回调并初始化所有功能模块 ── */
hooks.render = render;
hooks.tick = tick;
hooks.switchTab = switchTab;

initStatus();
initNodes();
initAudit();
initConns();
initSubs();
initSettings();
initCaptureAndLogs();

/* ── 全局导航、快捷键、剪贴板、外链、主题与状态栏 ── */
$('#scrim').onclick = closeModal;
$('#bRetry').onclick = () => { show($('#st-error'), false); show($('#st-loading'), true); S.failStreak = 0; tick(true); };
$('#bRefresh').onclick = () => tick(true);
$('#bTheme').onclick = () => {
  const order = ['system', 'light', 'dark'];
  const next = order[(order.indexOf(S.theme || 'system') + 1) % order.length];
  applyTheme(next);
  act('settings', { ui: { theme: next } }, '已切换为' + THEME_LABELS[next]);
};
$$('.side a').forEach(a => {
  a.onclick = () => switchTab(a.dataset.tab);
  a.onkeydown = e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); switchTab(a.dataset.tab); } };
});
$$('[data-goto]').forEach(b => { b.onclick = () => switchTab(b.dataset.goto); });
$$('[data-go]').forEach(b => { b.onclick = () => forceState(b.dataset.go); });

document.addEventListener('keydown', e => {
  if (e.key === 'Escape') closeModal();
  if (/^(INPUT|SELECT|TEXTAREA)$/.test(document.activeElement.tagName)) return;
  if (e.key >= '1' && e.key <= '7') switchTab(ALL_TABS[+e.key - 1]);
  if (e.key === 'r' || e.key === 'R') tick(true);
});
document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'visible') tick(true); });
document.addEventListener('click', e => {
  const b = e.target.closest('[data-copyip]'); if (!b) return;
  const ip = b.dataset.copyip, orig = b.dataset.orig || b.textContent; b.dataset.orig = orig;
  copyPlainText(ip, '已复制 ' + ip);
  setText(b, '已复制 ✓');
  setTimeout(() => setText(b, orig), 1500);
});

$('#bAbout').onclick = () => openModal('关于 ladder',
  '<p class="explain">ladder 桌面端 v' + (((S.update || {}).current) || '0.4.0') + ' · 纯 Go + Wails v2 原生 IPC + mihomo 内核<br>模块化 ES Modules 前端，零构建；实时流量经 WebSocket + Wails Events 推送。</p>',
  [{ label: '检查更新', fn: () => act('update/check', {}, '正在检查更新…', 1500) }, { label: '关闭', primary: true }]);
$('#bCdnping').onclick = () => {
  const wb = wailsBridge();
  if (wb && typeof wb.OpenExternal === 'function') wb.OpenExternal('https://cdnping.org/ip');
  else window.open('https://cdnping.org/ip', '_blank');
};

/* ── Wails 原生事件推流（替代高频轮询） ── */
if (window.runtime && typeof window.runtime.EventsOn === 'function') {
  window.runtime.EventsOn('ladder:traffic', data => {
    if (!data) return;
    S.wsTraffic = true; S.traffic = data;
    if (S.tab === 'status') renderTraffic();
  });
  window.runtime.EventsOn('ladder:changed', () => { tick(true); });
}
if (wailsBridge()) setText($('#sbVer'), 'ladder · Wails 原生');

setInterval(renderConn, 1000);
setInterval(pollFast, 1000);
setInterval(() => {
  const s = S.status;
  if (s) {
    setText($('#sbKernel'), '内核 ' + (s.kernel && s.kernel.running ? '运行中' : '停止'));
    setText($('#sbMode'), (s.kernel || {}).mode === 'direct' ? ('模式 关·预选' + ((ARMS[((S.settings || {}).kernel || {}).arm] || ARMS.rule)[0])) : ('模式 ' + (ARMS[((S.settings || {}).kernel || {}).arm] || ARMS.rule)[0]));
    setText($('#sbExit'), '出口 ' + (((s.kernel || {}).mode === 'direct') ? '本机网络' : ((s.current && s.current.exitIp) || '—')));
  }
  setText($('#sbClock'), new Date().toLocaleTimeString('zh-CN', { hour12: false }));
}, 1000);

/* ── 启动 ── */
show($('#st-loading'), true);
if (new URLSearchParams(location.search).get('demo') === '1') {
  S.demo = true; initDemo();
  show($('#demoBadge'), true); show($('#demoCtl'), true);
}
(function () {
  const q = new URLSearchParams(location.search), t = q.get('tab');
  if (!t) return;
  const go = () => {
    try { switchTab(t); } catch (e) { return; }
    if (q.get('openrules') === '1') setTimeout(() => { const h = document.querySelector('#ruleList .rule-head'); if (h) h.click(); }, 700);
  };
  if (S.booted) go(); else setTimeout(go, 1500);
})();

tick(true);
setInterval(() => tick(false), 5000);
