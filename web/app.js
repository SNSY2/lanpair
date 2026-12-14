'use strict';
const $ = id => document.getElementById(id);
const make = (tag, cls, text) => {
  const el = document.createElement(tag);
  if (cls) el.className = cls;
  if (text != null) el.textContent = text;
  return el;
};
const icon = name => {
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  const ref = document.createElementNS(ns, 'use');
  ref.setAttribute('href', '#' + name);
  svg.setAttribute('class', 'symbol');
  svg.setAttribute('aria-hidden', 'true');
  svg.append(ref);
  return svg;
};
let epoch = '', role = '', cursor = 0, addresses = [], rawCode = '';
let timer, notification, pending, xhr, dragTimer, userToggledRail = false, lastWaiting = null, syncSeq = 0;
let queue = [], uploadTotal = 0, uploadDone = 0;
let updateData = null, isRestarting = false, peerConnected = false;

function toast(text) {
  $('toast').textContent = text;
  $('toast').hidden = false;
  clearTimeout(notification);
  notification = setTimeout(() => { $('toast').hidden = true; }, 3500);
}
function statusText(label, cls = '') {
  $('status').textContent = label;
  $('status').className = cls ? 'statusPill ' + cls : 'statusPill';
}
function size(n) {
  if (n < 1024) return n + ' B';
  const i = Math.min(3, Math.floor(Math.log(n) / Math.log(1024)));
  return +(n / 1024 ** i).toFixed(2) + ' ' + ['B', 'KB', 'MB', 'GB'][i];
}
function fileIconName(name) {
  const ext = (name.split('.').pop() || '').toLowerCase();
  if (['png', 'jpg', 'jpeg', 'gif', 'webp', 'bmp', 'svg', 'avif', 'ico'].includes(ext)) return 'image';
  if (['zip', 'rar', '7z', 'tar', 'gz', 'bz2', 'xz', 'tgz'].includes(ext)) return 'archive';
  return 'file';
}
function headers() {
  return { 'X-LanPair': '1', 'X-Session': epoch };
}
async function api(path, body) {
  let response;
  try {
    response = await fetch('/api/' + path, {
      method: body === undefined ? 'GET' : 'POST',
      body,
      headers: headers(),
      signal: AbortSignal.timeout(8000)
    });
  } catch {
    throw new Error('无法连接主机，请检查网络和主机程序');
  }
  if (!response.ok) {
    const err = new Error((await response.text()).trim() || '请求失败');
    err.status = response.status;
    throw err;
  }
  if (response.headers.get('content-type')?.startsWith('application/json')) return response.json();
}
function flashCopied(btn) {
  if (!btn) return;
  const use = btn.querySelector('use');
  const label = btn.querySelector('span');
  clearTimeout(btn._copyTimer);
  btn.classList.add('copied');
  if (use) use.setAttribute('href', '#check');
  if (label) label.textContent = '已复制';
  btn._copyTimer = setTimeout(() => {
    btn.classList.remove('copied');
    if (use) use.setAttribute('href', '#copy');
    if (label) label.textContent = '复制';
  }, 1600);
}
async function copyText(value, btn, msg = '已复制') {
  try {
    if (navigator.clipboard) await navigator.clipboard.writeText(value);
    else {
      const input = make('textarea', 'copyBuffer');
      input.value = value;
      document.body.append(input);
      input.select();
      const ok = document.execCommand('copy');
      input.remove();
      if (!ok) throw new Error();
    }
    flashCopied(btn);
    toast(msg);
  } catch {
    toast('复制失败，请选中文字后手动复制');
  }
}
function copyButton(value, label = '复制') {
  const b = make('button', 'iconBtn');
  b.type = 'button';
  b.title = label;
  b.setAttribute('aria-label', label);
  b.append(icon('copy'));
  b.onclick = () => copyText(value, b);
  return b;
}
function setRailCollapsed(collapsed) {
  $('rail').classList.toggle('collapsed', collapsed);
  $('toggleSide').setAttribute('aria-expanded', String(!collapsed));
}
function drawAddresses(list, names) {
  addresses = list;
  $('addresses').replaceChildren();
  $('directions').textContent = !list.length
    ? '未找到局域网地址，请连接 Wi-Fi 或网线后重启程序。'
    : list.length > 1
      ? '在另一台电脑的浏览器打开其中一个地址，再输入配对码。'
      : '在另一台电脑的浏览器打开下方地址，输入配对码。';
  const more = make('details');
  more.append(make('summary', '', '其他网卡地址（' + (list.length - 1) + '）'));
  for (const [i, addr] of list.entries()) {
    const item = make('div', 'addressItem');
    if (list.length > 1 && names) {
      const adapter = names[new URL(addr).hostname];
      if (adapter) item.append(make('small', 'networkName', adapter));
    }
    const row = make('div', 'address');
    row.append(make('span', 'mono', addr), copyButton(addr, '复制地址'));
    item.append(row);
    const parent = i === 0 ? $('addresses') : more;
    parent.append(item);
  }
  if (list.length > 1) $('addresses').append(more);
}
function appendEntry(item) {
  const mine = item.from === role;
  const el = make('article', mine ? 'entry mine' : 'entry');
  const time = new Date(item.at).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false });
  const meta = make('div', 'meta');
  meta.append(make('span', '', mine ? '我' : '对方'), make('time', 'mono', time));
  const content = make('div', 'content');
  if (item.name) {
    content.classList.add('file');
    const badge = make('div', 'fileBadge');
    badge.append(icon(fileIconName(item.name)));
    const detail = make('div', 'fileMeta');
    detail.append(make('strong', '', item.name), make('small', 'mono', size(item.size)));
    const a = make('a', 'fileDownload');
    a.href = '/file/' + item.id;
    a.download = item.name;
    a.append(icon('download'), '下载');
    content.append(badge, detail, a);
  } else {
    content.append(make('span', 'text', item.text), copyButton(item.text, '复制文字'));
  }
  el.append(meta, content);
  $('feed').append(el);
}
function resizeComposer() {
  const ta = $('message');
  if (!ta.value) {
    ta.style.height = '';
    return;
  }
  ta.style.height = '0';
  ta.style.height = Math.min(150, Math.max(44, ta.scrollHeight)) + 'px';
}
function renderUpdate(u) {
  updateData = u || null;
  if (!u || role !== 'host') {
    $('updateBadge').hidden = true;
    $('aboutBar').hidden = true;
    return;
  }
  $('aboutBar').hidden = false;
  $('appVer').textContent = 'v' + u.current;
  $('verCur').textContent = 'v' + u.current;
  $('verNew').textContent = u.latest ? 'v' + u.latest : 'v' + u.current;
  $('manualDownload').href = u.releaseUrl || 'https://github.com/SNSY2/lanpair/releases/latest';

  const st = u.state || 'idle';
  if (st === 'restarting') {
    isRestarting = true;
    statusText('正在重启', 'on');
  }

  const badgeVisible = st === 'available' || st === 'downloading' || st === 'restarting';
  $('updateBadge').hidden = !badgeVisible;
  if (st === 'available') $('updateBadgeText').textContent = 'v' + u.latest + ' 可更新';
  else if (st === 'downloading') $('updateBadgeText').textContent = '正在更新 ' + (u.progress || 0) + '%';
  else if (st === 'restarting') $('updateBadgeText').textContent = '正在重启…';

  $('checkUpdate').disabled = st === 'checking' || st === 'downloading' || st === 'restarting';
  $('checkUpdate').textContent = st === 'checking' ? '检查中…' : '检查更新';

  const statusEl = $('aboutStatus');
  statusEl.classList.toggle('err', st === 'error');
  if (st === 'latest') statusEl.textContent = '已是最新版本';
  else if (st === 'available') statusEl.textContent = '发现新版本 v' + u.latest;
  else if (st === 'downloading') statusEl.textContent = '正在下载更新 ' + (u.progress || 0) + '%';
  else if (st === 'restarting') statusEl.textContent = '升级完成，正在重启…';
  else if (st === 'error') statusEl.textContent = u.error || '检查更新失败';
  else statusEl.textContent = '';

  $('updateNotes').textContent = u.notes || '';
  $('updateNotes').hidden = !u.notes;
  $('updateWarn').hidden = !(cursor > 0 || peerConnected);

  const inProgress = st === 'downloading' || st === 'restarting';
  $('updateProgWrap').hidden = !inProgress;
  if (inProgress) {
    $('updateProgress').value = st === 'restarting' ? 100 : (u.progress || 0);
    $('updatePct').textContent = (st === 'restarting' ? 100 : (u.progress || 0)) + '%';
    $('updateProgLabel').textContent = st === 'restarting'
      ? '升级完成，正在自动重启新版程序…（新页面将自动打开）'
      : '正在下载并校验安装包…';
  }
  $('updateError').textContent = st === 'error' ? (u.error || '更新失败') : '';
  const btn = $('applyUpdate');
  btn.disabled = st !== 'available' && !(st === 'error' && u.latest);
  btn.querySelector('span').textContent = st === 'downloading'
    ? '下载中…'
    : st === 'restarting'
      ? '正在重启…'
      : st === 'error'
        ? '重试升级'
        : '立即升级并重启';
}
function clearLocal() {
  epoch = '';
  role = '';
  cursor = 0;
  rawCode = '';
  lastWaiting = null;
  userToggledRail = false;
  peerConnected = false;
  queue.length = 0;
  uploadTotal = 0;
  uploadDone = 0;
  xhr?.abort();
  $('message').value = '';
  resizeComposer();
  $('send').disabled = true;
  $('feed').replaceChildren();
  $('count').textContent = '0 条';
  $('empty').hidden = false;
  $('finder').close();
  $('updateBox').close();
  renderUpdate(null);
}
function login(message = '') {
  syncSeq++;
  clearTimeout(timer);
  clearLocal();
  $('workspace').hidden = $('boot').hidden = true;
  $('login').hidden = false;
  $('loginError').textContent = message;
  $('target').textContent = location.host;
  $('switchForm').hidden = true;
  $('switchError').textContent = '';
  $('switchAddr').value = '';
  $('pin').value = '';
  $('pin').focus();
  statusText('等待配对');
}
function render(v) {
  const fresh = v.epoch !== epoch;
  if (fresh) clearLocal();
  role = v.role;
  epoch = v.epoch;
  const host = role === 'host';
  const waiting = host && !v.peer;
  peerConnected = !waiting;
  $('boot').hidden = $('login').hidden = true;
  $('workspace').hidden = false;
  $('role').textContent = host ? '主机' : '加入方';
  $('sideTitle').textContent = waiting ? '连接设备' : '已连接';
  $('waiting').hidden = !waiting;
  $('connected').hidden = waiting;
  $('reset').hidden = !host;
  $('leave').hidden = host;
  $('reset').classList.toggle('danger', !waiting || !!(v.items.length || cursor));
  $('reset').querySelector('span').textContent = waiting
    ? (v.items.length || cursor ? '清空记录并换码' : '更换配对码')
    : '断开并重新配对';

  if (waiting) {
    const list = v.addresses || [];
    if (fresh || String(list) !== String(addresses)) drawAddresses(list, v.names);
    rawCode = v.code || '';
    const formatted = rawCode.slice(0, 3) + ' ' + rawCode.slice(3);
    $('code').textContent = formatted;
    $('mobileSummary').textContent = '码 ' + formatted;
    statusText('等待配对');
    if (!fresh && lastWaiting === false) toast('对方已断开连接，配对码已更新');
  } else {
    $('finder').close();
    rawCode = '';
    $('code').textContent = '';
    $('peer').textContent = v.peer;
    $('peerState').textContent = host ? '已连接设备' : '已配对主机';
    $('mobileSummary').textContent = v.peer;
    $('usage').value = v.used;
    $('size').textContent = size(v.used) + ' / 8 GB';
    statusText(v.online ? '已连接' : '对方页面离线', v.online ? 'on' : 'off');
  }

  if (lastWaiting !== waiting) {
    lastWaiting = waiting;
    if (!userToggledRail) setRailCollapsed(!waiting);
  }

  $('emptyText').textContent = !waiting
    ? '拖入文件、点击下方按钮选择文件，或在底部发送文字。'
    : addresses.length
      ? '也可以先发送文字或文件，配对后对方就能立即看到。'
      : '请先联网并重启程序。重启后，当前记录会清空。';

  if (v.items?.length) {
    const list = $('scroll');
    const follow = fresh || list.scrollHeight - list.scrollTop - list.clientHeight < 80 || v.items.at(-1).from === role;
    for (const item of v.items) appendEntry(item);
    cursor = v.offset + v.items.length;
    $('empty').hidden = true;
    $('count').textContent = cursor + ' 条';
    if (follow) list.scrollTop = list.scrollHeight;
  }
  renderUpdate(v.update);
}
async function sync() {
  if (pending) await pending;
  if (pending) return;
  clearTimeout(timer);
  const mySeq = syncSeq;
  pending = api('state?after=' + cursor + '&epoch=' + epoch).then(v => {
    if (mySeq === syncSeq) render(v);
  }).catch(err => {
    if (mySeq !== syncSeq) return;
    if (isRestarting) {
      statusText('已升级重启', 'on');
      $('updateProgLabel').textContent = '新版本已启动，请切换到新打开的浏览器标签页，当前页面可直接关闭。';
      return;
    }
    if (err.status === 401) login(epoch ? '上次连接已结束，请输入新的配对码' : '');
    else {
      statusText('正在重连', 'off');
      $('bootText').textContent = err.message + '，正在重试…';
    }
  }).finally(() => {
    pending = null;
    if (mySeq === syncSeq && $('login').hidden && !isRestarting) {
      const fast = updateData && (updateData.state === 'downloading' || updateData.state === 'restarting');
      timer = setTimeout(sync, fast ? 400 : (document.hidden ? 3500 : 1000));
    }
  });
  return pending;
}
async function start() {
  const key = location.hash.slice(1);
  if (key) {
    history.replaceState(null, '', location.pathname);
    try { await api('join', key); }
    catch (err) { login(err.message); return; }
  }
  await sync();
}

$('toggleSide').onclick = () => {
  userToggledRail = true;
  setRailCollapsed(!$('rail').classList.contains('collapsed'));
};
$('copyCode').onclick = () => {
  if (rawCode) copyText(rawCode, $('copyCode'), '已复制配对码');
};
$('pin').oninput = () => {
  const digits = $('pin').value.replace(/\D/g, '').slice(0, 6);
  $('pin').value = digits.length > 3 ? digits.slice(0, 3) + ' ' + digits.slice(3) : digits;
  if ($('loginError').textContent) $('loginError').textContent = '';
};
$('pair').onsubmit = async e => {
  e.preventDefault();
  const code = $('pin').value.replace(/\s/g, '');
  if (!/^[0-9]{6}$/.test(code)) { $('loginError').textContent = '请输入 6 位数字'; return; }
  $('join').disabled = true;
  try {
    await api('join', code);
    $('login').hidden = true;
    $('boot').hidden = false;
    await sync();
  } catch (err) {
    $('loginError').textContent = err.message;
    $('pin').select();
  } finally {
    $('join').disabled = false;
  }
};
$('reset').onclick = async () => {
  if (!confirm('更换配对码会断开对方，清空本次文字和临时文件。已下载的文件会保留。确定继续吗？')) return;
  try { await api('reset', ''); await sync(); }
  catch (err) { toast(err.message); }
};
$('leave').onclick = async () => {
  const msg = xhr
    ? '当前有文件正在发送，断开会中断传输。确定断开连接吗？'
    : '确定断开与当前主机的连接吗？主机上已收到的记录会保留。';
  if (!confirm(msg)) return;
  $('leave').disabled = true;
  queue.length = 0;
  xhr?.abort();
  try {
    await api('leave', '');
  } catch {
    // Host may already be offline; still exit locally so the guest isn't trapped.
  } finally {
    $('leave').disabled = false;
  }
  login();
  toast('已断开连接');
};
$('message').oninput = () => {
  $('send').disabled = !$('message').value.trim();
  resizeComposer();
};
$('message').onkeydown = e => {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && e.keyCode !== 229) {
    e.preventDefault();
    if (!$('send').disabled) $('composer').requestSubmit();
  }
};
$('composer').onsubmit = async e => {
  e.preventDefault();
  const value = $('message').value;
  if (!value.trim() || $('send').disabled) return;
  $('send').disabled = true;
  try {
    await api('message', value);
    if ($('message').value === value) {
      $('message').value = '';
      resizeComposer();
    }
    await sync();
  } catch (err) {
    toast(err.message);
  } finally {
    $('message').oninput();
  }
};
function updateUploadQueueBadge() {
  if (uploadTotal > 1) {
    $('queueInfo').textContent = (uploadDone + 1) + '/' + uploadTotal;
    $('queueInfo').hidden = false;
  } else {
    $('queueInfo').hidden = true;
  }
}
function upload(file) {
  return new Promise((resolve, reject) => {
    const request = xhr = new XMLHttpRequest();
    request.open('POST', '/api/file?name=' + encodeURIComponent(file.name));
    for (const [key, value] of Object.entries(headers())) request.setRequestHeader(key, value);
    $('filename').textContent = file.name;
    updateUploadQueueBadge();
    $('upload').hidden = false;
    $('progress').value = 0;
    $('percent').textContent = '0%';
    request.upload.onprogress = e => {
      if (!e.lengthComputable) return;
      const progress = Math.floor(e.loaded / Math.max(1, e.total) * 100);
      $('progress').value = progress;
      $('percent').textContent = progress + '%';
    };
    request.onload = () => request.status === 200 ? resolve() : reject(new Error(request.responseText.trim() || '发送失败'));
    request.onerror = () => reject(new Error('发送中断，请检查主机和网络'));
    request.onabort = () => reject(new Error('已取消发送'));
    request.send(file);
  });
}
async function enqueue(files) {
  if (!epoch || !files.length) return;
  queue.push(...files);
  uploadTotal += files.length;
  updateUploadQueueBadge();
  if (xhr) return;
  const session = epoch;
  $('choose').disabled = true;
  $('emptyChoose').disabled = true;
  try {
    while (queue.length && epoch === session) {
      const next = queue.shift();
      await upload(next);
      uploadDone++;
      await sync();
    }
  } catch (err) {
    toast(err.message + (queue.length ? '，还有 ' + queue.length + ' 个文件未发送' : ''));
    queue.length = 0;
  } finally {
    xhr = null;
    uploadTotal = 0;
    uploadDone = 0;
    $('upload').hidden = true;
    $('queueInfo').hidden = true;
    $('choose').disabled = false;
    $('emptyChoose').disabled = false;
  }
}
$('choose').onclick = () => $('files').click();
$('emptyChoose').onclick = () => $('files').click();
$('files').onchange = () => { enqueue([...$('files').files]); $('files').value = ''; };
$('cancel').onclick = () => { queue.length = 0; xhr?.abort(); };
window.addEventListener('paste', e => {
  if (epoch && e.clipboardData?.files.length) {
    e.preventDefault();
    enqueue([...e.clipboardData.files]);
  }
});
window.addEventListener('dragover', e => {
  if (!e.dataTransfer.types.includes('Files')) return;
  e.preventDefault();
  if (!epoch) return;
  $('drop').hidden = false;
  clearTimeout(dragTimer);
  dragTimer = setTimeout(() => { $('drop').hidden = true; }, 250);
});
window.addEventListener('drop', e => {
  e.preventDefault();
  $('drop').hidden = true;
  if ([...e.dataTransfer.items].some(item => item.webkitGetAsEntry?.()?.isDirectory)) return toast('请将文件夹压缩后再发送');
  enqueue([...e.dataTransfer.files]);
});
function visit(url) {
  if (addresses.includes(url)) { $('addrError').textContent = '这是本机的地址，请输入另一台电脑的地址'; return; }
  if ((cursor || xhr) && !confirm('即将打开对方的配对页。本机的记录不会带过去，未完成的发送会中断。继续吗？')) return;
  location.assign(url);
}
async function findPeers() {
  $('results').textContent = '正在查找同一局域网中的电脑…';
  $('refresh').disabled = true;
  try {
    const list = await api('discover', '');
    $('results').textContent = list?.length ? '' : '没有找到可用设备，可以手动输入地址。';
    for (const url of list || []) {
      const button = make('button', 'btnOutline fullWidth', url);
      button.type = 'button';
      button.prepend(icon('monitor'));
      button.onclick = () => visit(url);
      $('results').append(button);
    }
  } catch (err) {
    $('results').textContent = err.message;
  } finally {
    $('refresh').disabled = false;
  }
}
function parseLanAddress(raw) {
  const match = raw.trim().match(/^(?:http:\/\/)?(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})(?::(\d{1,5}))?\/?$/i);
  if (!match) return '';
  const ip = match[1].split('.').map(Number);
  const port = Number(match[2] || 8731);
  const lan = ip[0] === 10 || ip[0] === 172 && ip[1] >= 16 && ip[1] <= 31 || ip[0] === 192 && ip[1] === 168;
  return lan && ip.every(n => n <= 255) && port > 0 && port <= 65535 ? 'http://' + ip.join('.') + ':' + port : '';
}
$('manual').onsubmit = e => {
  e.preventDefault();
  const url = parseLanAddress($('address').value);
  if (url) return visit(url);
  $('addrError').textContent = '请填写主机显示的局域网地址和端口';
};
$('switchHost').onclick = () => {
  const opening = $('switchForm').hidden;
  $('switchForm').hidden = !opening;
  $('switchError').textContent = '';
  if (opening) {
    $('switchAddr').value = location.host;
    $('switchAddr').focus();
    $('switchAddr').select();
  }
};
$('switchForm').onsubmit = e => {
  e.preventDefault();
  const url = parseLanAddress($('switchAddr').value);
  if (!url) {
    $('switchError').textContent = '请填写有效的局域网地址和端口（如 192.168.1.8:8731）';
    return;
  }
  location.assign(url);
};
$('find').onclick = () => {
  $('addrError').textContent = '';
  $('finder').showModal();
  findPeers();
};
$('refresh').onclick = findPeers;
$('showHelp').onclick = () => $('helpBox').showModal();
$('updateBadge').onclick = () => $('updateBox').showModal();
$('checkUpdate').onclick = async () => {
  $('checkUpdate').disabled = true;
  $('checkUpdate').textContent = '检查中…';
  $('aboutStatus').textContent = '';
  try {
    const info = await api('update/check', '');
    renderUpdate(info);
    if (info?.state === 'available') {
      $('helpBox').close();
      $('updateBox').showModal();
    } else if (info?.state === 'latest') {
      toast('当前已是最新版本 v' + info.current);
    }
  } catch (err) {
    $('aboutStatus').className = 'aboutStatus err';
    $('aboutStatus').textContent = err.message;
  } finally {
    if (updateData) renderUpdate(updateData);
    else {
      $('checkUpdate').disabled = false;
      $('checkUpdate').textContent = '检查更新';
    }
  }
};
$('applyUpdate').onclick = async () => {
  if ((cursor > 0 || peerConnected) && !confirm('升级会重启主机程序并清空当前记录和临时文件，已下载的副本会保留。确定现在升级吗？')) return;
  $('applyUpdate').disabled = true;
  try {
    const info = await api('update/apply', '');
    renderUpdate(info);
    sync();
  } catch (err) {
    $('updateError').textContent = err.message;
    $('applyUpdate').disabled = false;
  }
};
document.querySelectorAll('.close').forEach(b => { b.onclick = () => b.closest('dialog').close(); });
document.querySelectorAll('dialog').forEach(d => {
  d.addEventListener('click', e => {
    if (e.target === d) d.close();
  });
});
document.addEventListener('visibilitychange', () => { if (epoch && !document.hidden) sync(); });
start();
