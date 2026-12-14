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
let epoch = '', role = '', cursor = 0, addresses = [];
let timer, notification, pending, xhr, dragTimer;
let queue = [];
function toast(text) {
  $('toast').textContent = text;
  $('toast').hidden = false;
  clearTimeout(notification);
  notification = setTimeout(() => $('toast').hidden = true, 4000);
}
function statusText(label, cls='') {
  $('status').textContent = label;
  $('status').className = cls;
}
function size(n) {
  if (n < 1024) return n + ' B';
  const i = Math.min(3, Math.floor(Math.log(n)/Math.log(1024)));
  return +(n / 1024**i).toFixed(2) + ' ' + ['B','KB','MB','GB'][i];
}
function headers() {
  return {'X-LanPair':'1','X-Session':epoch};
}
async function api(path, body) {
  let response;
  try {
    response = await fetch('/api/'+path, {method:body===undefined?'GET':'POST',body,headers:headers(),signal:AbortSignal.timeout(8000)});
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
async function copyText(value) {
  try {
    if (navigator.clipboard) await navigator.clipboard.writeText(value);
    else {
      const input = make('textarea','copyBuffer');
      input.value = value;
      document.body.append(input);
      input.select();
      const ok = document.execCommand('copy');
      input.remove();
      if (!ok) throw new Error();
    }
    toast('已复制');
  } catch {toast('复制失败，请选中文字后手动复制');}
}
function copyButton(value) {
  const b = make('button','icon');
  b.title='复制';
  b.setAttribute('aria-label','复制');
  b.append(icon('copy'));
  b.onclick=()=>copyText(value);
  return b;
}
function drawAddresses(list,names) {
  addresses = list;
  $('addresses').replaceChildren();
  $('directions').textContent = !list.length ? '未找到局域网地址，请连接 Wi-Fi 或网线后重启程序。' :
    list.length>1 ? '在另一台电脑的浏览器打开其中一个地址，再输入配对码。' : '在另一台电脑的浏览器打开下方地址，输入配对码。';
  const more=make('details');
  more.append(make('summary','','其他地址（'+(list.length-1)+'）'));
  for (const [i,addr] of list.entries()) {
    const row = make('div','address');
    row.append(make('span','mono',addr),copyButton(addr));
    const parent=i===0?$('addresses'):more;
    if (list.length>1 && names) parent.append(make('small','networkName',names[new URL(addr).hostname]));
    parent.append(row);
  }
  if (list.length>1) $('addresses').append(more);
}
function appendEntry(item) {
  const mine = item.from===role;
  const el = make('article',mine?'entry mine':'entry');
  const time = new Date(item.at).toLocaleTimeString('zh-CN',{hour:'2-digit',minute:'2-digit',hour12:false});
  const meta = make('div','meta');
  meta.append(make('span','',mine?'我':'对方'),make('time','',time));
  const content = make('div','content');
  if (item.name) {
    content.classList.add('file');
    const detail = make('div');
    detail.append(make('strong','',item.name),make('small','',size(item.size)));
    const a = make('a');
    a.href = '/file/' + item.id;
    a.download = item.name;
    a.append(icon('download'),'下载');
    content.append(icon('file'),detail,a);
  } else {
    content.append(make('span','text',item.text),copyButton(item.text));
  }
  el.append(meta,content);
  $('feed').append(el);
}
function clearLocal() {
  epoch=''; role=''; cursor=0;
  queue.length=0;
  xhr?.abort();
  $('message').value='';
  $('send').disabled=true;
  $('feed').replaceChildren();
  $('count').textContent='0 条';
  $('empty').hidden=false;
  $('finder').close();
}
function login(message='') {
  clearLocal();
  $('workspace').hidden=$('boot').hidden=true;
  $('login').hidden=false;
  $('loginError').textContent=message;
  $('target').textContent=location.host;
  $('pin').value='';
  $('pin').focus();
  statusText('等待配对');
}
function render(v) {
  const fresh = v.epoch!==epoch;
  if (fresh) clearLocal();
  role=v.role;
  epoch=v.epoch;
  const host=role==='host';
  const waiting=host && !v.peer;
  $('boot').hidden=$('login').hidden=true;
  $('workspace').hidden=false;
  $('role').textContent=host?'主机':'加入方';
  $('sideTitle').textContent=waiting?'连接设备':'连接详情';
  $('waiting').hidden=!waiting;
  $('connected').hidden=waiting;
  $('reset').hidden=!host;
  $('reset').querySelector('span').textContent=waiting?(v.items.length||cursor?'清空记录并换码':'更换配对码'):'断开并重新配对';
  if (waiting) {
    const list=v.addresses||[];
    if (fresh||String(list)!==String(addresses)) drawAddresses(list,v.names);
    $('code').textContent=v.code.slice(0,3)+' '+v.code.slice(3);
    statusText('等待配对');
  } else {
    $('finder').close();
    $('code').textContent='';
    $('peer').textContent=v.peer;
    $('peerState').textContent=host?'对方设备':'已配对的主机';
    $('usage').value=v.used;
    $('size').textContent=size(v.used)+' / 8 GB';
    statusText(v.online?'已连接':'对方页面离线',v.online?'on':'off');
  }
  $('emptyText').textContent=!waiting?'也可以选择文件，或在下方发送文字。':
    addresses.length?'可以先发送文字或文件，配对后对方就能看到。':'请先联网并重启程序。重启后，当前记录会清空。';
  if (!v.items?.length) return;
  const list=$('scroll');
  const follow=fresh || list.scrollHeight-list.scrollTop-list.clientHeight < 80 || v.items.at(-1).from===role;
  for (const item of v.items) appendEntry(item);
  cursor=v.offset+v.items.length;
  $('empty').hidden=true;
  $('count').textContent=cursor+' 条';
  if (follow) list.scrollTop=list.scrollHeight;
}
async function sync() {
  if (pending) await pending;
  if (pending) return;
  clearTimeout(timer);
  pending=api('state?after='+cursor+'&epoch='+epoch).then(render).catch(err=>{
    if (err.status===401) login(epoch?'上次连接已结束，请输入新的配对码':'');
    else {
      statusText('正在重连','off');
      $('boot').textContent=err.message+'，正在重试…';
    }
  }).finally(()=>{
    pending=null;
    if ($('login').hidden) timer=setTimeout(sync,document.hidden?3500:1000);
  });
  return pending;
}
async function start() {
  const key=location.hash.slice(1);
  if (key) {
    history.replaceState(null,'',location.pathname);
    try {await api('join',key);}
    catch (err) {login(err.message);return;}
  }
  await sync();
}
$('pair').onsubmit=async e=>{
  e.preventDefault();
  const code=$('pin').value.replace(/\s/g,'');
  if (!/^[0-9]{6}$/.test(code)) {$('loginError').textContent='请输入 6 位数字';return;}
  $('join').disabled=true;
  try {
    await api('join',code);
    $('login').hidden=true;
    $('boot').hidden=false;
    await sync();
  } catch(err) {$('loginError').textContent=err.message;$('pin').select();}
  finally {$('join').disabled=false;}
};
$('reset').onclick=async()=>{
  if (!confirm('更换配对码会断开对方，清空本次文字和临时文件。已下载的文件会保留。确定继续吗？')) return;
  try {await api('reset','');await sync();}
  catch(err){toast(err.message);}
};
$('message').oninput=()=>$('send').disabled=!$('message').value.trim();
$('message').onkeydown=e=>{
  if (e.key==='Enter'&&!e.shiftKey&&!e.isComposing&&e.keyCode!==229) {
    e.preventDefault();
    if (!$('send').disabled) $('composer').requestSubmit();
  }
};
$('composer').onsubmit=async e=>{
  e.preventDefault();
  const value=$('message').value;
  if (!value.trim()||$('send').disabled) return;
  $('send').disabled=true;
  try {
    await api('message',value);
    if ($('message').value===value) $('message').value='';
    await sync();
  } catch(err){toast(err.message);}
  finally {$('message').oninput();}
};
function upload(file) {
  return new Promise((resolve,reject)=>{
    const request=xhr=new XMLHttpRequest();
    request.open('POST','/api/file?name='+encodeURIComponent(file.name));
    for (const [key,value] of Object.entries(headers())) request.setRequestHeader(key,value);
    $('filename').textContent=file.name;
    $('upload').hidden=false;
    $('progress').value=0;
    $('percent').textContent='0%';
    request.upload.onprogress=e=>{
      if (!e.lengthComputable) return;
      const progress=Math.floor(e.loaded/Math.max(1,e.total)*100);
      $('progress').value=progress;
      $('percent').textContent=progress+'%';
    };
    request.onload=()=>request.status===200?resolve():reject(new Error(request.responseText.trim()||'发送失败'));
    request.onerror=()=>reject(new Error('发送中断，请检查主机和网络'));
    request.onabort=()=>reject(new Error('已取消发送'));
    request.send(file);
  });
}
async function enqueue(files) {
  if (!epoch || !files.length) return;
  queue.push(...files);
  if (xhr) return;
  const session=epoch;
  $('choose').disabled=true;
  try {
    while (queue.length && epoch===session) {
      const next=queue.shift();
      await upload(next);
      await sync();
    }
  } catch(err) {
    toast(err.message+(queue.length?'，还有 '+queue.length+' 个文件未发送':''));
    queue.length=0;
  } finally {
    xhr=null;
    $('upload').hidden=true;
    $('choose').disabled=false;
  }
}
$('choose').onclick=()=>$('files').click();
$('files').onchange=()=>{enqueue([...$('files').files]);$('files').value='';};
$('cancel').onclick=()=>{queue.length=0;xhr?.abort();};
window.addEventListener('paste',e=>{
  if (epoch && e.clipboardData?.files.length) {
    e.preventDefault();
    enqueue([...e.clipboardData.files]);
  }
});
window.addEventListener('dragover',e=>{
  if (!e.dataTransfer.types.includes('Files')) return;
  e.preventDefault();
  if (!epoch) return;
  $('drop').hidden=false;
  clearTimeout(dragTimer);
  dragTimer=setTimeout(()=>$('drop').hidden=true,250);
});
window.addEventListener('drop',e=>{
  e.preventDefault();
  $('drop').hidden=true;
  if ([...e.dataTransfer.items].some(item=>item.webkitGetAsEntry?.()?.isDirectory)) return toast('请将文件夹压缩后再发送');
  enqueue([...e.dataTransfer.files]);
});
function visit(url) {
  if (addresses.includes(url)) {$('addrError').textContent='这是本机的地址，请输入另一台电脑的地址';return;}
  if ((cursor||xhr) && !confirm('即将打开对方的配对页。本机的记录不会带过去，未完成的发送会中断。继续吗？')) return;
  location.assign(url);
}
async function findPeers() {
  $('results').textContent='正在查找同一局域网中的电脑…';
  $('refresh').disabled=true;
  try {
    const list=await api('discover','');
    $('results').textContent=list?.length?'':'没有找到可用设备，可以手动输入地址。';
    for (const url of list||[]) {
      const button=make('button','outline',url);
      button.prepend(icon('monitor'));
      button.onclick=()=>visit(url);
      $('results').append(button);
    }
  } catch(err){$('results').textContent=err.message;}
  finally {$('refresh').disabled=false;}
}
$('manual').onsubmit=e=>{
  e.preventDefault();
  const match=$('address').value.trim().match(/^(?:http:\/\/)?(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})(?::(\d{1,5}))?\/?$/i);
  if (match) {
    const ip=match[1].split('.').map(Number);
    const port=Number(match[2]||8731);
    const lan=ip[0]===10||ip[0]===172&&ip[1]>=16&&ip[1]<=31||ip[0]===192&&ip[1]===168;
    if (lan&&ip.every(n=>n<=255)&&port>0&&port<=65535) return visit('http://'+ip.join('.')+':'+port);
  }
  $('addrError').textContent='请填写主机显示的局域网地址和端口';
};
$('find').onclick=()=>{
  $('addrError').textContent='';
  $('finder').showModal();
  findPeers();
};
$('refresh').onclick=findPeers;
$('showHelp').onclick=()=>$('helpBox').showModal();
document.querySelectorAll('.close').forEach(b=>b.onclick=()=>b.closest('dialog').close());
document.addEventListener('visibilitychange',()=>{if (epoch&&!document.hidden) sync();});
start();
