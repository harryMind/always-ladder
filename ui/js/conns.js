// 连接与规则页：活跃连接（一键加规则/断连接）、分场景多出口、内置规则集、rule-providers 与自定义规则统计

import {
  $, esc, ago, fmtB, S,
  setText, setHTML, setCls, show, reconcile, toast, openModal,
} from './core.js';
import { api, act } from './api.js';

/* ── 活跃连接 ── */
export function renderConns() {
  const d = S.conns, body = $('#connBody');
  if (!d || !body) return;
  const list = d.list || [];
  setText($('#connCount'), (d.total || 0) + ' 条连接' + (list.length < (d.total || 0) ? '（显示前 ' + list.length + '）' : ''));
  show($('#connEmpty'), !list.length);
  const wrap = body.closest('.table-wrap');
  if (wrap) wrap.style.display = list.length ? '' : 'none';
  reconcile(body, list, x => x.id || (x.host + x.dstPort), () => {
    const tr = document.createElement('tr');
    tr.innerHTML = '<td class="c-host"></td><td class="opt c-proc"></td><td class="n c-port"></td>' +
      '<td class="c-rule"></td><td class="c-chain"></td><td class="n c-dl"></td><td class="n c-ul"></td>' +
      '<td class="n c-act"><span class="conn-acts">' +
        '<button type="button" class="btn xs" data-qrule="DIRECT" title="加入直连规则并断开重连">直连</button>' +
        '<button type="button" class="btn xs" data-qrule="PROXY" title="加入代理规则并断开重连">代理</button>' +
        '<button type="button" class="btn xs danger" data-qrule="REJECT" title="拦截此域名并断开">拦截</button>' +
        '<button type="button" class="btn xs" data-closeconn="1" title="断开此连接">×</button>' +
      '</span></td>';
    tr.onclick = e => {
      const qr = e.target.closest('[data-qrule]');
      if (qr && tr.__conn) {
        const c = tr.__conn, tgt = qr.dataset.qrule;
        api('POST', 'rules/quick', { host: c.host, target: tgt, closeConnId: c.id || '' })
          .then(r => { toast('已添加规则：' + r.rule); return Promise.all([api('GET', 'settings'), api('GET', 'connections')]); })
          .then(([s, cn]) => { S.settings = s; S.conns = cn; renderConns(); renderRules(); })
          .catch(err => toast('添加失败：' + err.message, 'bad'));
        return;
      }
      const cl = e.target.closest('[data-closeconn]');
      if (cl && tr.__conn && tr.__conn.id) {
        api('POST', 'connections/close', { id: tr.__conn.id })
          .then(() => { toast('已断开连接'); return api('GET', 'connections'); })
          .then(cn => { S.conns = cn; renderConns(); })
          .catch(err => toast('断开失败：' + err.message, 'bad'));
      }
    };
    return tr;
  }, (el, x) => {
    el.__conn = x;
    setHTML(el.querySelector('.c-host'), '<span title="' + esc(x.dstIp || '') + '">' + esc(x.host || '—') + '</span>');
    const p = x.process ? String(x.process).split(/[\\/]/).pop() : '';
    setText(el.querySelector('.c-proc'), p || '—');
    el.querySelector('.c-proc').title = x.process || '';
    setText(el.querySelector('.c-port'), x.dstPort ?? '—');
    setHTML(el.querySelector('.c-rule'), x.rule ? '<span class="rule-hit">' + esc(x.rule) + '</span>' + (x.rulePayload ? '<span class="sub2">' + esc(x.rulePayload) + '</span>' : '') : '<span class="mut">未匹配</span>');
    setHTML(el.querySelector('.c-chain'), (x.chains || []).length ? (x.chains || []).map(c => '<span class="tag">' + esc(c) + '</span>').join(' ') : '<span class="mut">—</span>');
    setText(el.querySelector('.c-dl'), fmtB(x.download));
    setText(el.querySelector('.c-ul'), fmtB(x.upload));
  });
}

/* ── 分场景多出口（AI / 流媒体 / 开发下载） ── */
const SC_META = [
  { key: 'ai', title: 'AI 模型（AI）', desc: 'OpenAI / Claude / Gemini / Perplexity / xAI' },
  { key: 'streaming', title: '流媒体（STREAMING）', desc: 'Netflix / Disney+ / YouTube / Spotify / TikTok' },
  { key: 'dev', title: '开发与下载（DEV）', desc: 'GitHub / Docker / npm / PyPI / Go' },
];

export function renderScenarios() {
  const box = $('#scenarioGrid'); if (!box) return;
  const sc = ((S.settings || {}).scenarios) || {};
  const rs = S.regions || [];
  const ns = (S.nodes || []).filter(n => !n.pseudo);
  const sig = JSON.stringify(sc) + '|' + rs.map(r => r.iso).join(',') + '|' + ns.length;
  if (box.__sig === sig) return;
  box.__sig = sig;
  box.innerHTML = SC_META.map(m => {
    const cur = sc[m.key] || { enabled: false, mode: 'region', region: 'US', node: '' };
    const mode = cur.mode === 'manual' ? 'manual' : 'region';
    const regOpts = rs.map(r => '<option value="' + esc(r.iso) + '"' + (cur.region === r.iso ? ' selected' : '') + '>' + esc(r.zh) + ' (' + esc(r.iso) + ')</option>').join('') || '<option value="US">美国 (US)</option><option value="JP">日本 (JP)</option><option value="SG">新加坡 (SG)</option>';
    const nodeOpts = '<option value="">选择节点…</option>' + ns.slice(0, 120).map(n => '<option value="' + esc(n.shell) + '"' + (cur.node === n.shell ? ' selected' : '') + '>' + esc(n.name) + '</option>').join('');
    return '<div class="sc-card" data-sckey="' + m.key + '">' +
      '<div class="sc-hd"><b>' + esc(m.title) + '</b><span class="sp"></span>' +
        '<span class="switch' + (cur.enabled ? ' on' : '') + '" data-sctoggle="' + m.key + '" role="switch" tabindex="0"><span class="tr"></span><span class="st">' + (cur.enabled ? '开' : '关') + '</span></span></div>' +
      '<div class="small mut">' + esc(m.desc) + '</div>' +
      '<div style="display:flex;gap:6px;align-items:center">' +
        '<select class="field" data-scmode="' + m.key + '" style="width:92px"><option value="region"' + (mode === 'region' ? ' selected' : '') + '>按地区</option><option value="manual"' + (mode === 'manual' ? ' selected' : '') + '>指定节点</option></select>' +
        (mode === 'region'
          ? '<select class="field grow" data-screg="' + m.key + '">' + regOpts + '</select>'
          : '<select class="field grow" data-scnode="' + m.key + '">' + nodeOpts + '</select>') +
      '</div></div>';
  }).join('');
}

/* ── 内置规则集开关 & 自定义 rule-providers ── */
const PRESET_META = [
  { key: 'adBlock', title: '去广告与追踪拦截', desc: 'GEOSITE,category-ads-all → REJECT' },
  { key: 'cnDirect', title: '国内网站与 IP 直连', desc: 'GEOSITE,cn + GEOIP,CN → DIRECT' },
  { key: 'lanDirect', title: '局域网与内网直连', desc: 'GEOSITE/GEOIP private → DIRECT' },
  { key: 'aiProxy', title: 'AI 服务强制代理', desc: 'OpenAI/Claude/Gemini（未开 AI 场景时）' },
];

export function renderRulePresets() {
  const box = $('#presetGrid'); if (!box) return;
  const pr = (((S.settings || {}).rules) || {}).presets || {};
  const sig = JSON.stringify(pr);
  if (box.__sig === sig) return;
  box.__sig = sig;
  box.innerHTML = PRESET_META.map(m => {
    const on = m.key === 'adBlock' ? !!pr.adBlock : (pr[m.key] !== false);
    return '<div class="preset-item"><div><div style="font-weight:600;font-size:12.5px">' + esc(m.title) + '</div><div class="small mut">' + esc(m.desc) + '</div></div>' +
      '<span class="switch' + (on ? ' on' : '') + '" data-preset="' + m.key + '" role="switch" tabindex="0"><span class="tr"></span><span class="st">' + (on ? '开' : '关') + '</span></span></div>';
  }).join('');
}

export function renderRuleProviders() {
  const box = $('#rpList'); if (!box) return;
  const list = ((((S.settings || {}).rules) || {}).providers) || [];
  if (!list.length) {
    setHTML(box, '<div class="small mut" style="padding:4px 0">暂无外部 rule-provider（可粘贴 Clash YAML 规则集链接导入）</div>');
    return;
  }
  setHTML(box, list.map(p => '<div class="setrow"><span class="tag acc">' + esc(p.target || 'PROXY') + '</span><b style="font-size:12.5px">' + esc(p.name) + '</b><span class="tag mut">' + esc(p.behavior || 'domain') + '</span><span class="small mut url grow" title="' + esc(p.url) + '">' + esc(p.url) + '</span>' +
    '<button class="btn sm" data-rptoggle="' + esc(p.id) + '">' + (p.enabled !== false ? '停用' : '启用') + '</button>' +
    '<button class="btn sm danger" data-rpdel="' + esc(p.id) + '">删除</button></div>').join(''));
}

/* ── 自定义分流规则与流量明细 ── */
function ruleStatsOf(id) {
  const rs = (S.rulestats || {}).rules || [];
  return rs.find(r => r.id === id) || null;
}

function ruleDetailHTML(st) {
  if (!st || !(st.hits || st.up || st.down)) {
    return '<div class="small mut" style="padding:4px 0 8px">这条规则还没有命中过任何连接。代理开启后，匹配该规则的流量会累计到这里。</div>';
  }
  const hosts = st.hosts || [];
  let h = '<div class="rule-kv">' +
    '<div><span class="small mut">累计命中</span><b>' + st.hits + ' 次</b></div>' +
    '<div><span class="small mut">累计下行</span><b>' + fmtB(st.down) + '</b></div>' +
    '<div><span class="small mut">累计上行</span><b>' + fmtB(st.up) + '</b></div>' +
    '<div><span class="small mut">访问目标</span><b>' + hosts.length + ' 个</b></div>' +
  '</div>';
  if (st.lastAt) h += '<div class="small mut" style="padding:2px 0 6px">最近命中 ' + ago(st.lastAt) + '</div>';
  if (!hosts.length) return h + '<div class="small mut">没有记录到访问目标（该规则的载荷无法反查域名）。</div>';
  h += '<div class="table-wrap"><table class="conn-tbl" aria-label="规则访问明细">' +
    '<thead><tr><th>访问目标</th><th style="text-align:right">次数</th><th style="text-align:right">下行</th><th style="text-align:right">上行</th><th style="text-align:right">最近</th></tr></thead><tbody>';
  for (const x of hosts) {
    h += '<tr><td class="c-host">' + esc(x.host) + '</td><td class="n">' + x.n + '</td><td class="n">' + fmtB(x.down) + '</td><td class="n">' + fmtB(x.up) + '</td><td class="n">' + ago(x.at) + '</td></tr>';
  }
  return h + '</tbody></table></div>';
}

export function renderRules() {
  const d = ((S.settings || {}).rules) || {}, list = d.custom || [];
  setText($('#ruleCount'), list.length ? ('已启用 ' + list.filter(x => x.enabled !== false).length + ' / ' + list.length + ' 条') : '暂无自定义规则');
  const box = $('#ruleList');
  if (!box) return;
  if (!list.length) {
    setHTML(box, '<div class="small mut" style="padding:6px 0">还没有自定义规则。上面填一条再点「添加」。</div>');
    return;
  }
  reconcile(box, list, x => x.id, () => {
    const wrap = document.createElement('div');
    wrap.className = 'rule-item';
    wrap.innerHTML =
      '<div class="setrow rule-head" role="button" tabindex="0" aria-expanded="false">' +
        '<span class="caret" aria-hidden="true">▸</span>' +
        '<span class="rule-hit grow"></span>' +
        '<span class="small mut rs"></span>' +
        '<button class="btn sm tg"></button><button class="btn sm danger dl">删除</button>' +
      '</div><div class="rule-detail" hidden></div>';
    const head = wrap.querySelector('.rule-head');
    const toggle = () => { const id = wrap.dataset.key; S.ruleOpen[id] = !S.ruleOpen[id]; renderRules(); };
    head.onclick = e => { if (e.target.closest('button')) return; toggle(); };
    head.onkeydown = e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); toggle(); } };
    wrap.querySelector('.tg').onclick = e => { e.stopPropagation(); act('rules', { action: 'toggle', id: wrap.dataset.key, enabled: wrap.__on !== true }, '规则状态已更新', 600); };
    wrap.querySelector('.dl').onclick = e => { e.stopPropagation(); act('rules', { action: 'delete', id: wrap.dataset.key }, '规则已删除', 600); };
    return wrap;
  }, (el, x) => {
    el.__on = x.enabled !== false;
    setText(el.querySelector('.rule-hit'), x.rule);
    setText(el.querySelector('.tg'), el.__on ? '停用' : '启用');
    setCls(el, 'dim', !el.__on);
    const open = !!S.ruleOpen[x.id];
    const head = el.querySelector('.rule-head');
    head.setAttribute('aria-expanded', open ? 'true' : 'false');
    setText(el.querySelector('.caret'), open ? '▾' : '▸');
    const st = ruleStatsOf(x.id);
    const sum = (st && (st.hits || st.up || st.down))
      ? ('命中 ' + st.hits + ' 次 · ↓' + fmtB(st.down) + ' ↑' + fmtB(st.up) + (st.live ? ' · ' + st.live + ' 条活跃' : ''))
      : '暂无命中';
    setText(el.querySelector('.rs'), sum);
    const det = el.querySelector('.rule-detail');
    show(det, open);
    if (open) setHTML(det, ruleDetailHTML(st));
  });
}

export function initConns() {
  $('#bConnRefresh').onclick = () => api('GET', 'connections')
    .then(d => { S.conns = d; renderConns(); })
    .then(() => api('GET', 'rulestats'))
    .then(s => { S.rulestats = s; renderRules(); })
    .catch(e => toast('刷新失败：' + e.message, 'bad'));

  $('#bConnCloseAll').onclick = () => openModal('断开全部连接',
    '<p class="mut" style="font-size:13px">确定断开内核当前全部活跃连接？新请求将按最新规则与节点重新建立连接。</p>',
    [{ label: '取消' }, {
      label: '断开全部', danger: true, fn: () => api('POST', 'connections/close', { all: true })
        .then(() => { toast('已断开全部连接'); return api('GET', 'connections'); })
        .then(cn => { S.conns = cn; renderConns(); })
        .catch(e => toast('失败：' + e.message, 'bad')),
    }]);

  $('#selRuleTarget').onchange = e => {
    const v = e.target.value, i = $('#iRule');
    if (!v) return;
    const parts = i.value.split(',').map(s => s.trim()).filter(Boolean);
    if (parts.length >= 2) { parts[parts.length - 1] = v; i.value = parts.join(','); }
    else { i.value = i.value.replace(/,\s*$/, '') + (i.value ? ',' : '') + v; }
    e.target.value = ''; i.focus();
  };
  $('#bAddRule').onclick = async () => {
    const v = $('#iRule').value.trim();
    if (!v) { toast('先填一条规则，例如 DOMAIN-SUFFIX,example.com,DIRECT', 'warn'); $('#iRule').focus(); return; }
    try {
      await api('POST', 'rules', { action: 'add', rule: v });
      $('#iRule').value = '';
      S.settings = await api('GET', 'settings');
      renderRules();
      toast('规则已添加并重载内核');
    } catch (e) { toast('添加失败：' + e.message, 'bad'); }
  };
  $('#iRule').onkeydown = e => { if (e.key === 'Enter') { e.preventDefault(); $('#bAddRule').click(); } };

  $('#bRuleStatsReset').onclick = () => openModal('清空规则统计',
    '<p class="mut" style="font-size:13px">确定清空所有规则的累计流量与访问记录？规则本身不会被删除。</p>',
    [{ label: '取消' }, {
      label: '清空', danger: true, fn: async () => {
        try { S.rulestats = await api('POST', 'rulestats/reset', {}); renderRules(); toast('规则统计已清空'); }
        catch (e) { toast('清空失败：' + e.message, 'bad'); }
      },
    }]);

  $('#bAddRp').onclick = async () => {
    const u = $('#iRpUrl').value.trim();
    if (!u) { toast('请填写规则集 YAML 链接', 'warn'); return; }
    try {
      await api('POST', 'rules/providers', { action: 'add', name: $('#iRpName').value.trim(), url: u, behavior: $('#selRpBeh').value, target: $('#selRpTarget').value });
      $('#iRpName').value = ''; $('#iRpUrl').value = '';
      S.settings = await api('GET', 'settings');
      renderRuleProviders();
      toast('已添加规则集并重载内核');
    } catch (e) { toast('添加失败：' + e.message, 'bad'); }
  };

  document.addEventListener('click', e => {
    const tg = e.target.closest('[data-sctoggle]');
    if (tg) {
      const k = tg.dataset.sctoggle, cur = (((S.settings || {}).scenarios) || {})[k] || {};
      api('POST', 'scenarios', { [k]: { enabled: !cur.enabled } })
        .then(() => api('GET', 'settings'))
        .then(s => { S.settings = s; renderScenarios(); toast('场景组 ' + k.toUpperCase() + ' 已' + (!cur.enabled ? '启用' : '关闭')); })
        .catch(err => toast('保存失败：' + err.message, 'bad'));
      return;
    }
    const sw = e.target.closest('[data-preset]');
    if (sw) {
      const k = sw.dataset.preset, pr = (((S.settings || {}).rules) || {}).presets || {};
      const cur = k === 'adBlock' ? !!pr.adBlock : (pr[k] !== false);
      api('POST', 'rules/presets', { [k]: !cur })
        .then(() => api('GET', 'settings'))
        .then(s => { S.settings = s; renderRulePresets(); toast('内置规则集已更新并重载内核'); })
        .catch(err => toast('更新失败：' + err.message, 'bad'));
      return;
    }
    const rpt = e.target.closest('[data-rptoggle]');
    if (rpt) {
      api('POST', 'rules/providers', { action: 'toggle', id: rpt.dataset.rptoggle })
        .then(() => api('GET', 'settings'))
        .then(s => { S.settings = s; renderRuleProviders(); toast('规则集状态已切换'); })
        .catch(err => toast('操作失败：' + err.message, 'bad'));
      return;
    }
    const rpd = e.target.closest('[data-rpdel]');
    if (rpd) {
      api('POST', 'rules/providers', { action: 'delete', id: rpd.dataset.rpdel })
        .then(() => api('GET', 'settings'))
        .then(s => { S.settings = s; renderRuleProviders(); toast('规则集已删除'); })
        .catch(err => toast('删除失败：' + err.message, 'bad'));
    }
  });

  document.addEventListener('change', e => {
    const el = e.target;
    if (el.dataset.scmode) {
      api('POST', 'scenarios', { [el.dataset.scmode]: { mode: el.value } }).then(() => api('GET', 'settings')).then(s => { S.settings = s; renderScenarios(); });
    } else if (el.dataset.screg) {
      const k = el.dataset.screg;
      api('POST', 'scenarios', { [k]: { mode: 'region', region: el.value } }).then(() => api('GET', 'settings')).then(s => { S.settings = s; renderScenarios(); toast('已切换 ' + k.toUpperCase() + ' 地区为 ' + el.value); });
    } else if (el.dataset.scnode) {
      const k = el.dataset.scnode;
      api('POST', 'scenarios', { [k]: { mode: 'manual', node: el.value } }).then(() => api('GET', 'settings')).then(s => { S.settings = s; renderScenarios(); toast('已更新 ' + k.toUpperCase() + ' 出口节点'); });
    }
  });
}
