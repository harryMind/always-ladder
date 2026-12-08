// 核心共享状态、常量、增量 DOM 工具、弹窗与主题控制

export const $ = s => document.querySelector(s);
export const $$ = s => Array.from(document.querySelectorAll(s));
export const esc = s => String(s ?? '').replace(/[&<>"]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
export const ts = t => (t ? new Date(t * 1000).toLocaleTimeString('zh-CN', { hour12: false }) : '—');
export const ago = t => {
  if (!t) return '—';
  const s = Math.max(0, Math.round(Date.now() / 1000 - t));
  return s < 60 ? s + 's 前' : s < 3600 ? Math.round(s / 60) + 'm 前' : Math.round(s / 3600) + 'h 前';
};
export function fmtB(n) {
  n = n || 0;
  if (n < 1024) return n + ' B';
  if (n < 1048576) return (n / 1024).toFixed(1) + ' KB';
  if (n < 1073741824) return (n / 1048576).toFixed(2) + ' MB';
  return (n / 1073741824).toFixed(2) + ' GB';
}
export function fmtRate(b) { return fmtB(b || 0) + '/s'; }

export const TITLES = {
  status: '运行状态', nodes: '节点矩阵', capture: '模型连通',
  conns: '连接与规则命中', subs: '订阅管理', settings: '设置', logs: '日志',
};
export const MODES = {
  rule: ['规则分流', '开启：国内直连，境外自动走代理。日常用这个。'],
  global: ['全局代理', '开启：所有流量（包括国内网站）都走代理节点。'],
  direct: ['直连', '已关闭：所有流量不经过节点直接出网。需要境外网络的程序会连不上。'],
};
export const ARMS = {
  rule: ['规则分流', '国内直连、境外走代理，日常推荐。'],
  global: ['全局代理', '所有流量（含国内）都走代理节点。'],
  tun: ['TUN 透明', '整机流量透明接管，不认系统代理的程序也走节点；开启时需管理员授权。'],
};
export const THEME_LABELS = { system: '主题：系统', light: '主题：浅色', dark: '主题：深色' };

export function latTier(ms) { return ms < 100 ? 'lat-fast' : ms < 200 ? 'lat-good' : ms < 400 ? 'lat-mid' : 'lat-slow'; }
export function latTierName(ms) { return ms < 100 ? '快 <100ms' : ms < 200 ? '良 100–199ms' : ms < 400 ? '中 200–399ms' : '慢 ≥400ms'; }
export function purityTag(p) {
  const m = { '纯净': '', '代理标记': 'warn', '机房': 'bad' };
  return '<span class="tag ' + (m[p] ?? 'mut') + '">' + esc(p || '未判定') + '</span>';
}

/* ── 全局共享状态 ── */
export const S = {
  tab: 'status', live: false, demo: false, status: null, nodes: [], regions: [], settings: null,
  logs: [], logLevel: '', fRegion: '', fSub: '', q: '', sort: { k: 'region', d: 1 },
  capture: null, capF: '', cap: {}, probing: {},
  inFlight: false, lastOk: 0, failStreak: 0, raf: 0, booted: false, forcedState: '',
  audit: null, traffic: null, wsTraffic: false, conns: null, rulestats: null, speed: null, update: null,
  ruleOpen: {}, mFavOnly: false, theme: 'system',
  // 大节点池分批渲染上限，避免 1000+ 节点一次性塞入 DOM 导致掉帧
  nodeLimit: 150, manualLimit: 80,
};

/* ── 跨模块调度钩子（由 main.js 注入，避免循环依赖） ── */
export const hooks = {
  render: () => {},
  tick: async () => {},
  switchTab: () => {},
};

export function scheduleRender() {
  if (S.raf) return;
  if (document.visibilityState !== 'visible') { hooks.render(); return; }
  S.raf = requestAnimationFrame(() => { S.raf = 0; hooks.render(); });
}

/* ── 增量 DOM 工具：值不变就不写 ── */
export function setText(el, v) { if (!el) return; v = String(v ?? ''); if (el.__v !== v) { el.__v = v; el.textContent = v; } }
export function setHTML(el, v) { if (!el) return; v = String(v ?? ''); if (el.__h !== v) { el.__h = v; el.innerHTML = v; } }
export function setCls(el, cls, on) { if (el) el.classList.toggle(cls, !!on); }
export function setW(el, pct) { if (!el) return; pct = Math.round(pct) + '%'; if (el.__w !== pct) { el.__w = pct; el.style.width = pct; } }
export function show(el, on) { if (el) el.hidden = !on; }

export function reconcile(container, items, keyFn, create, update) {
  const map = new Map();
  for (const ch of Array.from(container.children)) map.set(ch.dataset.key, ch);
  let prev = null;
  const seen = new Set();
  for (const it of items) {
    const k = String(keyFn(it));
    seen.add(k);
    let el = map.get(k);
    if (!el) { el = create(it); el.dataset.key = k; container.appendChild(el); }
    update(el, it);
    const want = prev ? prev.nextSibling : container.firstChild;
    if (el !== want) container.insertBefore(el, want);
    prev = el;
  }
  for (const [k, el] of map) if (!seen.has(k)) el.remove();
}

/* ── Toast / Modal ── */
export function toast(msg, kind) {
  const t = document.createElement('div');
  t.className = 'toast' + (kind ? ' ' + kind : '');
  t.textContent = msg;
  $('#toasts').appendChild(t);
  setTimeout(() => { t.style.opacity = '0'; t.style.transition = 'opacity .3s'; setTimeout(() => t.remove(), 320); }, 3200);
}

export function openModal(title, bodyHTML, actions) {
  setText($('#modalTitle'), title);
  setHTML($('#modalBody'), bodyHTML);
  const acts = $('#modalActs');
  acts.innerHTML = '';
  (actions || [{ label: '关闭' }]).forEach(a => {
    const b = document.createElement('button');
    b.className = 'btn' + (a.primary ? ' primary' : '') + (a.danger ? ' danger' : '');
    b.textContent = a.label;
    b.onclick = () => { closeModal(); if (a.fn) a.fn(); };
    acts.appendChild(b);
  });
  setCls($('#scrim'), 'on', true);
  setCls($('#modal'), 'on', true);
}

export function closeModal() {
  setCls($('#scrim'), 'on', false);
  setCls($('#modal'), 'on', false);
}

/* ── Wails 原生能力工具 ── */
export function wailsBridge() {
  return window.go && window.go.bridge && window.go.bridge.WailsBridge;
}

export function copyPlainText(txt, msg) {
  const done = () => toast(msg || '已复制到剪贴板');
  const wb = wailsBridge();
  if (wb && typeof wb.CopyText === 'function') {
    wb.CopyText(txt).then(done, () => {
      if (navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(txt).then(done);
    });
    return;
  }
  const fb = () => {
    const ta = document.createElement('textarea');
    ta.value = txt; ta.style.position = 'fixed'; ta.style.opacity = '0';
    document.body.appendChild(ta); ta.select();
    try { document.execCommand('copy'); done(); } catch (e) { toast('复制失败', 'bad'); }
    ta.remove();
  };
  if (navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(txt).then(done, fb);
  else fb();
}

export function applyTheme(t) {
  const v = (t === 'light' || t === 'dark') ? t : 'system';
  S.theme = v;
  if (v === 'system') document.documentElement.removeAttribute('data-theme');
  else document.documentElement.setAttribute('data-theme', v);
  setText($('#bTheme'), THEME_LABELS[v]);
  const wb = wailsBridge();
  if (wb && typeof wb.SetWindowTheme === 'function') {
    try { wb.SetWindowTheme(v); } catch (e) {}
  }
}

export function proxyEnvCmd(kind) {
  const port = (((S.status || {}).kernel) || {}).mixedPort || 7899;
  const u = 'http://127.0.0.1:' + port;
  if (kind === 'ps') return '$env:HTTP_PROXY="' + u + '"; $env:HTTPS_PROXY="' + u + '"; $env:ALL_PROXY="socks5://127.0.0.1:' + port + '"';
  if (kind === 'cmd') return 'set HTTP_PROXY=' + u + ' && set HTTPS_PROXY=' + u + ' && set ALL_PROXY=socks5://127.0.0.1:' + port;
  return 'export http_proxy=' + u + ' https_proxy=' + u + ' all_proxy=socks5://127.0.0.1:' + port;
}
