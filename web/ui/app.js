/* Flick interface — shared by the Windows, Mac, Android and iPhone apps. */
(() => {
  'use strict';

  // ---------- helpers ----------
  const $ = (id) => document.getElementById(id);
  const esc = (s) => String(s == null ? '' : s).replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  const rid = () => Math.random().toString(36).slice(2, 10) + Date.now().toString(36).slice(-4);

  function fmtSize(n) {
    if (!n || n < 0) return '0 B';
    if (n < 1000) return n + ' B';
    const u = ['KB', 'MB', 'GB', 'TB'];
    let i = -1;
    do { n /= 1000; i++; } while (n >= 1000 && i < u.length - 1);
    return (n < 10 ? n.toFixed(1) : Math.round(n)) + ' ' + u[i];
  }
  function splitSize(n) { const s = fmtSize(n).split(' '); return { num: s[0], unit: s[1] }; }
  function fmtEta(sec) {
    if (!isFinite(sec) || sec <= 0) return '';
    if (sec < 60) return Math.ceil(sec) + ' s left';
    if (sec < 3600) return Math.floor(sec / 60) + ' min ' + Math.round(sec % 60) + ' s left';
    return Math.floor(sec / 3600) + ' h ' + Math.round((sec % 3600) / 60) + ' min left';
  }
  function fmtDur(sec) {
    if (sec < 1) return 'under a second';
    if (sec < 60) return Math.round(sec) + ' s';
    if (sec < 3600) return Math.floor(sec / 60) + ' min ' + Math.round(sec % 60) + ' s';
    return Math.floor(sec / 3600) + ' h ' + Math.round((sec % 3600) / 60) + ' min';
  }
  function ago(iso) {
    const t = new Date(iso).getTime();
    if (!t || t < 1e12) return '';
    const s = (Date.now() - t) / 1000;
    if (s < 45) return 'Just now';
    if (s < 3600) return Math.round(s / 60) + ' min ago';
    const d = new Date(t), now = new Date();
    const time = d.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
    if (d.toDateString() === now.toDateString()) return time;
    const y = new Date(now); y.setDate(now.getDate() - 1);
    if (d.toDateString() === y.toDateString()) return 'Yesterday ' + time;
    return d.toLocaleDateString([], { month: 'short', day: 'numeric' }) + ', ' + time;
  }
  const plural = (n, one, many) => n + ' ' + (n === 1 ? one : (many || one + 's'));

  const ICON = {
    phone: '<svg class="glyph" viewBox="0 0 40 40" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linejoin="round"><rect x="11.5" y="3.5" width="17" height="33" rx="4"/><path d="M17.5 7.5h5" stroke-linecap="round"/></svg>',
    laptop: '<svg class="glyph" viewBox="0 0 40 40" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linejoin="round"><rect x="7" y="8.5" width="26" height="18" rx="2.5"/><path d="M3 31.5h34l-2.5-5h-29z"/></svg>',
    desktop: '<svg class="glyph" viewBox="0 0 40 40" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linejoin="round"><rect x="4.5" y="6.5" width="31" height="21" rx="2.5"/><path d="M14 33.5h12M20 27.5v6" stroke-linecap="round"/></svg>',
    file: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/></svg>',
    folder: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"><path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/></svg>',
    text: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"><path d="M4 5h16v11H9l-5 4z"/></svg>',
    x: '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M4 4l8 8M12 4l-8 8"/></svg>',
    check: '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M3.5 8.5l3 3 6-7"/></svg>',
    verified: '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M10 2.5l6 2.3v4.6c0 3.8-2.6 6.6-6 8.1-3.4-1.5-6-4.3-6-8.1V4.8z"/><path d="M7 10.2l2.1 2.1L13.2 8"/></svg>',
    star: '<svg class="star" viewBox="0 0 20 20" fill="currentColor"><path d="M10 1.8l2.5 5.2 5.7.8-4.1 4 1 5.6L10 14.8l-5.1 2.6 1-5.6-4.1-4 5.7-.8z"/></svg>',
    up: '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M8 13V3M3.5 7.5 8 3l4.5 4.5"/></svg>',
    down: '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M8 3v10M3.5 8.5 8 13l4.5-4.5"/></svg>',
    globe: '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8"><circle cx="8" cy="8" r="6"/><path d="M2 8h12M8 2c1.7 1.8 2.5 3.8 2.5 6S9.7 12.2 8 14C6.3 12.2 5.5 10.2 5.5 8S6.3 3.8 8 2z"/></svg>',
  };
  const glyphFor = (p) => (p === 'android' || p === 'ios') ? ICON.phone : p === 'mac' ? ICON.laptop : ICON.desktop;
  const platLabel = (p) => ({ windows: 'Windows', mac: 'Mac', android: 'Android', ios: 'iPhone', linux: 'Linux' }[p] || 'Device');

  // ---------- native bridge (Android / iPhone / Mac app shells) ----------
  const Native = (() => {
    const and = window.FlickAndroid;
    const wk = window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.flick;
    let caps = [];
    try {
      if (and && and.caps) caps = JSON.parse(and.caps());
      else if (window.FlickNativeCaps) caps = window.FlickNativeCaps;
    } catch (e) { caps = []; }
    return {
      has: (cap) => caps.indexOf(cap) >= 0,
      any: !!(and || wk),
      post(cmd, data) {
        const msg = Object.assign({ cmd }, data || {});
        if (and) and.call(JSON.stringify(msg));
        else if (wk) wk.postMessage(msg);
      },
    };
  })();
  window.flickNative = {
    receive(msg) {
      if (typeof msg === 'string') { try { msg = JSON.parse(msg); } catch (e) { return; } }
      if (msg.type === 'picked') { showTab('send'); addSources(msg.sources || []); }
      else if (msg.type === 'text') { showTab('send'); S.text = (S.text ? S.text + '\n' : '') + (msg.text || ''); renderSelection(); }
      else if (msg.type === 'cancelled') S.pendingTarget = null;
      else if (msg.type === 'error') toast('error', msg.msg || 'Something went wrong');
      else if (msg.type === 'toast') toast(msg.level || 'info', msg.msg);
      else if (msg.type === 'resume') connect(true);
    },
  };

  // ---------- state ----------
  const S = {
    me: null, settings: {}, peers: [], transfers: new Map(), requests: new Map(),
    desktop: false, platform: '', ips: [], port: 48555, scanning: false,
    sel: [], text: '', multi: false, picked: new Set(), pendingTarget: null, openFiles: new Set(),
    connected: false,
  };
  const blobs = new Map(); // id -> File (drag and drop / browser pickers)

  async function api(path, body) {
    const opt = { method: body === undefined ? 'GET' : 'POST', credentials: 'same-origin', headers: {} };
    if (body !== undefined) { opt.headers['Content-Type'] = 'application/json'; opt.body = JSON.stringify(body); }
    const r = await fetch('/ui/' + path, opt);
    let j = null;
    try { j = await r.json(); } catch (e) { /* empty */ }
    if (!r.ok) throw new Error((j && j.error) || ('Error ' + r.status));
    return j;
  }

  // ---------- events ----------
  let es = null, retryTimer = null;
  function connect(force) {
    if (es && !force) return;
    if (es) es.close();
    es = new EventSource('/ui/events');
    es.onmessage = (m) => { let ev; try { ev = JSON.parse(m.data); } catch (e) { return; } handle(ev); };
    es.onopen = () => { S.connected = true; renderMe(); };
    es.onerror = () => {
      S.connected = false; renderMe();
      if (es.readyState === 2) { clearTimeout(retryTimer); retryTimer = setTimeout(() => connect(true), 2000); }
    };
  }

  function handle(ev) {
    switch (ev.t) {
      case 'state': loadState(ev.data); break;
      case 'peers': S.peers = ev.peers || []; renderDevices(); break;
      case 'transfer': upsertTransfer(ev.transfer); break;
      case 'removed': S.transfers.delete(ev.id); renderTransfers(); break;
      case 'reset': api('state').then(loadState).catch(() => {}); break;
      case 'request': S.requests.set(ev.request.id, ev.request); renderRequest(); attention(); break;
      case 'requestGone': S.requests.delete(ev.id); renderRequest(); break;
      case 'toast': toast(ev.level, ev.msg); break;
      case 'settings': S.settings = ev.data; applyTheme(); renderMe(); if (!$('setVeil').hidden) renderSettings(); break;
      case 'me': S.me = ev.data; renderMe(); break;
      case 'scan': S.scanning = !!ev.data; renderScan(); break;
      case 'blobReq': serveBlob(ev.data); break;
    }
  }

  function loadState(st) {
    S.me = st.me; S.settings = st.settings; S.peers = st.peers || []; S.desktop = st.desktop;
    S.portable = st.portable; S.installed = st.installed; S.dataPath = st.dataPath; S.platform = st.platform; S.ips = st.ips || []; S.port = st.port; S.scanning = st.scanning;
    S.transfers = new Map((st.transfers || []).map((t) => [t.id, t]));
    S.requests = new Map((st.requests || []).map((r) => [r.id, r]));
    applyTheme(); renderMe(); renderDevices(); renderTransfers(); renderRequest(); renderScan(); setupPlatform();
  }

  // ---------- theme ----------
  const darkMQ = window.matchMedia ? matchMedia('(prefers-color-scheme: dark)') : null;
  function applyTheme() {
    const t = (S.settings && S.settings.theme) || 'auto';
    const dark = t === 'dark' || (t === 'auto' && darkMQ && darkMQ.matches);
    document.documentElement.dataset.theme = dark ? 'dark' : 'light';
    if (Native.any) Native.post('theme', { dark });
  }
  if (darkMQ && darkMQ.addEventListener) darkMQ.addEventListener('change', applyTheme);

  // ---------- header ----------
  function renderMe() {
    if (!S.me) return;
    $('meName').textContent = S.settings.discoverable === false ? S.me.name + ' (hidden)' : S.me.name;
    $('meDot').className = 'dot' + (S.connected && S.settings.discoverable !== false ? '' : ' off');
    $('meBtn').title = S.connected ? 'Others see this device as “' + S.me.name + '”' : 'Reconnecting…';
  }

  // ---------- platform tweaks ----------
  let platformDone = false;
  function setupPlatform() {
    if (platformDone) return;
    platformDone = true;
    const touch = S.platform === 'android' || S.platform === 'ios';
    if (touch) {
      $('dropTitle').textContent = 'What do you want to send?';
      $('dropSub').textContent = 'Pick it, then tap a device. Any size, straight to the device, no cloud.';
    }
    if (Native.has('pickMedia')) $('addMedia').hidden = false;
    if (S.platform === 'ios' && !Native.has('pickFolder')) $('addFolder').hidden = true;
  }

  // ---------- selection ----------
  function groupKey(src) {
    const rel = (src.rel || '').replace(/\\/g, '/');
    if (rel.includes('/')) return 'dir:' + src.kind + ':' + rel.split('/')[0];
    return src.kind + ':' + src.ref;
  }

  function addSources(list) {
    if (!list.length) { S.pendingTarget = null; return; }
    for (const src of list) {
      const key = groupKey(src);
      let g = S.sel.find((x) => x.key === key);
      if (!g) {
        const inFolder = (src.rel || '').includes('/');
        g = { key, kind: src.dir || inFolder ? 'folder' : 'file', label: inFolder ? src.rel.split('/')[0] : src.name, size: 0, count: 0, sources: [] };
        S.sel.push(g);
      }
      if (g.sources.some((s) => s.kind === src.kind && s.ref === src.ref)) continue;
      g.sources.push(src);
      g.size += src.size || 0;
      if (!src.dir || src.kind !== 'path') g.count += src.dir ? 0 : 1;
    }
    renderSelection();
    if (S.pendingTarget) {
      const target = S.pendingTarget;
      S.pendingTarget = null;
      if (target === '__code') sendWithCode(); else sendTo([target]);
    }
  }

  function selectionSources() { return S.sel.flatMap((g) => g.sources); }
  function hasSelection() { return S.sel.length > 0 || S.text.trim() !== ''; }

  function renderSelection() {
    const any = hasSelection();
    $('selection').hidden = !any;
    $('selHint').hidden = !any || S.multi;
    if (!any) return;
    let files = 0, size = 0, folders = 0;
    for (const g of S.sel) { size += g.size; if (g.kind === 'folder') folders++; else files += g.count || 1; }
    const parts = [];
    if (folders) parts.push(plural(folders, 'folder'));
    if (files) parts.push(plural(files, 'file'));
    if (S.text.trim()) parts.push('a message');
    $('selSummary').innerHTML = esc(parts.join(', ')) + (size ? ' <span class="muted" style="font-weight:500">' + fmtSize(size) + '</span>' : '');
    const rows = S.sel.slice(0, 200).map((g, i) => `<li>${g.kind === 'folder' ? ICON.folder : ICON.file}<span class="nm" dir="auto">${esc(g.label)}</span><span class="sz">${g.kind === 'folder' && g.count ? plural(g.count, 'file') + ', ' : ''}${fmtSize(g.size)}</span><button class="x" data-rm="${i}" aria-label="Remove ${esc(g.label)}">${ICON.x}</button></li>`);
    if (S.text.trim()) rows.push(`<li>${ICON.text}<span class="nm" dir="auto">${esc(S.text.trim().slice(0, 80))}</span><button class="x" data-rm="text" aria-label="Remove message">${ICON.x}</button></li>`);
    if (S.sel.length > 200) rows.push(`<li class="muted">and ${S.sel.length - 200} more</li>`);
    $('selList').innerHTML = rows.join('');
  }
  $('selList').addEventListener('click', (e) => {
    const b = e.target.closest('[data-rm]');
    if (!b) return;
    if (b.dataset.rm === 'text') S.text = ''; else S.sel.splice(+b.dataset.rm, 1);
    renderSelection();
  });
  $('clearSel').onclick = () => { S.sel = []; S.text = ''; renderSelection(); };

  // ---------- picking ----------
  async function pick(mode) {
    if (mode === 'media' && Native.has('pickMedia')) return Native.post('pickMedia');
    if (mode === 'files' && Native.has('pickFiles')) return Native.post('pickFiles');
    if (mode === 'folder' && Native.has('pickFolder')) return Native.post('pickFolder');
    if (S.desktop) {
      try {
        const r = await api('pick', { mode });
        return addSources(r.sources || []);
      } catch (e) {
        if (!/not available|couldn't open/i.test(e.message)) { S.pendingTarget = null; return; }
      }
    }
    (mode === 'folder' ? $('dirInput') : $('fileInput')).click();
  }
  $('addFiles').onclick = () => pick('files');
  $('addFolder').onclick = () => pick('folder');
  $('addMedia').onclick = () => pick('media');
  $('fileInput').onchange = (e) => { addFileObjects([...e.target.files].map((f) => ({ file: f, rel: '' }))); e.target.value = ''; };
  $('dirInput').onchange = (e) => { addFileObjects([...e.target.files].map((f) => ({ file: f, rel: f.webkitRelativePath || '' }))); e.target.value = ''; };

  async function addFileObjects(list) {
    if (!list.length) { S.pendingTarget = null; return; }
    const files = list.map((x) => {
      const id = rid();
      blobs.set(id, x.file);
      return { id, name: x.file.name, size: x.file.size, mtime: x.file.lastModified || 0, rel: x.rel || '' };
    });
    try {
      const r = await api('blob/register', { files });
      addSources(r.sources || []);
    } catch (e) { toast('error', e.message); }
  }

  async function serveBlob(d) {
    const f = blobs.get(d.id);
    if (!f) return;
    try {
      await fetch('/ui/blob/data?req=' + encodeURIComponent(d.req), { method: 'PUT', credentials: 'same-origin', body: f.slice(d.off, d.off + d.len) });
    } catch (e) { /* the engine times out and retries */ }
  }

  // drag and drop (desktop)
  function entriesFrom(dt) {
    const items = dt.items ? [...dt.items].filter((i) => i.kind === 'file') : [];
    const entries = items.map((i) => (i.webkitGetAsEntry ? i.webkitGetAsEntry() : null));
    if (!entries.length || entries.some((e) => !e)) return { files: [...(dt.files || [])] };
    return { entries };
  }
  async function collect(got) {
    if (got.files) return got.files.map((f) => ({ file: f, rel: '' }));
    const out = [];
    const readAll = (reader) => new Promise((res, rej) => reader.readEntries(res, rej));
    async function walk(entry, path) {
      if (entry.isFile) {
        const f = await new Promise((res, rej) => entry.file(res, rej));
        if (/^(\.ds_store|thumbs\.db|desktop\.ini)$/i.test(f.name)) return;
        out.push({ file: f, rel: path ? path + '/' + f.name : '' });
      } else if (entry.isDirectory) {
        const p = path ? path + '/' + entry.name : entry.name;
        const reader = entry.createReader();
        let batch;
        do { batch = await readAll(reader); for (const e of batch) await walk(e, p); } while (batch.length);
      }
    }
    for (const e of got.entries) await walk(e, '');
    return out;
  }
  let dragDepth = 0;
  const hasFiles = (e) => e.dataTransfer && [...(e.dataTransfer.types || [])].includes('Files');
  window.addEventListener('dragenter', (e) => { if (!hasFiles(e)) return; e.preventDefault(); dragDepth++; $('dropVeil').hidden = false; });
  window.addEventListener('dragleave', (e) => { if (!hasFiles(e)) return; dragDepth = Math.max(0, dragDepth - 1); if (!dragDepth) $('dropVeil').hidden = true; });
  window.addEventListener('dragover', (e) => {
    if (!hasFiles(e)) return;
    e.preventDefault();
    const dev = e.target.closest && e.target.closest('.dev');
    document.querySelectorAll('.dev.over').forEach((d) => { if (d !== dev) d.classList.remove('over'); });
    if (dev) dev.classList.add('over');
    $('dropVeil').textContent = dev ? 'Drop to send to ' + dev.dataset.name : 'Drop to add';
  });
  window.addEventListener('drop', async (e) => {
    if (!hasFiles(e)) return;
    e.preventDefault();
    dragDepth = 0; $('dropVeil').hidden = true;
    const dev = e.target.closest && e.target.closest('.dev');
    document.querySelectorAll('.dev.over').forEach((d) => d.classList.remove('over'));
    const got = entriesFrom(e.dataTransfer); // must run before any await
    const list = await collect(got);
    if (dev) S.pendingTarget = dev.dataset.id;
    addFileObjects(list);
  });

  // message
  $('addText').onclick = () => { $('msgText').value = S.text; openVeil('msgVeil'); setTimeout(() => $('msgText').focus(), 50); };
  $('msgCancel').onclick = () => closeVeil('msgVeil');
  $('msgSave').onclick = () => {
    S.text = $('msgText').value;
    closeVeil('msgVeil');
    renderSelection();
    if (S.pendingTarget && hasSelection()) { const t = S.pendingTarget; S.pendingTarget = null; if (t === '__code') sendWithCode(); else sendTo([t]); }
  };

  // ---------- devices ----------
  function renderDevices() {
    const list = S.peers.filter((p) => p.online || p.trusted || p.manual || p.recent);
    const el = $('devices');
    if (!list.length) {
      const addr = S.ips.length ? S.ips.join(' or ') : '';
      el.style.display = 'block';
      el.innerHTML = `<div class="empty-devices"><p><strong>Looking for your other devices…</strong></p>
        <p>Open Flick on the other device and make sure both are on the same Wi‑Fi. They show up here on their own.</p>
        <p class="muted">Still nothing? <button class="link" data-act="add">Add a device by address</button>${addr ? `. This one is <strong>${esc(addr)}</strong>.` : '.'}</p></div>`;
    } else {
      el.style.display = '';
      el.innerHTML = list.map((p) => {
        const picked = S.multi && S.picked.has(p.id);
        const st = p.online ? (p.trusted ? 'My device' : platLabel(p.platform)) : 'Offline';
        return `<button class="dev${p.online ? '' : ' offline'}${picked ? ' picked' : ''}" data-id="${esc(p.id)}" data-name="${esc(p.name)}" title="${esc(p.name)} (${esc(platLabel(p.platform))})">
          ${glyphFor(p.platform)}
          <span class="nm" dir="auto">${esc(p.name)}</span>
          <span class="st">${p.online ? '<span class="dot"></span>' : ''}${esc(st)}</span>
          ${S.multi ? `<span class="check">${picked ? ICON.check : ''}</span>` : (p.trusted ? ICON.star : '')}
        </button>`;
      }).join('');
    }
    $('multiBtn').hidden = list.length < 2 && !S.multi;
    $('multiBtn').textContent = S.multi ? 'Done' : 'Select several';
    $('multiBar').hidden = !S.multi;
    const n = [...S.picked].filter((id) => list.some((p) => p.id === id)).length;
    $('sendMulti').textContent = n ? 'Send to ' + plural(n, 'device') : 'Choose devices';
    $('sendMulti').disabled = !n || !hasSelection();
  }
  $('devices').addEventListener('click', (e) => {
    if (e.target.closest('[data-act="add"]')) return openVeil('addVeil');
    const d = e.target.closest('.dev');
    if (!d) return;
    const id = d.dataset.id;
    if (S.multi) {
      if (S.picked.has(id)) S.picked.delete(id); else S.picked.add(id);
      return renderDevices();
    }
    if (!hasSelection()) return choose(id, d.dataset.name);
    sendTo([id]);
  });
  $('multiBtn').onclick = () => { S.multi = !S.multi; if (!S.multi) S.picked.clear(); renderDevices(); renderSelection(); };
  $('sendMulti').onclick = () => { const ids = [...S.picked]; S.multi = false; S.picked.clear(); sendTo(ids); };
  $('refreshBtn').onclick = () => { api('scan', {}).catch(() => {}); S.scanning = true; renderScan(); };
  function renderScan() { const svg = $('refreshBtn').querySelector('svg'); svg.classList.toggle('spin', !!S.scanning); }

  // "what do you want to send to X?" chooser
  function choose(target, name) {
    S.pendingTarget = target;
    const touch = S.platform === 'android' || S.platform === 'ios';
    const opts = [];
    if (Native.has('pickMedia')) opts.push(['media', 'Photos & videos']);
    opts.push(['files', 'Files']);
    if (!(S.platform === 'ios' && !Native.has('pickFolder'))) opts.push(['folder', 'Folder']);
    opts.push(['text', 'Message']);
    const title = target === '__code' ? 'Send with a code' : 'Send to ' + name;
    const sheet = $('reqSheet');
    sheet.innerHTML = `<h3 id="reqTitle">${esc(title)}</h3><p class="muted">${touch ? 'Pick what to send.' : 'Pick what to send, or drop files on the device.'}</p>
      <div class="add-row" style="margin-top:16px">${opts.map(([m, l]) => `<button class="btn" data-pick="${m}">${l === 'Message' ? ICON.text : l === 'Folder' ? ICON.folder : ICON.file}${esc(l)}</button>`).join('')}</div>
      <div class="sheet-actions"><button class="btn" data-pick="cancel">Cancel</button></div>`;
    sheet.dataset.mode = 'choose';
    openVeil('reqVeil');
  }

  // ---------- sending ----------
  async function sendTo(targets) {
    if (!targets.length) return;
    const sources = selectionSources();
    const text = S.text.trim();
    if (!sources.length && !text) return;
    try {
      await api('send', { targets, sources, text });
      const names = targets.map((id) => (S.peers.find((p) => p.id === id) || {}).name).filter(Boolean);
      toast('info', 'Sending to ' + (names.length > 2 ? plural(names.length, 'device') : names.join(' and ')));
      S.sel = []; S.text = ''; renderSelection(); renderDevices();
      showTab('activity');
    } catch (e) { toast('error', e.message); }
  }

  async function sendWithCode() {
    const sources = selectionSources();
    const text = S.text.trim();
    if (!sources.length && !text) return choose('__code', '');
    try {
      await api('code/send', { sources, text });
      S.sel = []; S.text = ''; renderSelection();
      showTab('activity');
    } catch (e) { toast('error', e.message); }
  }
  $('codeSend').onclick = sendWithCode;
  $('codeForm').onsubmit = async (e) => {
    e.preventDefault();
    const code = $('codeInput').value.trim();
    if (!code) return $('codeInput').focus();
    try { await api('code/receive', { code }); $('codeInput').value = ''; showTab('activity'); } catch (err) { toast('error', err.message); }
  };

  // ---------- activity ----------
  function upsertTransfer(t) {
    const had = S.transfers.has(t.id);
    S.transfers.set(t.id, t);
    if (!had) return renderTransfers();
    const li = document.querySelector(`.tr[data-id="${CSS.escape(t.id)}"]`);
    if (li) { li.outerHTML = transferHTML(t); } else renderTransfers();
    renderBadge();
  }

  function sortedTransfers() {
    return [...S.transfers.values()].sort((a, b) => {
      const ra = isLive(a) ? 1 : 0, rb = isLive(b) ? 1 : 0;
      if (ra !== rb) return rb - ra;
      return new Date(b.started) - new Date(a.started);
    });
  }
  const isLive = (t) => !['done', 'failed', 'cancelled', 'declined'].includes(t.state);

  function renderTransfers() {
    const list = sortedTransfers();
    $('transfers').innerHTML = list.map(transferHTML).join('');
    $('actEmpty').hidden = list.length > 0;
    $('clearHist').hidden = !list.some((t) => !isLive(t));
    renderBadge();
  }
  function renderBadge() {
    const n = [...S.transfers.values()].filter(isLive).length;
    $('actBadge').hidden = !n;
    $('actBadge').textContent = n;
  }

  function routeText(t) {
    if (t.kind === 'code') {
      if (t.state === 'done') return t.dir === 'out' ? 'Sent with a code' : 'Received with a code';
      return t.dir === 'out' ? 'Sending with a code' : 'Receiving with a code';
    }
    return (t.dir === 'out' ? 'To ' : 'From ') + (t.peerName || 'a device');
  }

  function transferHTML(t) {
    const live = isLive(t);
    const pct = t.total > 0 ? Math.min(100, (t.done / t.total) * 100) : (t.state === 'done' ? 100 : 0);
    const isText = !t.count && t.text;
    let body = '';
    const arrow = t.kind === 'code' ? ICON.globe : (t.dir === 'out' ? ICON.up : ICON.down);
    const head = `<div class="route"><span class="arrow">${arrow}</span><span dir="auto">${esc(routeText(t))}</span><span class="when">${live ? '' : esc(ago(t.finished || t.started))}</span></div>`;
    const title = isText ? '' : `<div class="tr-title"><bdi>${esc(t.title)}</bdi>${t.count > 1 && !/ and \d+ more$/.test(t.title) ? `<span class="count"><bdi>${plural(t.count, 'file')}</bdi></span>` : ''}</div>`;

    if (t.kind === 'code' && t.dir === 'out' && t.code && (t.state === 'waiting')) {
      body += `<div class="codebox"><div class="lbl">Tell the other person this code. It works once.</div><div class="code">${esc(t.code)}</div>
        <button class="btn" data-copy="${esc(t.code)}">Copy code</button></div>
        <p class="status">Waiting for them to type it into Flick (or any magic‑wormhole app)…</p>`;
    } else if (live) {
      const hasBytes = t.total > 0;
      if (hasBytes) body += `<div class="bar" role="progressbar" aria-valuenow="${Math.round(pct)}" aria-valuemin="0" aria-valuemax="100"><i style="width:${pct.toFixed(2)}%"></i></div>`;
      if (t.state === 'active' && hasBytes) {
        const sp = splitSize(t.speed || 0);
        const eta = t.speed > 0 ? fmtEta((t.total - t.done) / t.speed) : '';
        body += `<div class="meter"><span class="speed">${t.speed > 0 ? esc(sp.num) : '—'}<small>${t.speed > 0 ? esc(sp.unit) + '/s' : ''}</small></span>
          <span>${fmtSize(t.done)} of ${fmtSize(t.total)}</span>${eta ? `<span>${esc(eta)}</span>` : ''}${t.resumed ? `<span class="muted">resumed from ${fmtSize(t.resumed)}</span>` : ''}</div>`;
      } else {
        body += `<p class="status">${esc(liveStatus(t))}</p>`;
      }
    } else if (t.state === 'done') {
      if (isText || (t.text && t.count === 0)) {
        body += `<div class="msg" dir="auto">${linkify(t.text)}</div>`;
      } else {
        const from = t.activeAt && new Date(t.activeAt).getTime() > 1e12 ? t.activeAt : t.started;
        const secs = (new Date(t.finished) - new Date(from)) / 1000;
        const verb = t.dir === 'out' ? 'Sent' : 'Received';
        const speed = secs > 0.5 && t.total > 0 ? `, ${fmtSize(t.total / secs)}/s` : '';
        body += `<p class="status good">${t.verified ? ICON.verified : ICON.check}${verb} ${fmtSize(t.total)} in ${fmtDur(Math.max(secs, 0))}${speed}${t.verified ? ', every byte checked' : ''}</p>`;
        if (t.text) body += `<div class="msg" dir="auto">${linkify(t.text)}</div>`;
      }
    } else if (t.state === 'failed') {
      body += `<p class="status bad">${esc(t.error || 'Failed')}</p>`;
    } else if (t.state === 'declined') {
      body += `<p class="status">${t.dir === 'out' ? esc((t.peerName || 'They') + ' declined') : 'Declined'}</p>`;
    } else if (t.state === 'cancelled') {
      body += `<p class="status">${esc(t.error || 'Cancelled')}</p>`;
    }

    // actions
    const a = [];
    if (live) {
      if (t.dir === 'out' && t.kind === 'lan') {
        if (t.state === 'paused') a.push(`<button class="btn" data-act="resume">Resume</button>`);
        else if (t.state === 'active') a.push(`<button class="btn" data-act="pause">Pause</button>`);
      }
      a.push(`<button class="btn ghost danger" data-act="cancel">Cancel</button>`);
    } else {
      if (t.state === 'done' && t.dir === 'in' && t.savedTo) {
        const single = t.count === 1 && t.files && t.files[0] && t.files[0].path;
        if (single && canOpen()) a.push(`<button class="btn" data-open="${esc(t.files[0].path)}">Open</button>`);
        if (canReveal()) a.push(`<button class="btn" data-reveal="${esc(t.savedTo)}">${S.platform === 'ios' ? 'Show in Files' : S.platform === 'android' ? 'Open Downloads' : 'Show in folder'}</button>`);
        if (single && Native.has('share')) a.push(`<button class="btn" data-share="${esc(t.files[0].path)}">Share</button>`);
        if (single && Native.has('saveMedia') && /\.(jpe?g|png|heic|heif|gif|webp|mp4|mov|m4v)$/i.test(t.files[0].path)) a.push(`<button class="btn" data-savemedia="${esc(t.files[0].path)}">Save to Photos</button>`);
      }
      if (t.text) a.push(`<button class="btn" data-copy="${esc(t.text)}">Copy</button>`);
      if (t.state === 'failed' && t.retryable) a.push(`<button class="btn primary" data-act="retry">Retry</button>`);
      a.push(`<button class="btn ghost" data-act="remove">Remove</button>`);
    }
    let files = '';
    const nf = (t.files || []).length;
    if (nf > 1) {
      const open = S.openFiles.has(t.id);
      const total = Math.max(nf, t.count || 0);
      files = `<button class="link files-toggle" data-files="1">${open ? 'Hide files' : 'Show ' + plural(total, 'file')}</button>${open && total > nf ? `<span class="muted" style="font-size:14px;margin-left:8px">first ${nf} shown</span>` : ''}`;
      if (open) {
        files += `<ul class="flist">${t.files.map((f) => `<li><span class="nm" dir="auto" title="${esc(f.name)}">${f.path && f.done && t.dir === 'in' && canOpen() ? `<button class="link" data-open="${esc(f.path)}">${esc(f.name)}</button>` : esc(f.name)}</span><span>${fmtSize(f.size)}</span><span class="ok">${f.done ? '✓' : ''}</span></li>`).join('')}</ul>`;
      }
    }
    const cls = `tr ${t.dir} ${t.state}`;
    return `<li class="${cls}" data-id="${esc(t.id)}">${head}${title}${body}${files}<div class="acts">${a.join('')}</div></li>`;
  }

  function liveStatus(t) {
    const who = t.peerName || 'the other device';
    switch (t.state) {
      case 'preparing': return 'Getting files ready…';
      case 'connecting': return t.error || (t.kind === 'code' ? 'Connecting…' : 'Connecting to ' + who + '…');
      case 'waiting':
        if (t.kind === 'code') return t.dir === 'in' ? 'Waiting for the sender…' : 'Waiting…';
        return t.error || (t.dir === 'out' ? 'Waiting for ' + who + ' to accept' : 'Waiting for ' + who);
      case 'paused': return 'Paused at ' + fmtSize(t.done) + ' of ' + fmtSize(t.total);
      case 'active': return t.count ? 'Sending…' : 'Delivering message…';
    }
    return t.error || '';
  }

  function linkify(text) {
    return esc(text).replace(/\bhttps?:\/\/[^\s<]+/g, (u) => `<a href="${u}" data-url="${u}" rel="noopener">${u}</a>`);
  }

  const canOpen = () => S.desktop || Native.has('open');
  const canReveal = () => S.desktop || Native.has('reveal');

  $('transfers').addEventListener('click', async (e) => {
    const li = e.target.closest('.tr');
    if (!li) return;
    const id = li.dataset.id;
    const t = e.target.closest('button, a');
    if (!t) return;
    if (t.dataset.url) { e.preventDefault(); return openURL(t.dataset.url); }
    if (t.dataset.files) { if (S.openFiles.has(id)) S.openFiles.delete(id); else S.openFiles.add(id); return upsertTransfer(S.transfers.get(id)); }
    if (t.dataset.copy !== undefined) return copyText(t.dataset.copy);
    if (t.dataset.open) return openPath(t.dataset.open, false);
    if (t.dataset.reveal) return openPath(t.dataset.reveal, true);
    if (t.dataset.share) return Native.post('share', { path: t.dataset.share });
    if (t.dataset.savemedia) return Native.post('saveMedia', { path: t.dataset.savemedia });
    const act = t.dataset.act;
    if (!act) return;
    try { await api('transfer/' + act, { id }); } catch (err) { toast('error', err.message); }
  });
  $('clearHist').onclick = () => api('history/clear', {}).catch((e) => toast('error', e.message));

  async function openPath(path, reveal) {
    if (Native.has(reveal ? 'reveal' : 'open')) return Native.post(reveal ? 'reveal' : 'open', { path });
    try { await api(reveal ? 'reveal' : 'open', { path }); } catch (e) { toast('error', e.message); }
  }
  function openURL(u) {
    if (Native.has('openUrl')) return Native.post('openUrl', { url: u });
    window.open(u, '_blank', 'noopener');
  }
  async function copyText(s) {
    try {
      if (Native.has('copy')) Native.post('copy', { text: s });
      else if (navigator.clipboard && window.isSecureContext) await navigator.clipboard.writeText(s);
      else {
        const ta = document.createElement('textarea');
        ta.value = s; document.body.appendChild(ta); ta.select(); document.execCommand('copy'); ta.remove();
      }
      toast('info', 'Copied');
    } catch (e) { toast('error', 'Couldn’t copy'); }
  }

  // ---------- incoming requests ----------
  function renderRequest() {
    const sheet = $('reqSheet');
    if (sheet.dataset.mode === 'choose' && !$('reqVeil').hidden) return; // chooser is open
    const reqs = [...S.requests.values()].sort((a, b) => a.created - b.created);
    if (!reqs.length) {
      if (sheet.dataset.mode === 'request') closeVeil('reqVeil');
      document.title = 'Flick';
      return;
    }
    const r = reqs[0];
    if (sheet.dataset.mode === 'request' && sheet.dataset.id === r.id && !$('reqVeil').hidden) return;
    sheet.dataset.mode = 'request';
    sheet.dataset.id = r.id;
    const what = r.count ? (r.folders ? plural(r.folders, 'folder') + ', ' : '') + plural(r.count, 'file') : 'A message';
    const more = r.count - (r.names || []).length;
    const low = r.free > 0 && r.total > r.free;
    sheet.innerHTML = `
      <div class="req-from">${glyphFor(r.peerPlatform)}<div><strong id="reqTitle" dir="auto">${esc(r.peerName)}</strong>wants to send you</div></div>
      <div class="req-what">${esc(what)}${r.total ? ' <span class="muted" style="font-weight:600">' + fmtSize(r.total) + '</span>' : ''}</div>
      ${r.text ? `<div class="msg" dir="auto">${esc(r.text)}</div>` : ''}
      ${(r.names || []).length ? `<ul class="req-names">${r.names.map((n) => `<li dir="ltr">${n.split('/').map((x) => `<bdi>${esc(x)}</bdi>`).join('/')}</li>`).join('')}${more > 0 ? `<li class="muted">and ${more} more</li>` : ''}</ul>` : ''}
      ${low ? `<p class="warn">Needs ${fmtSize(r.total)}, but only ${fmtSize(r.free)} is free on this device.</p>` : ''}
      <label class="check-row"><input type="checkbox" id="reqTrust"${r.trusted ? ' checked' : ''}> Always accept from ${esc(r.peerName)}</label>
      ${reqs.length > 1 ? `<p class="queue-note">${plural(reqs.length - 1, 'more request')} waiting</p>` : ''}
      <div class="sheet-actions"><button class="btn" id="reqDecline">Decline</button><button class="btn accept" id="reqAccept">Accept</button></div>`;
    openVeil('reqVeil');
    setTimeout(() => { const b = $('reqAccept'); if (b) b.focus(); }, 30);
    document.title = '(' + reqs.length + ') Incoming — Flick';
  }
  $('reqSheet').addEventListener('click', async (e) => {
    const sheet = $('reqSheet');
    if (sheet.dataset.mode === 'choose') {
      const b = e.target.closest('[data-pick]');
      if (!b) return;
      sheet.dataset.mode = '';
      closeVeil('reqVeil');
      const m = b.dataset.pick;
      if (m === 'cancel') { S.pendingTarget = null; renderRequest(); return; }
      if (m === 'text') { $('addText').onclick(); return; }
      pick(m);
      renderRequest();
      return;
    }
    const id = sheet.dataset.id;
    if (e.target.id === 'reqAccept') {
      const trust = $('reqTrust') && $('reqTrust').checked;
      S.requests.delete(id); sheet.dataset.mode = ''; closeVeil('reqVeil');
      try { await api('request/accept', { id, trust }); showTab('activity'); } catch (err) { toast('error', err.message); }
      renderRequest();
    } else if (e.target.id === 'reqDecline') {
      S.requests.delete(id); sheet.dataset.mode = ''; closeVeil('reqVeil');
      api('request/decline', { id }).catch(() => {});
      renderRequest();
    }
  });
  function attention() {
    if (document.hidden && Native.has('notify')) Native.post('notify', {});
    try { if (document.hidden && window.Notification && Notification.permission === 'granted') new Notification('Flick', { body: 'Someone wants to send you something', icon: 'icon.svg' }); } catch (e) { /* ignore */ }
  }

  // ---------- settings ----------
  $('settingsBtn').onclick = () => { renderSettings(); openVeil('setVeil'); };
  $('meBtn').onclick = $('settingsBtn').onclick;

  function sw(id, on) { return `<label class="switch"><input type="checkbox" id="${id}"${on ? ' checked' : ''}><i></i></label>`; }
  function renderSettings() {
    const s = S.settings, me = S.me || {};
    const mine = S.peers.filter((p) => p.trusted);
    const addr = S.ips.map((ip) => ip + (S.port !== 48555 ? ':' + S.port : '')).join(', ');
    $('setSheet').innerHTML = `
      <h3 id="setTitle">Settings</h3>
      <div class="set-group">
        <label class="lbl" for="setName">This device's name</label>
        <input class="field" id="setName" value="${esc(s.name)}" maxlength="40" style="margin-top:6px">
        <div class="set-row"><div><div class="lbl">Visible to nearby devices</div><div class="sub">Turn off to hide from everyone except your devices.</div></div>${sw('setDisc', s.discoverable !== false)}</div>
        <div class="set-row"><div><div class="sub">Address: ${esc(addr || 'not connected to a network')}</div></div></div>
      </div>
      <div class="set-group">
        <div class="set-row"><div><div class="lbl">Received files go to</div><div class="sub" dir="auto">${esc(s.downloadDir)}</div></div>
          ${S.desktop ? '<button class="btn" id="setDir">Change</button>' : ''}${canReveal() ? '<button class="btn ghost" id="setShowDir">Open</button>' : ''}</div>
      </div>
      <div class="set-group">
        <div class="set-row"><div><div class="lbl">Accept automatically from my devices</div><div class="sub">Devices you chose “Always accept” for. Everyone else has to be approved.</div></div>${sw('setAuto', s.autoAcceptTrusted)}</div>
        ${mine.length ? `<ul class="mini-list">${mine.map((p) => `<li>${glyphFor(p.platform)}<span class="nm" dir="auto">${esc(p.name)}</span><button class="btn ghost" data-untrust="${esc(p.id)}">Remove</button></li>`).join('')}</ul>` : '<p class="sub muted" style="margin:4px 0 0">None yet.</p>'}
        <div style="margin-top:10px"><button class="btn" id="setAdd">Add a device by address</button></div>
      </div>
      ${S.desktop && !Native.any ? `<div class="set-group"><div class="set-row"><div><div class="lbl">Keep receiving after the window is closed</div><div class="sub">Open Flick again to bring the window back.</div></div>${sw('setKeep', s.keepRunning)}</div></div>` : ''}
      <div class="set-group">
        <div class="set-row"><div class="lbl">Appearance</div>
          <div class="seg" role="group" aria-label="Appearance">${['auto', 'light', 'dark'].map((v) => `<button data-theme="${v}" aria-pressed="${(s.theme || 'auto') === v}">${v === 'auto' ? 'Auto' : v === 'light' ? 'Light' : 'Dark'}</button>`).join('')}</div></div>
      </div>
      <div class="set-group">
        <details><summary class="lbl">Send-by-code servers</summary>
          <p class="sub">Codes use the free, open magic‑wormhole network. Leave blank for the defaults.</p>
          <input class="field" id="setRdv" placeholder="ws://relay.magic-wormhole.io:4000/v1" value="${esc(s.rendezvousUrl || '')}" style="margin-top:6px">
          <input class="field" id="setRelay" placeholder="transit.magic-wormhole.io:4001" value="${esc(s.transitRelay || '')}" style="margin-top:8px">
        </details>
      </div>
      ${S.portable ? `<p class="about">Portable: settings and trusted devices are kept next to the app, in <span dir="auto">${esc(S.dataPath)}</span>. On a USB drive, quit Flick before you unplug it.</p>`
        : S.platform === 'windows' && !S.installed ? `<p class="about">Flick can’t write to the folder it’s in, so settings are kept in <span dir="auto">${esc(S.dataPath)}</span>. Move Flick to another folder to make it portable.</p>` : ''}
      <p class="about">Flick ${esc(me.version || '')}. Device ID ${esc((me.id || '').slice(0, 8))}. Direct transfers are encrypted (TLS 1.3, each device has its own key); code transfers are end‑to‑end encrypted.</p>
      <div class="sheet-actions">${S.desktop && !Native.any ? '<button class="btn danger" id="setQuit">Quit Flick</button>' : ''}<button class="btn primary" id="setDone">Done</button></div>`;
  }
  function saveSettings(partial) { api('settings', { settings: partial }).then((s) => { S.settings = s; applyTheme(); renderMe(); }).catch((e) => toast('error', e.message)); }
  $('setSheet').addEventListener('change', (e) => {
    const id = e.target.id;
    if (id === 'setName') saveSettings({ name: e.target.value });
    else if (id === 'setDisc') saveSettings({ discoverable: e.target.checked });
    else if (id === 'setAuto') saveSettings({ autoAcceptTrusted: e.target.checked });
    else if (id === 'setKeep') saveSettings({ keepRunning: e.target.checked });
    else if (id === 'setRdv') saveSettings({ rendezvousUrl: e.target.value });
    else if (id === 'setRelay') saveSettings({ transitRelay: e.target.value });
  });
  $('setSheet').addEventListener('click', async (e) => {
    const b = e.target.closest('button');
    if (!b) return;
    if (b.id === 'setDone') return closeVeil('setVeil');
    if (b.id === 'setQuit') { await api('quit', {}).catch(() => {}); document.body.innerHTML = '<p style="font:500 18px system-ui;padding:40px">Flick has quit. You can close this window.</p>'; return; }
    if (b.id === 'setAdd') { closeVeil('setVeil'); return openVeil('addVeil'); }
    if (b.id === 'setShowDir') return openPath(S.settings.downloadDir, false);
    if (b.id === 'setDir') {
      try { const s = await api('settings/download-dir', {}); S.settings = s; renderSettings(); } catch (err) { /* cancelled */ }
      return;
    }
    if (b.dataset.theme) { saveSettings({ theme: b.dataset.theme }); S.settings.theme = b.dataset.theme; applyTheme(); renderSettings(); return; }
    if (b.dataset.untrust) { await api('peer/trust', { id: b.dataset.untrust, trusted: false }).catch(() => {}); setTimeout(renderSettings, 150); }
  });

  // add by address
  $('addCancel').onclick = () => closeVeil('addVeil');
  $('addGo').onclick = async () => {
    const v = $('addAddr').value.trim();
    if (!v) return $('addAddr').focus();
    $('addGo').disabled = true;
    try {
      const info = await api('peer/add', { address: v });
      closeVeil('addVeil'); $('addAddr').value = '';
      toast('ok', 'Added ' + info.name);
    } catch (e) { toast('error', e.message); }
    $('addGo').disabled = false;
  };
  $('addAddr').addEventListener('keydown', (e) => { if (e.key === 'Enter') $('addGo').click(); });

  // ---------- sheets ----------
  function openVeil(id) { $(id).hidden = false; }
  function closeVeil(id) { $(id).hidden = true; if (id === 'reqVeil') { $('reqSheet').dataset.mode = ''; } }
  document.querySelectorAll('.veil').forEach((v) => v.addEventListener('mousedown', (e) => {
    if (e.target !== v) return;
    if (v.id === 'reqVeil' && $('reqSheet').dataset.mode === 'request') return; // must answer
    if (v.id === 'reqVeil') S.pendingTarget = null;
    closeVeil(v.id);
    if (v.id === 'reqVeil') renderRequest();
  }));
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape') return;
    for (const id of ['msgVeil', 'addVeil', 'setVeil']) if (!$(id).hidden) return closeVeil(id);
    if (!$('reqVeil').hidden && $('reqSheet').dataset.mode === 'choose') { S.pendingTarget = null; closeVeil('reqVeil'); renderRequest(); }
  });

  // ---------- tabs (phones) ----------
  function showTab(name) {
    document.body.dataset.tab = name;
    $('tabSend').setAttribute('aria-selected', name === 'send');
    $('tabActivity').setAttribute('aria-selected', name === 'activity');
  }
  $('tabSend').onclick = () => showTab('send');
  $('tabActivity').onclick = () => showTab('activity');

  // ---------- toasts ----------
  function toast(level, msg) {
    if (!msg) return;
    const el = document.createElement('div');
    el.className = 'toast ' + (level || 'info');
    el.textContent = msg;
    $('toasts').appendChild(el);
    setTimeout(() => el.remove(), level === 'error' ? 6000 : 3500);
    while ($('toasts').children.length > 3) $('toasts').firstChild.remove();
  }

  // relative times refresh
  setInterval(() => { if (!document.hidden) document.querySelectorAll('.tr').forEach((li) => { const t = S.transfers.get(li.dataset.id); if (t && !isLive(t)) { const w = li.querySelector('.when'); if (w) w.textContent = ago(t.finished || t.started); } }); }, 30000);
  document.addEventListener('visibilitychange', () => { if (!document.hidden && !S.connected) connect(true); });

  renderSelection();
  connect();
})();
