// 设置页：系统代理、局域网共享、端口自定义、DNS 防泄漏、智能排序与过滤、GeoData 更新、备份迁移、主题与全局快捷键

import {
  $, esc, ago, fmtB, S, hooks,
  setText, setHTML, setCls, scheduleRender, toast, openModal,
  wailsBridge, copyPlainText, applyTheme, proxyEnvCmd,
} from './core.js';
import { api, act } from './api.js';
import { renderRules } from './conns.js';

export function renderGeoData() {
  const g = ((S.settings || {}).geodata) || {};
  setText($('#geoKernelVer'), g.kernelVersion || (((S.status || {}).kernel) || {}).version || '—');
  const box = $('#geoList'); if (!box) return;
  const files = g.files || [];
  if (!files.length) { setHTML(box, '<div class="small mut">未检测到 GeoData 文件</div>'); return; }
  setHTML(box, files.map(f => '<div class="geo-row"><span class="mono" style="font-weight:600;width:120px">' + esc(f.name) + '</span>' + (f.exists ? '<span class="tag">已就绪</span><span class="small mut num">' + fmtB(f.size) + '</span><span class="sp"></span><span class="small mut">更新于 ' + new Date(f.updatedAt * 1000).toLocaleDateString('zh-CN') + '</span>' : '<span class="tag bad">缺失</span>') + '</div>').join(''));
}

export function renderSettings() {
  renderRules();
  renderGeoData();
  if (!S.status) return;
  const k = S.status.kernel, st = S.settings ? S.settings.policy : S.status.policy;
  const kSet = (S.settings && S.settings.kernel) || {};
  const port = k.mixedPort || 7899;

  const spOn = k.sysProxy !== false;
  setCls($('#swSysProxy'), 'on', spOn); setText($('#swSysProxyText'), spOn ? '开' : '关');
  $('#swSysProxy').setAttribute('aria-checked', spOn);
  setHTML($('#sysProxyBadge'), k.sysProxyActive ? '<span class="tag">生效中 ' + esc(k.sysProxyServer || ('127.0.0.1:' + port)) + '</span>' : '<span class="tag mut">未接管</span>');

  const lanOn = !!k.allowLan;
  setCls($('#swAllowLan'), 'on', lanOn); setText($('#swAllowLanText'), lanOn ? '开' : '关');
  $('#swAllowLan').setAttribute('aria-checked', lanOn);
  const ips = k.lanIps || [];
  setHTML($('#lanAddrText'), lanOn ? (ips.length ? ips.map(ip => esc(ip + ':' + port) + ' <button class="btn sm" style="height:20px;padding:0 6px;font-size:11px" data-copyip="' + esc(ip + ':' + port) + '">复制</button>').join(' ') : '已开启（端口 ' + port + '）') : '仅本机 127.0.0.1 可访问');
  setText($('#setTunState'), k.tun ? '已开启' : '关闭');

  const ui = (S.settings || {}).ui || {};
  setCls($('#swTray'), 'on', ui.closeToTray !== false); setText($('#swTrayText'), ui.closeToTray !== false ? '开' : '关');
  setCls($('#swAutoStart'), 'on', !!ui.autoStart); setText($('#swAutoStartText'), ui.autoStart ? '开' : '关');

  const setNum = (el, v) => { if (el && document.activeElement !== el && el.__v !== String(v)) { el.__v = String(v); el.value = v; } };
  const setTxt = (el, v) => { if (el && document.activeElement !== el && el.__v !== String(v)) { el.__v = String(v); el.value = v; } };
  setNum($('#iMixedPort'), k.mixedPort || 7899);
  setNum($('#iProbePort'), k.probePort || 7898);
  setTxt($('#iCtrlAddr'), k.controller || kSet.controller || '127.0.0.1:9791');
  setText($('#ports'), '当前生效：规则 ' + port + (lanOn ? ' (0.0.0.0)' : ' (127.0.0.1)') + ' · 探测 ' + (k.probePort || 7898) + ' · 控制 ' + (k.controller || '127.0.0.1:9791') + '（启动冲突自动顺延）');

  const dns = kSet.dns || {};
  if ($('#selDnsMode') && document.activeElement !== $('#selDnsMode')) $('#selDnsMode').value = dns.enhancedMode || 'fake-ip';
  const lp = dns.leakProtect !== false;
  setCls($('#swDnsLeak'), 'on', lp); setText($('#swDnsLeakText'), lp ? '开' : '关');
  setTxt($('#iDnsCn'), Array.isArray(dns.cnNameserver) ? dns.cnNameserver.join(', ') : 'https://dns.alidns.com/dns-query, https://doh.pub/dns-query');
  setTxt($('#iDnsProxy'), Array.isArray(dns.proxyNameserver) ? dns.proxyNameserver.join(', ') : 'https://dns.cloudflare.com/dns-query, https://dns.google/dns-query');

  const ss = st.smartSort !== false;
  setCls($('#swSmartSort'), 'on', ss); setText($('#swSmartSortText'), ss ? '开' : '关');
  setNum($('#iPurityWeight'), st.purityWeight ?? 30);
  const fp = st.filterPseudoNodes !== false;
  setCls($('#swFilterPseudo'), 'on', fp); setText($('#swFilterPseudoText'), fp ? '开' : '关');
  setNum($('#iMaxMult'), st.maxMultiplier ?? 0);
  setTxt($('#iExcludeRegex'), st.excludeRegex || '');
  setNum($('#iProbe'), st.probeIntervalSec); setNum($('#iGuard'), st.guardIntervalSec); setNum($('#iHealth'), st.healthCheckIntervalSec);
  setCls($('#swAutoFo'), 'on', st.autoFailover); setText($('#swAutoFoText'), st.autoFailover ? '开启' : '关闭');
  $('#swAutoFo').setAttribute('aria-checked', !!st.autoFailover);

  if ($('#selTheme') && document.activeElement !== $('#selTheme')) $('#selTheme').value = ui.theme || 'system';
  const hkOn = !!ui.hotkeyEnabled;
  setCls($('#swHotkey'), 'on', hkOn); setText($('#swHotkeyText'), hkOn ? '开' : '关');
  setTxt($('#iHotkey'), ui.hotkey || 'Ctrl+Alt+P');

  const uc = ((S.settings || {}).update) || {}, us = S.update || {};
  setText($('#updCur'), 'v' + (us.current || '0.4.0'));
  setTxt($('#iUpdOwner'), uc.owner || ''); setTxt($('#iUpdRepo'), uc.repo || '');
  setText($('#updTokenState'), uc.tokenSet ? '已配置' : '未配置');
  setCls($('#swUpdAuto'), 'on', uc.autoCheck !== false); setText($('#swUpdAutoText'), uc.autoCheck !== false ? '开' : '关');
  setText($('#updState'), us.checkedAt ? ('上次检查 ' + ago(us.checkedAt) + ' · ' + (us.message || '')) : (us.message || '尚未检查'));
}

async function doExportBackup(redact) {
  const wb = wailsBridge();
  if (wb && typeof wb.SaveBackupFile === 'function') {
    try {
      const r = await wb.SaveBackupFile(!!redact);
      if (r && r.cancelled) return;
      if (r && r.ok) toast('备份已保存到 ' + r.path);
      else toast('导出失败：' + (r && r.error || '未知错误'), 'bad');
      return;
    } catch (e) {}
  }
  try {
    const data = await api('GET', 'backup' + (redact ? '?redact=1' : ''));
    const blob = new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' });
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = 'ladder-backup-' + (redact ? 'redacted-' : '') + new Date().toISOString().slice(0, 10) + '.json';
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1500);
    toast(redact ? '已导出脱敏备份' : '已导出完整备份');
  } catch (e) { toast('导出失败：' + e.message, 'bad'); }
}

export function initSettings() {
  $('#swSysProxy').onclick = () => { const cur = ((((S.status || {}).kernel) || {}).sysProxy) !== false; act('settings', { kernel: { sysProxy: !cur } }, '系统代理自动接管已' + (!cur ? '开启' : '关闭')); };
  $('#swSysProxy').onkeydown = e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); $('#swSysProxy').click(); } };
  $('#swAllowLan').onclick = () => { const cur = !!((((S.status || {}).kernel) || {}).allowLan); act('settings', { kernel: { allowLan: !cur } }, '局域网共享已' + (!cur ? '开启' : '关闭')); };
  $('#swAllowLan').onkeydown = e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); $('#swAllowLan').click(); } };
  document.addEventListener('click', e => {
    const b = e.target.closest('[data-copyenv]'); if (!b) return;
    const k = b.dataset.copyenv, names = { ps: 'PowerShell', cmd: 'CMD', sh: 'Bash/Zsh' };
    copyPlainText(proxyEnvCmd(k), '已复制 ' + (names[k] || '') + ' 代理命令');
  });

  $('#swTray').onclick = () => act('settings', { ui: { closeToTray: !(((S.settings || {}).ui || {}).closeToTray !== false) } }, '关闭行为已更新');
  $('#swAutoStart').onclick = () => act('settings', { ui: { autoStart: !(((S.settings || {}).ui || {}).autoStart) } }, '开机自启已更新');
  $('#swAutoFo').onclick = () => { const cur = (S.settings ? S.settings.policy : S.status.policy).autoFailover; act('settings', { policy: { autoFailover: !cur } }, '自动切换已' + (!cur ? '开启' : '关闭')); };
  $('#swAutoFo').onkeydown = e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); $('#swAutoFo').click(); } };
  $('#bRestart').onclick = () => act('kernel', { action: 'restart' }, '内核重启中，约 5 秒后恢复', 5000);
  $('#bStop').onclick = () => openModal('停止内核', '<p class="mut" style="font-size:13px">停止内核将关闭 TUN 与系统代理，所有流量恢复直连。继续？</p>',
    [{ label: '取消' }, { label: '停止内核', danger: true, fn: () => act('kernel', { action: 'stop' }, '内核已停止，网络恢复直连') }]);

  $('#bSaveSettings').onclick = () => act('settings', {
    policy: {
      probeIntervalSec: +$('#iProbe').value || 300,
      guardIntervalSec: +$('#iGuard').value || 30,
      healthCheckIntervalSec: +$('#iHealth').value || 60,
      purityWeight: Math.max(0, Math.min(100, +$('#iPurityWeight').value || 0)),
      maxMultiplier: Math.max(0, parseFloat($('#iMaxMult').value) || 0),
      excludeRegex: $('#iExcludeRegex').value.trim(),
    },
  }, '策略、过滤与周期设置已保存');

  $('#swSmartSort').onclick = () => { const cur = (S.settings ? S.settings.policy : S.status.policy).smartSort !== false; act('settings', { policy: { smartSort: !cur } }, '智能排序已' + (!cur ? '开启' : '关闭')); };
  $('#swFilterPseudo').onclick = () => { const cur = (S.settings ? S.settings.policy : S.status.policy).filterPseudoNodes !== false; act('settings', { policy: { filterPseudoNodes: !cur } }, '伪节点自动过滤已' + (!cur ? '开启' : '关闭')); };

  $('#bSavePorts').onclick = async () => {
    const mp = +$('#iMixedPort').value || 7899, pp = +$('#iProbePort').value || 7898, ctrl = $('#iCtrlAddr').value.trim();
    try {
      const r = await api('POST', 'ports', { mixedPort: mp, probePort: pp, controller: ctrl });
      toast('端口已更新（规则 ' + r.mixedPort + ' · 探测 ' + r.probePort + '），内核重启中');
      hooks.tick(true);
    } catch (e) { toast('端口修改失败：' + e.message, 'bad'); }
  };

  $('#swDnsLeak').onclick = () => { const cur = ((((S.settings || {}).kernel) || {}).dns || {}).leakProtect !== false; act('dns', { leakProtect: !cur }, 'DNS 防泄漏已' + (!cur ? '开启' : '关闭')); };
  $('#bSaveDns').onclick = async () => {
    const parseList = s => s.split(/[,;\n]/).map(x => x.trim()).filter(Boolean);
    const patch = { enhancedMode: $('#selDnsMode').value, cnNameserver: parseList($('#iDnsCn').value), proxyNameserver: parseList($('#iDnsProxy').value) };
    try { await api('POST', 'dns', patch); S.settings = await api('GET', 'settings'); renderSettings(); toast('DNS 配置已保存并热重载内核'); }
    catch (e) { toast('DNS 保存失败：' + e.message, 'bad'); }
  };
  $('#bFlushDns').onclick = async () => {
    try { const r = await api('POST', 'dns/flush', {}); toast(r.ok ? '已清空内核 Fake-IP 与 DNS 缓存' : ('清理失败：' + (r.message || '')), r.ok ? '' : 'warn'); }
    catch (e) { toast('清理失败：' + e.message, 'bad'); }
  };

  $('#selTheme').onchange = e => { applyTheme(e.target.value); act('settings', { ui: { theme: e.target.value } }, '主题已保存'); };
  $('#swHotkey').onclick = () => { const cur = !!(((S.settings || {}).ui) || {}).hotkeyEnabled; act('settings', { ui: { hotkeyEnabled: !cur, hotkey: $('#iHotkey').value.trim() || 'Ctrl+Alt+P' } }, '全局快捷键已' + (!cur ? '开启' : '关闭')); };
  $('#bSaveHotkey').onclick = () => { const spec = $('#iHotkey').value.trim() || 'Ctrl+Alt+P'; act('settings', { ui: { hotkey: spec, hotkeyEnabled: true } }, '全局快捷键已设为 ' + spec); };

  $('#bUpdateGeo').onclick = async () => {
    const b = $('#bUpdateGeo'); b.disabled = true; setText(b, '更新中…');
    try {
      const r = await api('POST', 'geodata/update', {}, 120000);
      toast('GeoData 更新完成：成功 ' + (r.updated || 0) + ' / ' + (r.total || 3), r.ok ? '' : 'warn');
      S.settings = await api('GET', 'settings');
      renderGeoData();
    } catch (e) { toast('GeoData 更新失败：' + e.message, 'bad'); }
    finally { b.disabled = false; setText(b, '在线更新 GeoData'); }
  };

  $('#bBackupFull').onclick = () => doExportBackup(false);
  $('#bBackupRedact').onclick = () => doExportBackup(true);
  $('#bBackupImport').onclick = async () => {
    const wb = wailsBridge();
    if (wb && typeof wb.OpenBackupFile === 'function') {
      try {
        const r = await wb.OpenBackupFile();
        if (r && r.cancelled) return;
        if (r && r.ok) { toast('已导入备份（含 ' + (r.subscriptions || 0) + ' 条订阅）'); hooks.tick(true); }
        else toast('导入失败：' + (r && r.error || '未知错误'), 'bad');
        return;
      } catch (e) {}
    }
    $('#fBackupInput').click();
  };
  $('#fBackupInput').onchange = async e => {
    const f = e.target.files && e.target.files[0]; e.target.value = ''; if (!f) return;
    try {
      const obj = JSON.parse(await f.text());
      const r = await api('POST', 'backup/import', obj);
      toast('已导入备份（含 ' + (r.subscriptions || 0) + ' 条订阅）');
      hooks.tick(true);
    } catch (err) { toast('导入失败：' + err.message, 'bad'); }
  };

  $('#swUpdAuto').onclick = () => { const cur = (((S.settings || {}).update) || {}).autoCheck !== false; act('settings', { update: { autoCheck: !cur } }, '启动时自动检查已' + (!cur ? '开启' : '关闭')); };
  $('#swUpdAuto').onkeydown = e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); $('#swUpdAuto').click(); } };
  $('#bSaveUpd').onclick = () => {
    const body = { update: { owner: $('#iUpdOwner').value.trim(), repo: $('#iUpdRepo').value.trim() } };
    const tk = $('#iUpdToken').value; if (tk) body.update.token = tk;
    api('POST', 'settings', body).then(() => { $('#iUpdToken').value = ''; return api('GET', 'settings'); })
      .then(s => { S.settings = s; scheduleRender(); toast('更新设置已保存'); })
      .catch(e => toast('保存失败：' + e.message, 'bad'));
  };
  $('#bCheckUpd').onclick = () => act('update/check', {}, '正在检查更新…', 1500);
}
