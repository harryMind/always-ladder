// 出口纯净度体检：评分与扣分拆解、IP 属地/网络属性、WebRTC / 时区 / 中转 / DNS / 双出口检测

import { $, esc, ago, S, hooks, setText, setHTML } from './core.js';
import { api } from './api.js';

const AUDIT = { running: false, last: null };

function sevTag(s) {
  return s === 'bad' ? '<span class="tag bad">严重</span>' : s === 'warn' ? '<span class="tag warn">警告</span>' : s === 'ok' ? '<span class="tag">通过</span>' : '<span class="tag mut">未测</span>';
}
function curProf() {
  const c = S.status && S.status.current;
  return (S.nodes || []).find(n => c && ((c.shell && n.shell === c.shell) || (c.node && n.name === c.node))) || {};
}
function intCmp(a, b) { return parseInt(a, 10) !== parseInt(b, 10); }

async function browserMeta() {
  const ts = []; let j = null;
  for (let i = 0; i < 3; i++) {
    const t0 = performance.now();
    const r = await fetch('https://speed.cloudflare.com/meta', { cache: 'no-store' });
    const ms = performance.now() - t0;
    if (!r.ok) throw new Error('meta HTTP ' + r.status);
    j = await r.json(); ts.push(ms);
  }
  ts.sort((a, b) => a - b);
  return { j, rtt: Math.round(ts[1]) };
}

function webrtcIPs(timeoutMs) {
  return new Promise(res => {
    const ips = new Set(); let pc;
    try { pc = new RTCPeerConnection({ iceServers: [{ urls: 'stun:stun.l.google.com:19302' }, { urls: 'stun:stun.cloudflare.com:3478' }] }); } catch (e) { res(null); return; }
    let settled = false;
    const done = () => { if (settled) return; settled = true; try { pc.close(); } catch (e) {} res([...ips]); };
    const t = setTimeout(done, timeoutMs);
    pc.onicecandidate = e => {
      if (!e.candidate) { clearTimeout(t); done(); return; }
      const c = e.candidate.candidate || '';
      if (/typ srflx/.test(c)) {
        const ip = c.split(/\s+/)[4];
        if (ip && !/^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|127\.|169\.254\.|0\.)/.test(ip)) ips.add(ip);
      }
    };
    try { pc.createDataChannel('audit'); pc.createOffer().then(o => pc.setLocalDescription(o)).catch(() => { clearTimeout(t); done(); }); }
    catch (e) { clearTimeout(t); done(); }
  });
}

async function browserDnsLeak() {
  const id = String(Math.floor(1e9 + Math.random() * 9e9));
  try { await fetch('https://' + id + '.bash.ws', { cache: 'no-store', mode: 'no-cors' }); } catch (e) {}
  try {
    const r = await fetch('https://bash.ws/dnsleak/test/' + id, { cache: 'no-store' });
    if (!r.ok) return null;
    const j = await r.json();
    return Array.isArray(j) ? j : null;
  } catch (e) { return null; }
}

function nodeViewHtml(srv, httpIp) {
  const na = srv.nodeAudit;
  if (!(na && na.exitIp && na.exitIp !== httpIp)) return '';
  const nr = [
    ['机房 / 数据中心 IP', na.hosting === true ? 'warn' : na.hosting === false ? 'ok' : 'mut', na.hosting === true ? '机房/云服务网络' : '非机房'],
    ['代理 / VPN 标记', na.proxyFlag === true ? 'warn' : na.proxyFlag === false ? 'ok' : 'mut', na.proxyFlag === true ? '情报库标记代理/VPN' : '未标记'],
    ['IP 时区 ↔ 系统时区', na.tzMismatch === true ? 'warn' : na.tzMismatch === false ? 'ok' : 'mut', 'IP：' + esc(na.ipTimezone || '—') + (na.tzMismatch ? ' —— 错位' : ' —— 一致')],
    ['外部情报 proxycheck', (srv.nodeRep || {}).proxy === true ? 'warn' : (srv.nodeRep || {}).proxy === false ? 'ok' : 'mut', (srv.nodeRep || {}).proxy ? ('proxy=yes · ' + esc((srv.nodeRep || {}).type || 'proxy') + ' · risk ' + ((srv.nodeRep || {}).risk != null ? (srv.nodeRep || {}).risk : '—')) : '未标记/未测'],
  ];
  return '<div class="small" style="grid-column:1/-1;margin-top:10px;border-top:1px dashed var(--line);padding-top:8px;"><b>节点出口视角 · ' + esc(na.exitIp) + '</b><button class="btn sm" style="margin-left:8px" data-copyip="' + esc(na.exitIp) + '" title="复制后粘贴到 cdnping.org/ip 的查询框">复制 IP 去 cdnping 查</button>（当前页出口为 ' + esc(httpIp || '未知') + '，两视角分开报告）<dl class="kv" style="margin:6px 0 0;grid-template-columns:150px 1fr;">' + nr.map(r => '<dt>' + r[0] + '</dt><dd>' + sevTag(r[1]) + ' <span class="small">' + r[2] + '</span></dd>').join('') + '</dl></div>';
}

function computeAuditSummary(srv, prof, rep) {
  const src = rep || {}, ext = srv.extRep || {};
  const md = ((S.status || {}).kernel || {}).mode || 'rule';
  const ip = src.exitIp || srv.exitIp || (md === 'direct' ? null : prof.exitIp) || null;
  const hosting = src.hosting != null ? src.hosting : (srv.hosting != null ? srv.hosting : (md === 'direct' ? null : prof.hosting));
  const proxyFlag = src.proxyFlag != null ? src.proxyFlag : (srv.proxyFlag != null ? srv.proxyFlag : (md === 'direct' ? null : prof.proxyFlag));
  const tzMis = src.tzMismatch != null ? src.tzMismatch : (srv.tzMismatch != null ? srv.tzMismatch : (md === 'direct' ? null : prof.tzMismatch));
  const relay = src.relayMs != null ? src.relayMs : (srv.relayMs != null ? srv.relayMs : (md === 'direct' ? null : prof.relayMs));
  const webrtcLeak = src.webrtcLeak != null ? src.webrtcLeak : null;
  const country = src.country || srv.country || (md === 'direct' ? null : prof.country) || '';
  const countryCode = src.countryCode || srv.countryCode || (md === 'direct' ? null : prof.countryCode) || '';
  const regionName = src.regionName || srv.regionName || (md === 'direct' ? null : prof.regionName) || '';
  const city = src.city || srv.city || (md === 'direct' ? null : prof.city) || '';
  const isp = src.isp || srv.isp || (md === 'direct' ? null : prof.isp) || '';
  const org = src.org || srv.org || (md === 'direct' ? null : prof.org) || '';
  const asn = src.as || srv.as || (md === 'direct' ? null : prof.as) || '';
  const mobile = src.mobile != null ? src.mobile : (srv.mobile != null ? srv.mobile : (md === 'direct' ? null : prof.mobile));
  const ipTz = src.ipTimezone || srv.ipTimezone || (md === 'direct' ? null : prof.ipTimezone || prof.timezone) || '';
  const cfColo = src.cfColo || srv.cfColo || (md === 'direct' ? null : prof.cfColo) || '';

  let score = 100;
  const items = [];
  const add = (label, delta, status, detail) => { score += delta; items.push({ label, delta, status, detail }); };
  if (hosting === true) add('机房 / 数据中心 IP', -60, 'warn', '属托管/云服务网络，非家庭宽带');
  else if (hosting === false) add('机房 / 数据中心 IP', 0, 'ok', mobile ? '移动蜂窝网络' : '非机房（家宽/普通网络）');
  else add('机房 / 数据中心 IP', 0, 'mut', '未判定');

  if (proxyFlag === true) add('代理 / VPN 标记', -30, 'warn', '情报库标记为代理/VPN 出口' + (ext.proxy ? '（' + esc(ext.type || 'VPN') + '）' : ''));
  else if (ext.proxy === true) add('代理 / VPN 标记', -30, 'warn', 'proxycheck 标记为 ' + esc(ext.type || 'VPN/代理'));
  else if (proxyFlag === false || ext.proxy === false) add('代理 / VPN 标记', 0, 'ok', '未命中公开代理/VPN 标记');
  else add('代理 / VPN 标记', 0, 'mut', '未判定');

  if (ext.type === 'TOR') add('TOR 出口节点', -40, 'bad', '命中 TOR 匿名出口');
  if (ext.risk != null) {
    if (ext.risk > 66) add('外部风险情报 (proxycheck)', -20, 'bad', '风险值 ' + ext.risk + '/100（高危 >66）');
    else if (ext.risk >= 34) add('外部风险情报 (proxycheck)', -10, 'warn', '风险值 ' + ext.risk + '/100（偏高 34–66）');
    else add('外部风险情报 (proxycheck)', 0, 'ok', '风险值 ' + ext.risk + '/100（低风险）');
  }
  if (tzMis === true) add('IP 时区 ↔ 系统时区', -10, 'warn', 'IP 时区 ' + (ipTz || '未知') + ' 与本机时区不一致');
  else if (tzMis === false) add('IP 时区 ↔ 系统时区', 0, 'ok', '时区一致（' + (ipTz || '—') + '）');
  else add('IP 时区 ↔ 系统时区', 0, 'mut', '未判定');

  if (relay != null) {
    if (relay > 120) add('中转延迟特征', -10, 'warn', '中转段 ' + relay + ' ms（>120ms）');
    else add('中转延迟特征', 0, 'ok', '中转段 ' + relay + ' ms（正常）');
  } else add('中转延迟特征', 0, 'mut', '未测');

  if (webrtcLeak === true) add('WebRTC 泄露风险', -30, 'bad', 'STUN 暴露了与 HTTP 出口不一致的地址');
  else if (webrtcLeak === false) add('WebRTC 泄露风险', 0, 'ok', '无 WebRTC 公网泄露');

  const rawDeduct = 100 - score;
  const finalScore = ip ? Math.max(10, score) : null;
  const locParts = [country, regionName && regionName !== country ? regionName : '', city && city !== regionName ? city : ''].filter(Boolean);
  const locStr = (locParts.join(' · ') || '—') + (countryCode ? ' (' + countryCode + ')' : '');
  const netTags = [];
  if (hosting === true) netTags.push('<span class="tag warn">机房 / 数据中心</span>');
  else if (mobile === true) netTags.push('<span class="tag">移动网络</span>');
  else if (hosting === false) netTags.push('<span class="tag">家宽 / 非机房</span>');
  if (proxyFlag === true || ext.proxy === true) netTags.push('<span class="tag warn">代理 / VPN</span>');
  if (ext.type === 'TOR') netTags.push('<span class="tag bad">TOR</span>');
  if (!netTags.length) netTags.push('<span class="tag mut">未判定</span>');
  return { score: finalScore, rawDeduct, items, ip, locStr, isp, org, asn, ipTz, tzMis, cfColo, netTags, md, nodeName: srv.node || prof.name || '' };
}

function renderAuditOverview(srv, prof, rep) {
  const el = $('#auditOverview'); if (!el) return;
  const a = computeAuditSummary(srv, prof, rep);
  let grade = '未测', gradeCls = 'mut', barColor = 'var(--ink-3)', numColor = 'var(--ink-2)';
  if (a.score != null) {
    if (a.score >= 85) { grade = '纯净优秀'; gradeCls = ''; barColor = 'var(--ok)'; numColor = 'var(--ok)'; }
    else if (a.score >= 60) { grade = '良好可用'; gradeCls = 'acc'; barColor = 'var(--accent)'; numColor = 'var(--accent-ink)'; }
    else if (a.score >= 35) { grade = '存在风险'; gradeCls = 'warn'; barColor = 'var(--warn)'; numColor = 'var(--warn-ink)'; }
    else { grade = '高危出口'; gradeCls = 'bad'; barColor = 'var(--bad)'; numColor = 'var(--bad)'; }
  }
  const viewTxt = a.md === 'direct' ? '当前视角：本机直连出口' : ('当前视角：代理出口' + (a.nodeName ? ' · ' + a.nodeName : ''));
  const deductTxt = a.score == null ? '点击右上角「运行体检」获取完整评分' : (a.rawDeduct > 0 ? ('满分 100 · 共扣 ' + a.rawDeduct + ' 分' + (100 - a.rawDeduct < 10 ? '（保底 10 分）' : '')) : '满分 100 · 无扣分项');
  const ispTxt = a.isp ? (a.org && a.org !== a.isp ? (a.isp + ' / ' + a.org) : a.isp) : (a.org || '—');
  const devTz = (Intl.DateTimeFormat().resolvedOptions().timeZone) || '本机';
  const tzTxt = (a.ipTz || '—') + ' ↔ ' + devTz + (a.tzMis === true ? '（错位）' : a.tzMis === false ? '（一致）' : '');
  const deductHtml = a.items.map(it => {
    const cls = it.delta < 0 ? (it.status === 'bad' ? 'bad' : 'hit') : '';
    const pCls = it.delta < 0 ? (it.status === 'bad' ? 'neg' : 'warn') : (it.status === 'ok' ? 'zero' : 'mut');
    const pTxt = it.delta < 0 ? String(it.delta) : (it.status === 'ok' ? '0 分' : '未测');
    return '<div class="deduct-item ' + cls + '"><span class="deduct-pts num ' + pCls + '">' + pTxt + '</span><div class="deduct-txt"><b>' + esc(it.label) + '</b><span>' + it.detail + '</span></div></div>';
  }).join('');
  setHTML(el,
    '<div class="audit-top">' +
      '<div class="audit-score-card">' +
        '<div style="display:flex;align-items:center;justify-content:space-between;gap:8px"><span class="small mut">出口纯净度评分</span><span class="tag ' + gradeCls + '">' + grade + '</span></div>' +
        '<div class="audit-score-num"><b class="num" style="color:' + numColor + '">' + (a.score != null ? a.score : '—') + '</b><span>/ 100</span></div>' +
        '<div class="score-bar"><i style="width:' + (a.score != null ? a.score : 0) + '%;background:' + barColor + '"></i></div>' +
        '<div class="small mut">' + esc(deductTxt) + '</div>' +
        '<div class="small mut" style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="' + esc(viewTxt) + '">' + esc(viewTxt) + '</div>' +
      '</div>' +
      '<div class="audit-geo-card"><div class="geo-grid">' +
        '<div class="geo-item"><span class="gk">出口 IP</span><span class="gv mono">' + (a.ip ? esc(a.ip) + ' <button class="btn sm" style="height:20px;padding:0 6px;font-size:11px;margin-left:4px" data-copyip="' + esc(a.ip) + '">复制</button>' : '—') + '</span></div>' +
        '<div class="geo-item"><span class="gk">IP 属地（国家 / 省州 / 城市）</span><span class="gv">' + esc(a.locStr) + '</span></div>' +
        '<div class="geo-item"><span class="gk">运营商 / 组织 (ISP / Org)</span><span class="gv">' + esc(ispTxt) + '</span></div>' +
        '<div class="geo-item"><span class="gk">自治系统 (ASN)</span><span class="gv mono">' + esc(a.asn || '—') + '</span></div>' +
        '<div class="geo-item"><span class="gk">网络属性</span><span class="gv">' + a.netTags.join(' ') + '</span></div>' +
        '<div class="geo-item"><span class="gk">IP 时区 ↔ 本机时区</span><span class="gv">' + esc(tzTxt) + '</span></div>' +
        (a.cfColo ? '<div class="geo-item"><span class="gk">Cloudflare 边缘节点</span><span class="gv mono">' + esc(a.cfColo) + '</span></div>' : '') +
      '</div></div>' +
    '</div>' +
    '<div class="deduct-box"><div class="deduct-head"><span>扣分明细</span><span class="small mut">' + esc(deductTxt) + '</span></div><div class="deduct-list">' + deductHtml + '</div></div>');
}

export function renderAudit() {
  const box = $('#auditRows'); if (!box) return;
  const srv = S.audit || {}, prof = curProf();
  renderAuditOverview(srv, prof, AUDIT.last ? AUDIT.last.rep : null);
  let rows;
  if (AUDIT.last) rows = AUDIT.last.rows;
  else {
    const hosting = srv.hosting != null ? srv.hosting : prof.hosting;
    const proxy = srv.proxyFlag != null ? srv.proxyFlag : prof.proxyFlag;
    const tz = srv.tzMismatch != null ? srv.tzMismatch : prof.tzMismatch;
    const relay = srv.relayMs != null ? srv.relayMs : prof.relayMs;
    rows = [
      ['WebRTC 泄露', 'mut', '点「运行体检」由本页 STUN 实测'],
      ['机房 / 数据中心 IP', hosting === true ? 'warn' : hosting === false ? 'ok' : 'mut', hosting === true ? '服务端画像：机房/云服务网络' : hosting === false ? '服务端画像：非机房' : '未判定'],
      ['代理 / VPN 标记', proxy === true ? 'warn' : proxy === false ? 'ok' : 'mut', proxy === true ? '服务端画像：情报库标记代理/VPN' : proxy === false ? '服务端画像：未标记' : '未判定'],
      ['IP 时区 ↔ 系统时区', tz === true ? 'warn' : tz === false ? 'ok' : 'mut', tz === true ? '服务端画像：异地出口特征' : tz === false ? '服务端画像：一致' : '未判定'],
      ['中转延迟特征', relay == null ? 'mut' : relay > 120 ? 'warn' : 'ok', relay == null ? '点「运行体检」实测浏览器往返' : ('服务端实测：本机↔出口隧道段约 ' + relay + ' ms' + (relay > 120 ? ' —— 中转较远' : ''))],
    ];
    const ds = srv.dnsServer || {}; const dl = ds.resolvers; const cc = ds.exitCountry;
    const dm = (dl && cc) ? dl.some(r => (r.country || '').toUpperCase() !== cc.toUpperCase()) : null;
    const dcfg = srv.dnsConfig || {};
    rows.push(['DNS 解析器国家 ↔ IP 国家', dm === true ? 'warn' : dm === false ? 'ok' : (dcfg.fallbackCn ? (cc && cc !== 'CN' ? 'warn' : 'ok') : 'mut'), dl ? ('解析器：' + esc([...new Set(dl.map(r => r.country_name || r.country || '?'))].join(', ')) + ' · 出口国家：' + esc(cc || '—')) : (dcfg.fallbackCn ? (cc && cc !== 'CN' ? '内核 DNS 配置：境外 fallback 经国内 DoH —— 配置级潜在泄漏' : '内核 DNS 配置：境外 fallback 经国内 DoH；当前大陆出口属正常') : '点「运行体检」浏览器实测')]);
    const de = srv.dualExit || {};
    rows.push(['大陆分流：双出口', de.verdict == null ? 'mut' : de.verdict === 'leak' ? 'warn' : 'ok', de.cnIp && de.foreignIp ? ('大陆出口 ' + de.cnIp + ' · 境外出口 ' + de.foreignIp + (de.verdict === 'split-design' ? ' —— 规则分流设计' : de.verdict === 'single' ? ' —— 单一出口' : '')) : '未测']);
  }
  setHTML(box, rows.map(r => '<dt>' + r[0] + '</dt><dd>' + sevTag(r[1]) + ' <span class="small">' + r[2] + '</span></dd>').join('') + (AUDIT.last && AUDIT.last.nodeHtml || nodeViewHtml(srv, srv.exitIp || '')));
  setText($('#auditWhen'), AUDIT.last ? ('上次体检 ' + ago(AUDIT.last.rep.at)) : (srv.auditAt ? '服务端画像 ' + ago(srv.auditAt) : ''));
}

export async function runAudit() {
  if (AUDIT.running) return;
  AUDIT.running = true; $('#bAudit').disabled = true; setText($('#bAudit'), '体检中…');
  const rep = { at: Date.now() / 1000 }, rows = [];
  let meta = null, rtt = null, rtc = null, geo = null;
  try { const m = await browserMeta(); meta = m.j; rtt = m.rtt; } catch (e) { rep.metaError = String(e.message || e); }
  try { rtc = await webrtcIPs(6000); } catch (e) { rtc = null; }
  try { const r = await fetch('http://ip-api.com/json/?fields=status,country,countryCode,regionName,city,isp,org,as,proxy,hosting,mobile,query,timezone,offset', { cache: 'no-store' }); if (r.ok) geo = await r.json(); } catch (e) {}
  let dns = null; try { dns = await browserDnsLeak(); } catch (e) {}
  const srv = S.audit || {}, prof = curProf();
  const httpIp = (meta && meta.clientIp) || (geo && geo.query) || srv.exitIp || prof.exitIp || null;
  rep.exitIp = httpIp; rep.browserRtt = rtt; rep.cfTcpRtt = meta ? meta.clientTcpRtt : null;
  rep.dnsResolvers = dns; rep.dnsExitCC = (geo && geo.countryCode) || null;
  rep.country = (geo && geo.country) || (meta && meta.country) || srv.country || prof.country || null;
  rep.countryCode = (geo && geo.countryCode) || (meta && meta.country) || srv.countryCode || prof.countryCode || null;
  rep.regionName = (geo && geo.regionName) || (meta && meta.region) || srv.regionName || prof.regionName || null;
  rep.city = (geo && geo.city) || (meta && meta.city) || srv.city || prof.city || null;
  rep.isp = (geo && geo.isp) || (meta && meta.asOrganization) || srv.isp || prof.isp || null;
  rep.org = (geo && geo.org) || srv.org || prof.org || null;
  rep.as = (geo && geo.as) || (meta && meta.asn ? 'AS' + meta.asn + (meta.asOrganization ? ' ' + meta.asOrganization : '') : null) || srv.as || prof.as || null;
  rep.mobile = (geo && geo.status === 'success') ? geo.mobile : (srv.mobile != null ? srv.mobile : prof.mobile);
  rep.cfColo = (meta && meta.colo) || srv.cfColo || prof.cfColo || null;

  rep.webrtcIPs = rtc;
  if (rtc === null) { rows.push(['WebRTC 泄露', 'mut', '浏览器不支持 WebRTC 或 STUN 被禁，未测']); rep.webrtcLeak = null; }
  else if (!rtc.length) { rows.push(['WebRTC 泄露', 'ok', '未收集到公网 STUN 候选，无泄露面']); rep.webrtcLeak = false; }
  else if (httpIp && rtc.every(ip => ip === httpIp)) { rows.push(['WebRTC 泄露', 'ok', 'STUN 公网地址与 HTTP 出口一致：' + rtc.join(', ')]); rep.webrtcLeak = false; }
  else { rows.push(['WebRTC 泄露', 'bad', 'STUN 看到 ' + rtc.join(', ') + '，HTTP 出口为 ' + (httpIp || '未知')]); rep.webrtcLeak = true; }

  const ext0 = srv.extRep || {};
  const hosting0 = (geo && geo.status === 'success') ? geo.hosting : (srv.hosting != null ? srv.hosting : prof.hosting);
  const hosting = hosting0 === true || ext0.type === 'DCH' ? true : hosting0;
  rep.hosting = hosting;
  const asn = (geo && geo.as) || srv.as || prof.as || '';
  rows.push(['机房 / 数据中心 IP', hosting === true ? 'warn' : hosting === false ? 'ok' : 'mut', hosting === true ? ('出口属托管/云服务网络' + (asn ? '（' + esc(asn) + '）' : '')) : hosting === false ? '非机房网络（家宽/移动）' : '情报缺失，未判定']);

  const proxy0 = (geo && geo.status === 'success') ? geo.proxy : (srv.proxyFlag != null ? srv.proxyFlag : prof.proxyFlag);
  const proxy = proxy0 === true || ext0.proxy === true ? true : proxy0;
  rep.proxyFlag = proxy;
  rows.push(['代理 / VPN 标记', proxy === true ? 'warn' : proxy === false ? 'ok' : 'mut', (proxy === true ? '公开情报库标记该 IP 为代理/VPN 出口' : proxy === false ? '情报库未标记为代理/VPN' : '情报缺失，未判定') + (ext0.proxy ? ' · proxycheck: ' + esc(ext0.type || 'proxy') + ' · risk ' + ext0.risk : '')]);

  const devOff = -new Date().getTimezoneOffset() * 60;
  const devTz = (Intl.DateTimeFormat().resolvedOptions().timeZone) || '本机';
  const ipOff = (geo && geo.offset != null) ? geo.offset : (srv.ipOffset != null ? srv.ipOffset : prof.offset);
  const ipTz = (geo && geo.timezone) || (meta && meta.timezone) || srv.ipTimezone || prof.ipTimezone || '—';
  const tzMis = ipOff != null ? intCmp(ipOff, devOff) : null;
  rep.tzMismatch = tzMis; rep.ipTimezone = ipTz; rep.deviceOffset = devOff; rep.ipOffset = ipOff;
  rows.push(['IP 时区 ↔ 系统时区', tzMis === true ? 'warn' : tzMis === false ? 'ok' : 'mut', 'IP：' + esc(ipTz) + ' · 设备：' + esc(devTz) + (tzMis === true ? ' —— 异地出口特征' : tzMis === false ? ' —— 一致' : '')]);

  const tcp = meta ? meta.clientTcpRtt : (srv.cfTcpRtt != null ? srv.cfTcpRtt : prof.cfTcpRtt);
  const cfRelay = (rtt != null && tcp != null) ? Math.max(0, rtt - tcp) : null;
  const relay = cfRelay != null ? cfRelay : (srv.relayMs != null ? srv.relayMs : prof.relayMs);
  rep.relayMs = relay; rep.relayVia = cfRelay != null ? 'cf-meta' : (srv.relayVia || prof.relayVia || 'tcp-node');
  rows.push(['中转延迟特征', relay == null ? 'mut' : relay > 120 ? 'warn' : 'ok', relay == null ? '未测' : cfRelay != null ? ('浏览器往返 ' + rtt + ' ms · 出口 TCP ' + tcp + ' ms · 差 ' + relay + ' ms') : ('本机↔节点服务器 TCP 握手 ' + relay + ' ms')]);

  const dnsList = dns || ((srv.dnsServer || {}).resolvers) || null;
  const exitCC = rep.dnsExitCC || ((srv.dnsServer || {}).exitCountry) || prof.countryCode || null;
  const dnsMis = (dnsList && exitCC) ? dnsList.some(r => (r.country || '').toUpperCase() !== exitCC.toUpperCase()) : null;
  rep.dnsMismatch = dnsMis;
  const dnsTxt = dnsList ? [...new Set(dnsList.map(r => r.country_name || r.country || '?'))].join(', ') : null;
  const dcfg = srv.dnsConfig || {};
  const dnsSev = dnsMis === true ? 'warn' : dnsMis === false ? 'ok' : (dcfg.fallbackCn ? (exitCC && exitCC !== 'CN' ? 'warn' : 'ok') : 'mut');
  rows.push(['DNS 解析器国家 ↔ IP 国家', dnsSev, dnsList ? ('解析器：' + esc(dnsTxt || '—') + ' · 出口国家：' + esc(exitCC || '—')) : (dcfg.fallbackCn ? '内核 DNS 配置：境外 fallback 经国内 DoH' : 'bash.ws 不可达，未测')]);

  const de = srv.dualExit || {};
  rows.push(['大陆分流：双出口', de.verdict == null ? 'mut' : de.verdict === 'leak' ? 'warn' : 'ok', de.cnIp && de.foreignIp ? ('大陆出口 ' + de.cnIp + ' · 境外出口 ' + de.foreignIp) : '未测']);

  AUDIT.last = { rows, rep, nodeHtml: nodeViewHtml(srv, httpIp) };
  renderAudit();
  try { await api('POST', 'audit-report', rep); S.audit = null; hooks.tick(true); } catch (e) {}
  AUDIT.running = false; $('#bAudit').disabled = false; setText($('#bAudit'), '运行体检');
}

export function initAudit() {
  $('#bAudit').onclick = runAudit;
}
