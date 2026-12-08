// 订阅管理页：链接 / 多协议 URI & Base64 / 本地文件导入、自动更新与流量账本

import {
  $, esc, ago, fmtB, S, hooks,
  setText, setHTML, setCls, setW, show, reconcile, toast, openModal,
} from './core.js';
import { api, act } from './api.js';

export function renderSubAuto() {
  const a = ((S.settings || {}).subAuto) || {};
  const on = a.enabled === true;
  setCls($('#swSubAuto'), 'on', on);
  setText($('#swSubAutoText'), on ? '开' : '关');
  $('#swSubAuto').setAttribute('aria-checked', on);
  const sel = $('#selSubInterval');
  if (a.intervalSec && document.activeElement !== sel) sel.value = String(a.intervalSec);
  setText($('#subAutoState'), a.lastAt ? ('上次自动刷新 ' + ago(a.lastAt) + (a.lastError ? ' · ' + a.lastError : '')) : (on ? '等待首次自动刷新' : '未开启'));
}

export function renderSubs() {
  renderSubAuto();
  const list = (S.status && S.status.subscriptions) || [];
  setText($('#subCount'), list.length + ' 条');
  show($('#subEmpty'), !list.length);
  show($('#subList'), !!list.length);
  reconcile($('#subList'), list, x => x.id, () => {
    const d = document.createElement('div');
    d.className = 'sub-item';
    d.innerHTML = '<b class="nm"></b><span class="tag mut ty"></span><span class="en"></span>' +
      '<span class="url"></span><span class="sp"></span><span class="small mut ct num"></span>' +
      '<span class="small mut up"></span><button class="btn sm tg"></button><button class="btn sm danger dl">删除</button>' +
      '<div class="submeta" style="flex-basis:100%"><span class="small mut tf"></span><span class="small mut ex"></span>' +
      '<span class="ubar" style="flex:1;min-width:120px;margin-top:0"><i></i></span></div>';
    d.querySelector('.tg').onclick = () => act('subscription/toggle', { id: d.dataset.key }, '订阅状态已切换');
    d.querySelector('.dl').onclick = () => {
      const x = (S.status.subscriptions || []).find(v => v.id === d.dataset.key);
      openModal('删除订阅', '<p class="mut" style="font-size:13px">确定删除「' + esc(x ? x.name : '') + '」？其节点将从内核移除；正在使用这些节点的连接会切换到其他订阅的节点。</p>',
        [{ label: '取消' }, { label: '删除', danger: true, fn: () => act('subscription/delete', { id: d.dataset.key }, '订阅已删除') }]);
    };
    return d;
  }, (el, x) => {
    setText(el.querySelector('.nm'), x.name || x.id);
    setText(el.querySelector('.ty'), x.source === 'uri' ? 'URI 导入' : x.type === 'file' ? '本地文件' : '链接');
    setHTML(el.querySelector('.en'), x.enabled ? '<span class="tag">启用</span>' : '<span class="tag bad">已停用</span>');
    setText(el.querySelector('.url'), x.url || x.path || '');
    el.querySelector('.url').title = x.url || x.path || '';
    setText(el.querySelector('.ct'), x.count != null ? x.count + ' 节点' : '未加载');
    setText(el.querySelector('.up'), x.updatedAt ? '更新 ' + new Date(x.updatedAt).toLocaleString('zh-CN', { hour12: false }) : '');
    const inf = x.info, meta = el.querySelector('.submeta');
    show(meta, !!inf);
    if (inf) {
      const used = (inf.upload || 0) + (inf.download || 0), total = inf.total || 0;
      const pct = x.usage != null ? Math.round(x.usage * 100) : null;
      setText(el.querySelector('.tf'), total ? ('已用 ' + fmtB(used) + ' / ' + fmtB(total) + (pct != null ? '（' + pct + '%）' : '')) : '已用 ' + fmtB(used));
      let ex = '未提供到期时间';
      if (inf.expire) {
        const dt = new Date(inf.expire * 1000), left = x.daysLeft;
        ex = '到期 ' + dt.toLocaleDateString('zh-CN') + (left != null ? (left < 0 ? '（已过期）' : '（剩 ' + Math.ceil(left) + ' 天）') : '');
      }
      setText(el.querySelector('.ex'), ex);
      const bar = el.querySelector('.ubar'), fill = bar.querySelector('i');
      setW(fill, pct == null ? 0 : pct);
      setCls(bar, 'warn', pct != null && pct >= 80 && pct < 95);
      setCls(bar, 'bad', (pct != null && pct >= 95) || (x.daysLeft != null && x.daysLeft < 0));
    }
    setText(el.querySelector('.tg'), x.enabled ? '停用' : '启用');
  });
}

export function initSubs() {
  $('#bFocusSub').onclick = () => $('#subUrl').focus();
  $('#bSubRefresh').onclick = () => act('subscription/refresh', { id: null }, '正在刷新订阅…', 1500);
  $('#swSubAuto').onclick = () => {
    const cur = (((S.settings || {}).subAuto) || {}).enabled === true;
    act('settings', { subAuto: { enabled: !cur } }, '订阅自动更新已' + (!cur ? '开启' : '关闭'), 800);
  };
  $('#swSubAuto').onkeydown = e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); $('#swSubAuto').click(); } };
  $('#selSubInterval').onchange = () => act('settings', { subAuto: { intervalSec: +$('#selSubInterval').value } }, '自动更新间隔已保存', 800);
  $('#subType').onchange = () => {
    const isUri = $('#subType').value === 'uri';
    show($('#subUrl'), !isUri);
    show($('#subUri'), isUri);
    if (isUri) $('#subUri').focus(); else $('#subUrl').focus();
  };
  $('#bAddSub').onclick = async () => {
    const b = $('#bAddSub'), ty = $('#subType').value;
    const v = (ty === 'uri' ? $('#subUri').value : $('#subUrl').value).trim();
    if (!v) {
      toast(ty === 'uri' ? '先粘贴节点分享链接或 Base64 订阅' : '先粘贴订阅链接或文件路径', 'warn');
      (ty === 'uri' ? $('#subUri') : $('#subUrl')).focus();
      return;
    }
    b.disabled = true;
    setText($('#bAddSubText'), ty === 'uri' ? '解析中…' : '预检中…');
    try {
      const r = await api('POST', 'subscription', { name: $('#subName').value.trim(), type: ty, value: v });
      toast(r.message || ('已添加，内核解析到 ' + (r.nodes ?? 0) + ' 个节点'));
      if (r.nodes) { $('#subUrl').value = ''; $('#subUri').value = ''; $('#subName').value = ''; }
      hooks.tick(true);
    } catch (e) {
      toast('添加失败：' + e.message, 'bad');
    } finally {
      b.disabled = false;
      setText($('#bAddSubText'), '添加');
    }
  };
}
