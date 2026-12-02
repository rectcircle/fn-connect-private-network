import {mountEntrySettings} from './entry-settings.js';
import {ThroughputTimeline} from './throughput.js';
const root=document.getElementById('native-settings');
const $ = id => document.getElementById('settings-'+id);
import translations from './en.json';
import appIcon from './assets/appicon.png';
import template from './settings.html?raw';
import './settings.css';
import {EventsOn,WindowGetSize,WindowSetSize} from '../wailsjs/runtime/runtime';
root.innerHTML=template;
$('about-icon').src=appIcon;
const api=window.go.main.App;
const english = !navigator.language.toLowerCase().startsWith('zh');
const L = text => english ? (translations[text] || text) : text;
document.documentElement.lang = english ? 'en' : 'zh-CN';
$('copy-commit').setAttribute('aria-label',L('复制 Commit'));
root.querySelector('aside').setAttribute('aria-label',L('设置'));
root.querySelector('.help').setAttribute('aria-label',L('说明'));
root.querySelectorAll('[data-i18n]').forEach(node=>{ node.textContent=L(node.textContent); });
const params=new URLSearchParams(),base='';
const standalone=document.documentElement.hasAttribute('data-settings-window');
let previousWindowSize;
let packetStage='',packetFrame=0,packetStarted=0;
let layoutApplied=false,mobile=document.documentElement.dataset.layout==='mobile', dragging=false, state, saving=false, controller, last={}, timeline=new ThroughputTimeline(), selection=[];
const linkName = key => L(key==='ipv6'?'IPv6 直连':key==='fn-connect'?'FN Connect 中继':key==='cloudflare'?'Cloudflare 隧道':key==='cloudflare-http'?'Cloudflare HTTP 裸测试':'局域网');
function notice(text=''){ $('notice').textContent=text;$('notice').hidden=!text;$('dismiss').hidden=!text; }
async function rpc(method,params={}){const reply=await api.Call(method,params);if(reply.error)throw new Error(reply.error.message);return reply.result;}
async function request(path,body,signal){
 if(path==='preferences')return {json:()=>rpc('set-link-settings',body)};
 if(path==='state'){const [settings,status,info]=await Promise.all([rpc('link-settings'),rpc('status'),api.Info()]);return {json:async()=>({settings,status,...info})};}
 if(path==='test'){
  const encoder=new TextEncoder();let unsubscribe;
  const stream=new ReadableStream({start(output){
   unsubscribe=EventsOn('speedtest',event=>output.enqueue(encoder.encode(JSON.stringify(event)+'\n')));
   signal.addEventListener('abort',()=>api.CancelSpeedTest(),{once:true});
   api.StreamSpeedTest(body.link).then(reply=>{unsubscribe();if(reply.error)output.error(new Error(reply.error.message));else output.close();}).catch(error=>{unsubscribe();output.error(error)});
  },cancel(){unsubscribe?.();api.CancelSpeedTest();}});
  return {body:stream};
 }
 throw new Error('Unsupported settings operation');
}

function selectionChanged(){
 const links=['ipv6','fn-connect','cloudflare','cloudflare-http'].filter(key=>$(key==='fn-connect'?'choose-relay':key==='cloudflare-http'?'choose-http':'choose-'+key).checked);
 $('selector').textContent=links.length>1?L('已选择 {0} 条链路').replace('{0}',links.length):links.length?linkName(links[0]):L('选择测试链路');
 $('start').disabled=entryBusy||!!controller||!links.length||!state?.settings.fnId||!!state?.infoOnly;
 return links;
}
function setChoices(open){
 $('choices').hidden=!open;$('selector').setAttribute('aria-expanded',String(open));
 if(open){
  $('choices').classList.remove('above');
  const anchor=$('selector').getBoundingClientRect(),height=$('choices').getBoundingClientRect().height;
  $('choices').classList.toggle('above',anchor.bottom+height+8>window.innerHeight&&anchor.top>height+8);
 }
}
root.addEventListener('scroll',()=>setChoices(false),{passive:true});
window.addEventListener('resize',()=>setChoices(false));
$('selector').onclick=()=>setChoices($('choices').hidden);
$('choices-done').onclick=()=>{setChoices(false);$('selector').focus();};
$('choose-http').onchange=selectionChanged;$('choose-ipv6').onchange=selectionChanged;$('choose-relay').onchange=selectionChanged;$('choose-cloudflare').onchange=selectionChanged;
document.addEventListener('click',e=>{if(!e.target.closest('.select-wrap'))setChoices(false);});
document.addEventListener('keydown',e=>{if(e.key==='Escape')setChoices(false);});
let entryBusy=false;
let currentPage,finishPageTransition;
function page(name,push=true){
 finishPageTransition?.();
 const previous=currentPage,old=previous&&$(previous==='menu'?'settings-menu':previous);
 const rect=old?.getBoundingClientRect();
 currentPage=name;
 if(name!=='links'){controller?.abort();animatePacket('');setChoices(false);$('confirm').close();}
 
 $('settings-menu').hidden=name!=='menu';$('general').hidden=name!=='general';$('links').hidden=name!=='links';
 $('settings-back').hidden=!mobile||params.get('nativeBack')==='1'||name==='menu';
 $('general-tab').classList.toggle('selected',name==='general');$('links-tab').classList.toggle('selected',name==='links');
 for(const key of ['general','links'])$(''+key+'-tab').setAttribute('aria-current',name===key?'page':'false');
 root.scrollTo(0,0);
 if(mobile&&previous&&previous!==name&&!matchMedia('(prefers-reduced-motion: reduce)').matches){
  const next=$(name==='menu'?'settings-menu':name),back=name==='menu';
  old.hidden=false;old.inert=true;
  Object.assign(old.style,{position:'fixed',top:rect.top+'px',left:rect.left+'px',width:rect.width+'px',zIndex:'8',pointerEvents:'none'});
  const options={duration:280,easing:'cubic-bezier(.22,.75,.25,1)',fill:'both'};
  const incoming=next.animate([{transform:`translateX(${back?'-':''}100vw)`},{transform:'translateX(0)'}],options);
  const outgoing=old.animate([{transform:'translateX(0)'},{transform:`translateX(${back?'':'-'}100vw)`}],options);
  const finish=()=>{if(finishPageTransition!==finish)return;finishPageTransition=undefined;incoming.cancel();outgoing.cancel();old.hidden=true;old.inert=false;old.removeAttribute('style');};
  finishPageTransition=finish;incoming.onfinish=finish;
 }
}
function applyLayout(next){
 if(layoutApplied)return;layoutApplied=true;
 mobile=next;if(mobile)$('startup').hidden=true;document.documentElement.dataset.layout=mobile?'mobile':'desktop';
 $('general-title').textContent=L(mobile?'关于':'通用');$('about-heading').hidden=mobile;
 page(mobile?'menu':'general',false);
}
$('general-tab').onclick=()=>page('general');$('links-tab').onclick=()=>page('links');
$('mobile-links').onclick=()=>page('links');$('mobile-about').onclick=()=>page('general');
$('settings-back').onclick=()=>history.back();
window.addEventListener('popstate',event=>page(event.state?.settingsPage||(mobile?'menu':'general'),false));
function reordered(from,to){const links=[...state.settings.links];links.splice(to,0,...links.splice(from,1));return links;}
function renderPreferences(){
 if(dragging)return;
 $('priorities').replaceChildren();
 for(const [index,link] of state.settings.links.entries()){
  const row=document.createElement('div');row.className='link-row';row.draggable=!saving&&!!state.settings.fnId;row.dataset.index=index;
  const grip=document.createElement('span');grip.innerHTML='<svg viewBox="0 0 14 18" width="14" height="18" fill="currentColor" aria-hidden="true"><circle cx="4" cy="4" r="1.5"/><circle cx="10" cy="4" r="1.5"/><circle cx="4" cy="9" r="1.5"/><circle cx="10" cy="9" r="1.5"/><circle cx="4" cy="14" r="1.5"/><circle cx="10" cy="14" r="1.5"/></svg>';grip.setAttribute('aria-hidden','true');
  grip.className='grip';grip.tabIndex=0;grip.setAttribute('role','button');grip.setAttribute('aria-label',L('拖动调整优先级')+' '+linkName(link.link));
  grip.onkeydown=e=>{if((e.key==='Enter'||e.key===' ')&&!saving&&state.settings.fnId){e.preventDefault();save(reordered(index,(index+1)%state.settings.links.length));}};
  grip.onpointerdown=e=>{if(e.pointerType!=='touch'||saving||!state.settings.fnId)return;dragging=true;row.classList.add('dragging');grip.setPointerCapture(e.pointerId);};
  grip.onpointerup=e=>{if(e.pointerType!=='touch'||!dragging)return;dragging=false;row.classList.remove('dragging');const target=document.elementFromPoint(e.clientX,e.clientY)?.closest('.link-row');if(target&&target.dataset.index!==undefined&&target.dataset.index!==String(index))save(reordered(index,Number(target.dataset.index)));};
  grip.onpointercancel=()=>{dragging=false;row.classList.remove('dragging');};
  const name=document.createElement('label');name.htmlFor='preference-'+link.link;name.className='name';name.textContent=linkName(link.link);
  const check=document.createElement('input');check.type='checkbox';check.setAttribute('role','switch');check.id='preference-'+link.link;check.checked=link.enabled;check.disabled=saving||!state.settings.fnId;check.setAttribute('aria-label',linkName(link.link));check.onchange=()=>save(state.settings.links.map(entry=>({...entry,enabled:entry.link===link.link?check.checked:entry.enabled})));
  row.append(grip,name,check);row.ondragstart=e=>{dragging=true;e.dataTransfer.setData('text/plain',String(index));row.classList.add('dragging');};row.ondragend=()=>{dragging=false;row.classList.remove('dragging');};row.ondragover=e=>e.preventDefault();row.ondrop=e=>{e.preventDefault();dragging=false;const from=Number(e.dataTransfer.getData('text/plain'));if(!saving&&Number.isInteger(from)&&from>=0&&from<state.settings.links.length&&from!==index)save(reordered(from,index));};
  $('priorities').append(row);
 }
 $('reset').disabled=saving||!state.settings.fnId;
}
async function save(links){
 if(saving||!state?.settings.fnId)return;saving=true;notice();renderPreferences();
 try{state.settings=await (await request('preferences',{fnId:state.settings.fnId,links})).json();}catch(e){notice(e.message);}finally{saving=false;renderPreferences();}
}
$('reset').onclick=()=>save([{link:'ipv6',enabled:true},{link:'fn-connect',enabled:true},{link:'cloudflare',enabled:true}]);
async function refresh(){
 try{const next=await(await request('state')).json();if(saving||dragging)return;state=next;applyLayout(params.get('layout')?params.get('layout')==='mobile':!!state.mobile);$('unavailable').hidden=!state.infoOnly;$('version').textContent=L('版本')+' '+state.version;$('commit').textContent='Commit '+state.commit;$('nas').textContent='NAS · '+(state.settings.fnId||'—');$('current').textContent=state.status.path?linkName(state.status.path):L('尚未连接');renderPreferences();selectionChanged();}catch(e){notice(e.message);}
}
const phases={preparing:'准备测试',checking:'检查链路条件',queued:'等待连接任务',connecting:'正在建立真实链路',verifying:'正在验证 NAS',latency:'正在测试延迟',download:'正在测试下载',upload:'正在测试上传','upload-warmup':'正在预热上传','upload-waiting':'等待 NAS 接收数据','upload-confirming':'等待 NAS 完成确认','upload-complete':'上传完成',restoring:'正在恢复正常选路',completed:'测速完成',canceled:'测速已取消',failed:'测试失败'};
function measurements(result){return ['latencyMs','downloadMbps','uploadMbps'].map((key,i)=>typeof result[key]==='number'?result[key].toFixed(1)+(i?' Mbps':' ms'):'—');}
let linkResultsKey;
function renderLinkResults(rows){
 const values=rows.map(row=>({
  columns:[linkName(row.link),...measurements(row)],
  detail:row.outcome==='unavailable'?L(row.message||row.reason||'不可用'):'',
 }));
 const key=JSON.stringify(values);
 if(key===linkResultsKey)return;
 linkResultsKey=key;
 const tableRows=[];
 for(const {columns,detail} of values){
  const tr=document.createElement('tr');
  for(const text of columns){
   const td=document.createElement('td');
   td.textContent=text;
   tr.append(td);
  }
  tableRows.push(tr);
  if(detail){
   const detailRow=document.createElement('tr'),cell=document.createElement('td');
   cell.colSpan=columns.length;
   cell.className='secondary';
   cell.textContent=detail;
   detailRow.append(cell);
   tableRows.push(detailRow);
  }
 }
 $('result-rows').replaceChildren(...tableRows);
 $('results').hidden=!values.length;
}
function renderTest(value){
 last=value;$('live').hidden=!value.active;$('phase').textContent=(value.link?linkName(value.link)+' · ':'')+L(phases[value.stage]||value.stage||'准备测试');
 const topology=value.topology||{},nodes=topology.nodes||[],relay=nodes.length===3;$('relay-name').textContent=relay?L(nodes[1].label):'';$('relay').hidden=!relay;$('relay-segment').hidden=!relay;
 $('topology').className=value.active?(topology.flow==='bidirectional'?'latency':topology.flow||''):'';animatePacket(!root.hidden&&currentPage==='links'?$('topology').className:'');
 $('metric').textContent=value.stage==='latency'?(value.rttMs||0).toFixed(1)+' ms':value.stage==='upload-warmup'?L('预热中…'):value.stage==='upload-waiting'?L('等待接收…'):value.stage==='upload-confirming'?L('等待确认…'):['upload','upload-complete','download'].includes(value.stage)?(value.mbps||0).toFixed(1)+' Mbps':'';
 timeline.update(value);$('graph').querySelector('polyline').setAttribute('points',timeline.points());$('graph').hidden=!value.active||!timeline.samples.length;
 const rows=value.results||[];
 renderLinkResults(rows);
 if(!value.active){
  notice([value.error,value.restoreError,...rows.map(row=>row.error?linkName(row.link)+': '+L(row.error):'')].filter(Boolean).join('\n'));
 }
 followTestBottom();
}
let testScrollFrame=0;
function followTestBottom(){
 if(testScrollFrame)return;
 testScrollFrame=requestAnimationFrame(()=>{testScrollFrame=0;if(!root.hidden&&currentPage==='links')root.scrollTo({top:root.scrollHeight,behavior:'instant'});});
}
const testSizeObserver=new ResizeObserver(()=>{if(controller)followTestBottom();});
for(const id of ['live','results'])testSizeObserver.observe($(id));
$('dismiss').onclick=()=>notice();
$('start').onclick=async()=>{selection=selectionChanged();if(!selection.length)return;setChoices(false);try{const preview=await rpc('measurement-preview',{kind:'link',link:selection.join(',')});$('confirm').querySelector('h2').textContent=L(preview.title);const paragraphs=$('confirm').querySelectorAll('p');paragraphs.forEach((p,i)=>p.textContent=L(preview.messages[i]||''));$('confirm').showModal();}catch(e){notice(e.message);}};
$('confirm-cancel').onclick=()=>$('confirm').close();
$('confirm-start').onclick=async()=>{
 $('confirm').close();const previous=controller;if(previous)previous.abort();const current=new AbortController();controller=current;
 $('cancel').hidden=false;$('start').disabled=true;$('start').textContent=L('重新测试');notice();timeline.reset();renderTest({active:true,stage:'preparing',results:[]});

 try{
  const response=await request('test',{link:selection.join(',')},current.signal), reader=response.body.getReader(),decoder=new TextDecoder();let pending='';let ended=false;
  while(true){const chunk=await reader.read();if(controller!==current){await reader.cancel();return;}pending+=decoder.decode(chunk.value||new Uint8Array(),{stream:!chunk.done});let newline;while((newline=pending.indexOf('\n'))!==-1){const line=pending.slice(0,newline);pending=pending.slice(newline+1);if(line.trim()){const event=JSON.parse(line);renderTest(event);if(!event.active)ended=true;}}if(chunk.done)break;}
  if(!ended)throw new Error(L('测试连接已中断，请重试'));
 }catch(e){if(controller===current)renderTest({...last,active:false,stage:current.signal.aborted?'canceled':'failed',error:current.signal.aborted?'':e.message});}
 finally{if(controller===current){controller=undefined;$('cancel').hidden=true;selectionChanged();}}
};
$('cancel').onclick=()=>controller?.abort();
window.addEventListener('pagehide',()=>{controller?.abort();animatePacket('');});
// Only local settings containers provide this narrow launch-at-login bridge.
$('copy-commit').onclick=async()=>{try{await api.Copy(state?.commit||'');$('copy-commit').setAttribute('aria-label',L('已复制 Commit'));$('copy-commit').title=L('已复制 Commit');setTimeout(()=>{$('copy-commit').setAttribute('aria-label',L('复制 Commit'));$('copy-commit').title=L('复制 Commit');},2000);}catch(error){notice(error.message||String(error));}};
root.querySelectorAll('a[href]').forEach(anchor=>anchor.addEventListener('click',async event=>{event.preventDefault();try{await api.OpenExternal(anchor.href);}catch(error){notice(error.message||String(error));}}));
$('auto-start').onchange=async()=>{const error=await api.SetAutoStart($('auto-start').checked);if(error)notice(error);};
document.getElementById('settings-close').hidden=standalone;
document.getElementById('settings-close').onclick=()=>{controller?.abort();animatePacket('');root.hidden=true;if(previousWindowSize)WindowSetSize(previousWindowSize.w,previousWindowSize.h);};
export async function openNativeSettings(){if(root.hidden&&!standalone){previousWindowSize=await WindowGetSize();WindowSetSize(Math.max(previousWindowSize.w,850),Math.max(previousWindowSize.h,760));}root.hidden=false;page('general',false);const info=await api.Info();$('auto-start').checked=!!info.autoStart;$('startup').hidden=false;await refresh();}
EventsOn('open-settings',openNativeSettings);
function animatePacket(stage){
 if(stage===packetStage)return;
 packetStage=stage;cancelAnimationFrame(packetFrame);
 const packets=[...$('packet-layer').querySelectorAll('circle')];
 packets.forEach(packet=>packet.setAttribute('visibility','hidden'));
 if(!stage||matchMedia('(prefers-reduced-motion: reduce)').matches)return;
 packetStarted=performance.now();
 const ease=t=>t*t*(3-2*t);
 function tick(now){
  if(!packetStage)return;
  const seconds=(now-packetStarted)/1000,cycle=seconds%1;
  const latency=stage==='latency',down=latency?cycle>=.25:stage==='download';
  const topology=$('topology').getBoundingClientRect();
  const lines=[...$('topology').querySelectorAll(down?'.down':'.up')].map(line=>line.getBoundingClientRect()).filter(rect=>rect.width>0);
  if(lines.length){
   const first=lines[0],last=lines.at(-1),left=first.left-topology.left,right=last.right-topology.left;
   $('packet-layer').setAttribute('viewBox',`0 0 ${topology.width} ${topology.height}`);
   packets.forEach((packet,index)=>{
    // Match macOS: three evenly spaced packets, 0.65 traversals per second.
    // Latency keeps one accelerated ping/pong, 250 ms per direction and a pause.
    const progress=latency?ease(down?(cycle-.25)/.25:cycle/.25):(seconds*.65+index/3)%1;
    const x=down?right-(right-left)*progress:left+(right-left)*progress;
    const visible=(!latency||index===0&&cycle<.5)&&lines.some(rect=>x>=rect.left-topology.left&&x<=rect.right-topology.left);
    packet.setAttribute('cx',x);packet.setAttribute('cy',first.top-topology.top+first.height/2);
    packet.setAttribute('visibility',visible?'visible':'hidden');
   });
  }
  packetFrame=requestAnimationFrame(tick);
 }
 packetFrame=requestAnimationFrame(tick);
}

mountEntrySettings($("cf-entry"),{api,rpc,L,EventsOn,measurementActive:()=>!!controller,onBusy:value=>{entryBusy=value;selectionChanged();},visible:()=>!root.hidden&&!$("links").hidden});
