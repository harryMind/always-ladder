// API 传输层：优先 Wails 原生 Bind IPC，回退 HTTP fetch 与静态演示 fixtures

import { S, MODES, hooks, scheduleRender, toast, wailsBridge } from './core.js';

let DEMO = null;

export function getDemo() { return DEMO; }
export function initDemo() { DEMO = demoFixtures(); return DEMO; }

export function demoFixtures() {
  const now = Date.now() / 1000;
  const mk = (name, region, zh, ip, isp, lat, pur, risk, host, ok, fail, alive, elig, reason, inG, mult) => ({
    shell: 'N-' + Math.random().toString(16).slice(2, 10),
    name, sub: '示例订阅', type: 'ss', region, regionZh: zh, regionSource: 'exit',
    mult, eligible: elig, excludeReason: reason || '', inRegionGroup: inG, alive, latencyMs: lat, exitIp: ip, country: region,
    isp, hosting: host, proxyFlag: false, riskScore: risk, purity: pur, favorite: false, pseudo: false,
    okStreak: ok, failCount: fail, checkedAt: now - 90,
    speedMbps: alive ? Math.round(15 + ((lat * 7) % 160)) : null, speedAt: now - 600 - (lat % 400),
    speedError: alive ? '' : '节点离线',
    avg1h: alive ? lat + 8 : 10000, count1h: 12, timeouts1h: alive ? 0 : 12,
    history: {
      points: 12, ok: alive ? 0.96 : 0.4, avg: lat, min: Math.round(lat * 0.8), max: Math.round(lat * 1.5), last: alive ? lat : null,
      t: Array.from({ length: 12 }, (_, i) => now - (11 - i) * 300),
      ms: Array.from({ length: 12 }, (_, i) => (!alive && i % 3 === 0 ? null : Math.round(lat * (0.9 + ((i * 37) % 20) / 100)))),
    },
  });
  const nodes = [
    mk('🇺🇸 美国 07 · 家宽', 'US', '美国', '134.195.101.193', 'Psychz Networks', 168, '纯净', 92, false, 21, 0, true, true, '', true, 0.5),
    mk('🇺🇸 美国 03 · 机房', 'US', '美国', '23.94.18.77', 'ColoCrossing', 181, '机房', 40, true, 14, 0, true, true, '', true, 1),
    mk('🇯🇵 日本东京 02', 'JP', '日本', '103.201.130.22', 'Sakura Internet', 96, '纯净', 95, false, 26, 0, true, true, '', true, 0.5),
    mk('🇹🇼 台湾 02 · 家宽', 'TW', '台湾', '61.224.83.152', 'Chunghwa Telecom', 64, '纯净', 90, false, 18, 0, true, true, '', true, 0.5),
    mk('🇸🇬 新加坡 01', 'SG', '新加坡', '128.199.6.44', 'DigitalOcean', 142, '机房', 40, true, 11, 0, true, true, '', true, 0.5),
  ];
  nodes[0].favorite = true;
  nodes.forEach(n => { n.tzMismatch = false; n.relayMs = 46; n.cfTcpRtt = 12; n.ipTimezone = 'America/Los_Angeles'; });
  const regions = [
    { iso: 'US', zh: '美国', total: 2, eligible: 2, healthy: 2, medianLatency: 174, members: [nodes[0].shell, nodes[1].shell] },
    { iso: 'JP', zh: '日本', total: 1, eligible: 1, healthy: 1, medianLatency: 96, members: [nodes[2].shell] },
    { iso: 'TW', zh: '台湾', total: 1, eligible: 1, healthy: 1, medianLatency: 64, members: [nodes[3].shell] },
    { iso: 'SG', zh: '新加坡', total: 1, eligible: 1, healthy: 1, medianLatency: 142, members: [nodes[4].shell] },
  ];
  const status = {
    kernel: { running: true, pid: 43460, version: 'v1.19.34', uptime: 5230, lastError: '', tun: false, mode: 'rule', mixedPort: 7899, probePort: 7898, controller: '127.0.0.1:9791', sysProxy: true, sysProxyActive: true, sysProxyServer: '127.0.0.1:7899', allowLan: false, lanIps: ['192.168.1.10'] },
    policy: { strategy: 'stable', region: 'US', probeIntervalSec: 300, guardIntervalSec: 30, healthCheckIntervalSec: 60, autoFailover: true, selectMode: 'auto', manualNode: '', smartSort: true, purityWeight: 30, filterPseudoNodes: true, excludeRegex: '', maxMultiplier: 0, favorites: [nodes[0].shell] },
    plan: { selected: 'US', order: ['US', 'JP', 'TW', 'SG'], stats: {}, lastReplan: now - 120 },
    current: { region: 'REGION-US', regionZh: '美国', shell: nodes[0].shell, node: nodes[0].name, exitIp: '134.195.101.193', country: 'US', latencyMs: 168 },
    guard: { at: now - 12, ok: true, msg: '境外可达 · 国内直连正常', foreign: true, cn: true, foreignMs: 412, tripped: false, locked: false },
    probe: { running: false, progress: '5/5', lastCycle: now - 140, nextCycle: now + 160, lastError: '', profiles: 5 },
    subscriptions: [{
      id: 'demo1', name: '示例订阅', type: 'url', url: 'https://example.com/sub?token=••••••', enabled: true, count: 5,
      updatedAt: new Date((now - 3600) * 1000).toISOString(),
      info: { upload: 12884901888, download: 50194313216, total: 107374182400, expire: now + 86400 * 23, at: now - 3600 },
      usage: 0.59, daysLeft: 23,
    }],
    events: [],
  };
  const settings = {
    kernel: { mode: 'rule', arm: 'rule', tun: false, mixedPort: 7899, probePort: 7898, controller: '127.0.0.1:9791', dns: { enhancedMode: 'fake-ip', leakProtect: true, cnNameserver: ['https://dns.alidns.com/dns-query'], proxyNameserver: ['https://dns.cloudflare.com/dns-query'] } },
    policy: status.policy,
    scenarios: { ai: { enabled: false, mode: 'region', region: 'US', node: '' }, streaming: { enabled: false, mode: 'region', region: 'SG', node: '' }, dev: { enabled: false, mode: 'region', region: 'JP', node: '' } },
    ui: { closeToTray: true, autoStart: false, theme: 'system', hotkey: 'Ctrl+Alt+P', hotkeyEnabled: false },
    update: { owner: 'harryMind', repo: 'always-ladder', autoCheck: true, tokenSet: false, configured: true },
    subAuto: { enabled: true, intervalSec: 43200, lastAt: now - 7200, lastError: '' },
    geodata: { kernelVersion: 'v1.19.34', files: [{ name: 'geosite.dat', exists: true, size: 12500000, updatedAt: now - 86400 }, { name: 'geoip.dat', exists: true, size: 8400000, updatedAt: now - 86400 }, { name: 'Country.mmdb', exists: true, size: 6100000, updatedAt: now - 86400 }] },
    rules: {
      custom: [{ id: 'r1', rule: 'DOMAIN-SUFFIX,internal.corp,DIRECT', enabled: true, note: '内网直连' }],
      presets: { adBlock: false, cnDirect: true, lanDirect: true, aiProxy: true },
      providers: [],
      targets: ['DIRECT', 'PROXY', 'REJECT', 'AI', 'STREAMING', 'DEV'],
    },
  };
  const update = { state: 'idle', current: '0.4.0', message: '已是最新版本', installer: null, checkedAt: now - 90, progress: { done: 0, total: 0 }, config: settings.update };
  const logs = [{ at: now - 10, level: 'INFO', mod: 'app', msg: '演示模式已加载' }];
  const traffic = { ok: true, down: 1200000, up: 180000, downTotal: 12884901888, upTotal: 2147483648, connections: 4, memory: 86468992, peakDown: 4200000, peakUp: 520000, since: now - 5230, at: now };
  const conns = {
    ok: true, total: 3, list: [
      { id: 'c1', host: 'api.openai.com', dstIp: '104.18.33.45', dstPort: 443, network: 'tcp', process: 'chrome.exe', rule: 'DOMAIN-SUFFIX', rulePayload: 'openai.com', chains: ['PROXY', 'REGION-US'], upload: 9216, download: 131072 },
      { id: 'c2', host: 'www.baidu.com', dstIp: '110.242.68.66', dstPort: 443, network: 'tcp', process: 'chrome.exe', rule: 'GEOSITE', rulePayload: 'cn', chains: ['DIRECT'], upload: 2048, download: 65536 },
      { id: 'c3', host: 'github.com', dstIp: '140.82.112.4', dstPort: 443, network: 'tcp', process: 'git.exe', rule: 'MATCH', rulePayload: '', chains: ['PROXY', 'REGION-US'], upload: 4096, download: 262144 },
    ],
  };
  const speed = { running: false, shell: null, queue: [], done: 0, total: 0, error: '', at: now - 1800 };
  return { status, nodes, regions, settings, logs, update, traffic, conns, speed };
}

function demoApi(method, path, body) {
  const d = DEMO;
  return new Promise(res => setTimeout(() => {
    if (method === 'GET') {
      if (path === 'status') return res(JSON.parse(JSON.stringify(d.status)));
      if (path === 'nodes') return res(d.nodes);
      if (path === 'regions') return res(d.regions);
      if (path === 'settings') return res(d.settings);
      if (path === 'audit') return res({ via: 'proxy', mode: 'rule', exitIp: '134.195.101.193', country: 'United States', countryCode: 'US', regionName: 'California', city: 'Los Angeles', isp: 'Psychz Networks', org: 'Psychz Networks', as: 'AS40676 Psychz Networks', mobile: false, cfTcpRtt: 12, relayMs: 46, ipTimezone: 'America/Los_Angeles', ipOffset: -28800, deviceOffset: 28800, tzMismatch: true, hosting: false, proxyFlag: false, purity: '纯净', riskScore: 90, node: d.nodes[0].name, auditAt: Date.now() / 1000 - 60 });
      if (path.startsWith('logs')) return res(d.logs);
      if (path === 'update') return res(JSON.parse(JSON.stringify(d.update)));
      if (path === 'traffic') return res(JSON.parse(JSON.stringify(d.traffic)));
      if (path === 'connections') return res(JSON.parse(JSON.stringify(d.conns)));
      if (path === 'speed') return res(JSON.parse(JSON.stringify(d.speed)));
      if (path === 'rules') return res(JSON.parse(JSON.stringify(d.settings.rules)));
      if (path === 'rulestats') return res({ ok: true, rules: [] });
      if (path.startsWith('backup')) return res({ format: 'ladder-backup-v1', kernel: d.settings.kernel, policy: d.settings.policy });
      return res(null);
    }
    if (path === 'arm') { d.settings.kernel.arm = body.arm; return res({ arm: body.arm }); }
    if (path === 'proxy') { d.status.kernel.mode = body.on ? 'rule' : 'direct'; return res({ on: !!body.on }); }
    if (path === 'mode') { d.status.kernel.mode = body.mode; return res({ mode: body.mode }); }
    if (path === 'region') { d.status.policy.region = body.region; d.status.policy.selectMode = 'auto'; return res({}); }
    if (path === 'select') { d.status.policy.selectMode = body.mode; if (body.node) d.status.policy.manualNode = body.node; return res({}); }
    if (path === 'nodes/favorite') {
      const n = d.nodes.find(x => x.shell === body.shell);
      if (n) n.favorite = !n.favorite;
      return res({ shell: body.shell, favorite: !!(n && n.favorite) });
    }
    if (path === 'probe' && body && body.shell) {
      const nn = d.nodes.find(x => x.shell === body.shell);
      if (nn) { nn.latencyMs = Math.round(50 + Math.random() * 140); nn.alive = true; return res(nn); }
    }
    if (path === 'connections/close') {
      if (body.all) d.conns.list = [];
      else d.conns.list = d.conns.list.filter(c => c.id !== body.id);
      d.conns.total = d.conns.list.length;
      return res({ ok: true });
    }
    if (path === 'rules/quick') {
      const r = 'DOMAIN-SUFFIX,' + body.host + ',' + body.target;
      d.settings.rules.custom.push({ id: 'r' + Date.now(), rule: r, enabled: true });
      return res({ rule: r, rules: d.settings.rules });
    }
    if (path === 'rules/presets') { Object.assign(d.settings.rules.presets, body); return res(d.settings.rules); }
    if (path === 'scenarios') {
      Object.keys(body).forEach(k => { d.settings.scenarios[k] = Object.assign({}, d.settings.scenarios[k], body[k]); });
      return res(d.settings.scenarios);
    }
    if (path === 'settings') {
      if (body.policy) Object.assign(d.status.policy, body.policy);
      if (body.ui) Object.assign(d.settings.ui, body.ui);
      return res(d.settings.policy);
    }
    res({ ok: true });
  }, 80));
}

const SLOW_API = /^(subscription|probe|capture\/probe|update\/(check|download|install)|proxy|arm|mode|kernel|audit|rep|geodata\/update|ports)/;

export async function api(method, path, body, timeoutMs) {
  if (S.demo) return demoApi(method, path, body || {});
  const wb = wailsBridge();
  if (wb && typeof wb.Invoke === 'function') {
    const ms = timeoutMs || (SLOW_API.test(path) ? 90000 : 10000);
    let timer;
    const p = wb.Invoke(method, path, body || {});
    const j = await Promise.race([
      p,
      new Promise((_, rej) => { timer = setTimeout(() => rej(new Error('Wails IPC 请求超时（已超过 ' + Math.round(ms / 1000) + ' 秒）')), ms); }),
    ]).finally(() => clearTimeout(timer));
    if (!j || !j.ok) throw new Error((j && j.error) || '接口返回失败');
    return j.data;
  }
  const ms = timeoutMs || (SLOW_API.test(path) ? 90000 : 6000);
  const ctl = new AbortController();
  const timer = setTimeout(() => ctl.abort(), ms);
  try {
    const r = await fetch('/api/' + path, {
      method,
      headers: { 'Content-Type': 'application/json' },
      body: body ? JSON.stringify(body) : undefined,
      signal: ctl.signal,
    });
    const j = await r.json();
    if (!j.ok) throw new Error(j.error || '接口返回失败');
    return j.data;
  } catch (e) {
    if (e && e.name === 'AbortError') throw new Error('请求超时（已超过 ' + Math.round(ms / 1000) + ' 秒）');
    throw e;
  } finally {
    clearTimeout(timer);
  }
}

export async function act(path, body, msg, delay) {
  try {
    await api('POST', path, body);
    if (msg) toast(msg);
    if (delay) setTimeout(() => hooks.tick(true), delay);
    else hooks.tick(true);
  } catch (e) {
    toast('操作失败：' + e.message, 'bad');
  }
}

export async function toggleFavorite(shell) {
  if (!shell) return;
  try {
    const r = await api('POST', 'nodes/favorite', { shell });
    const node = (S.nodes || []).find(x => x.shell === shell);
    if (node) node.favorite = !!r.favorite;
    toast(r.favorite ? '已收藏并置顶该节点' : '已取消收藏');
    scheduleRender();
  } catch (e) {
    toast('收藏操作失败：' + e.message, 'bad');
  }
}

export async function probeSingleNode(shell, name) {
  if (!shell || S.probing[shell]) return;
  S.probing[shell] = true;
  scheduleRender();
  try {
    const r = await api('POST', 'probe', { shell }, 45000);
    if (r && S.nodes) {
      const idx = S.nodes.findIndex(x => x.shell === shell);
      if (idx >= 0) {
        const cur = S.nodes[idx];
        cur.alive = r.alive; cur.latencyMs = r.latencyMs; cur.purity = r.purity; cur.riskScore = r.riskScore;
        if (r.avg1h !== undefined) cur.avg1h = r.avg1h;
        if (r.count1h !== undefined) cur.count1h = r.count1h;
        if (r.timeouts1h !== undefined) cur.timeouts1h = r.timeouts1h;
        for (const k of ['exitIp', 'country', 'isp', 'region', 'regionZh', 'regionSource', 'checkedAt']) {
          if (r[k]) cur[k] = r[k];
        }
        if (r.hosting != null) cur.hosting = r.hosting;
        if (r.proxyFlag != null) cur.proxyFlag = r.proxyFlag;
      }
    }
    const label = name || shell;
    if (r && r.alive && r.latencyMs) {
      const purTxt = r.purity && r.purity !== '未知' ? ' · ' + r.purity + (r.riskScore != null ? ' ' + r.riskScore + '分' : '') : '';
      toast(label + '：' + r.latencyMs + ' ms' + purTxt);
    } else {
      toast(label + '：延迟超时', 'warn');
    }
    hooks.tick(true);
  } catch (e) {
    toast((name || shell) + ' 测试失败：' + e.message, 'bad');
  } finally {
    delete S.probing[shell];
    scheduleRender();
  }
}
