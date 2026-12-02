// Presentation and user interaction only. Every decision comes from daemon previews.
export function mountEntrySettings(root,{api,rpc,L,EventsOn,visible,measurementActive=()=>false,onBusy=()=>{}}) {
 const el=(tag,text='',className='')=>{const n=document.createElement(tag);n.textContent=text;n.className=className;return n;};
 const heading=el('h2',L('Cloudflare 入口配置'));
 const hint=el('span','?','help');
 const hintText=el('span',L('选择本设备连接当前 NAS 时使用的 Cloudflare 入口 IP。可由客户端自动选择，也可手动指定。仅在使用 Cloudflare 隧道时生效。'));
 hintText.id='cf-entry-help';
 hintText.setAttribute('role','tooltip');
 hint.tabIndex=0;
 hint.setAttribute('aria-label',L('说明'));
 hint.setAttribute('aria-describedby',hintText.id);
 hint.append(hintText);heading.append(hint);
 const card=el('div','','card cf-entry');
 root.append(heading,card);
 const field=(id,label,input)=>{
  const row=el('div','','cf-field'),caption=el('label',L(label));
  input.id=`cf-entry-${id}`;
  caption.htmlFor=input.id;
  row.append(caption,input);card.append(row);
  return input;
 };
 const family=field('family','IP 版本',el('select'));
 const prefix=field('prefix','网段',el('select'));
 const address=field('address','入口 IP',el('input'));
 address.placeholder=L('填写地址后缀或粘贴完整 IP');
 const addressRow=address.parentElement;
 const inline=el('div','','cf-address-values'),fixed=el('span');
 addressRow.replaceChild(inline,address);inline.append(fixed,address);
 const mode=field('mode','入口选择',el('select'));
 const description=el('span','','secondary cf-mode-description');
 mode.parentElement.className+=' cf-mode-row';
 mode.parentElement.append(description);
 const action=el('button',L('触发选择'));
 const status=el('p','','secondary cf-current');
 const progress=el('section','','cf-measurement');
 const history=el('section','','cf-history');
 const notice=el('p','','error cf-entry-notice');
 notice.role='alert';
 card.append(action,status,progress,history,notice);
 progress.hidden=history.hidden=status.hidden=notice.hidden=true;
 description.id='cf-entry-mode-description';
 mode.setAttribute('aria-describedby',description.id);
 for(const select of [family,prefix,mode])select.append(el('option',L('待选择')));
 address.placeholder=L('待选择');
 let measuring=false;
 let current,busy=false,canceled=false,disposed=false,editing=false,lastEdit=0;
 let loadGeneration=0,suppressBackgroundProgress=false;
 const syncControls=()=>{const c=current?.controls||{},s=c.selection||{};[family,prefix,address].forEach(n=>n.disabled=busy||!c.editable);mode.disabled=busy||!s.available;action.hidden=!c.action;action.textContent=measuring?L('取消入口测试'):L(c.action||'触发选择');action.disabled=(busy&&!measuring)||measurementActive();};
 const setBusy=value=>{if(value)loadGeneration++;busy=value;onBusy(value);syncControls();};
 let progressKey='',historyKey='';
 const clearProgress=()=>{progress.hidden=true;progress.replaceChildren();progressKey='';};
 const error=e=>{notice.textContent=e?.message||String(e||'');notice.hidden=!notice.textContent;};
 const options=(select,items,selected)=>{select.replaceChildren(...items.map(item=>{const o=el('option',L(item.label??item));o.value=item.value??item;o.disabled=!!item.disabled;o.selected=o.value===selected;return o;}));};
 function confirm(title,message,primaryLabel='确认'){
  return new Promise(resolve=>{
   const modal=el('dialog','','cf-dialog');
   const buttons=el('div','','dialog-actions');
   const no=el('button',L('取消')),yes=el('button',L(primaryLabel),'primary');
   buttons.append(no,yes);
   modal.append(el('h2',L(title)),el('p',message),buttons);
   root.append(modal);
   const done=value=>{modal.close();modal.remove();resolve(value);};
   no.onclick=()=>done(false);yes.onclick=()=>done(true);
   modal.oncancel=e=>{e.preventDefault();done(false);};
   modal.showModal();
  });
 }
 const renderPrefix=editor=>{fixed.textContent=(editor.fixed||'')+(editor.separator||'');fixed.hidden=!fixed.textContent;};
 const speed=value=>value==null?'—':`${value.toFixed(2)} Mbps`;
 const metrics=row=>[row.location,row.downloadMbps==null?'':`${L('下载')} ${speed(row.downloadMbps)}`,row.uploadMbps==null?'':`${L('上传')} ${speed(row.uploadMbps)}`].filter(Boolean).join(' · ');
 function renderProgress(view){
  if(!view){clearProgress();return;}
  const key=JSON.stringify(view);
  if(key===progressKey)return;
  progressKey=key;
  const steps=el('ol','','cf-steps');
  for(const step of view.steps||[]){
   const item=el('li','','cf-step');
   item.dataset.state=step.state;
   if(step.state==='running')item.ariaCurrent='step';
   const icon=el('span',({complete:'✓',running:'◉',failed:'⚠'})[step.state]||'○');
   icon.ariaHidden='true';
   item.append(icon,el('span',L(step.label)));
   steps.append(item);
  }
  const content=[steps];
  if(view.scope)content.push(el('p',L(view.scope),'secondary cf-scope'));
  if(view.summary)content.push(el('p',L(view.summary),'cf-summary'));
  const rows=view.rows||[];
  if(rows.length){
   const wrapper=el('div','','table-scroll');
   const table=el('table','','cf-progress-table'),head=el('thead'),body=el('tbody'),header=el('tr');
   for(const title of ['测试目标','延迟','下载','上传','状态']){
    const th=el('th',L(title));th.scope='col';header.append(th);
   }
   head.append(header);
   for(const row of rows){
    const line=el('tr');
    const target=[row.family&&`IPv${row.family}`,row.ip,row.location].filter(Boolean).join(' · ');
    const elapsed=row.state==='running'&&row.elapsedMs>0?` · ${(row.elapsedMs/1000).toFixed(1)} s`:'';
    const state=el('td',`${row.state==='failed'?'⚠ ':''}${L(row.status)}${elapsed}`);
    if(row.detail){state.title=row.detail;state.tabIndex=0;}
    line.append(el('td',target),el('td',row.latencyMs==null?'—':`${row.latencyMs.toFixed(1)} ms`),el('td',speed(row.downloadMbps)),el('td',speed(row.uploadMbps)),state);
    body.append(line);
   }
   table.append(head,body);wrapper.append(table);content.push(wrapper);
  }
  progress.replaceChildren(...content);
  progress.hidden=false;
 }
 function renderHistory(records){
  const key=JSON.stringify(records);
  if(key===historyKey)return;
  historyKey=key;
  history.hidden=!records.length;
  const items=records.slice().reverse().map(record=>{
   const item=el('div','','cf-history-item');
   const header=el('div','','cf-history-header');
   const date=new Date(record.at);
   const time=el('time',Number.isNaN(date.getTime())?record.at:date.toLocaleString(),'secondary');
   time.dateTime=record.at;
   const outcome=el('strong',L(record.outcome));
   if(record.detail){outcome.title=record.detail;outcome.tabIndex=0;}
   header.append(time,outcome,el('span',L(record.reason),'secondary'));
   item.append(header);
   const detail=[record.transition,record.metrics&&metrics(record.metrics)].filter(Boolean).join(' · ');
   if(detail)item.append(el('p',detail,'secondary'));
   return item;
  });
  history.replaceChildren(el('h3',L('最近入口记录')),...items);
 }
 function render(snapshot){
  current=snapshot;
  const c=snapshot.controls||{},s=c.selection||{},e=c.editor||{};
  options(mode,(s.titles||[]).map((label,i)=>({label,value:['auto','performance','saving','manual','dns'][i],disabled:i===3&&s.manualAvailable===false})),s.mode);
  options(family,[...(e.pending?[{label:e.placeholder,value:'',disabled:true}]:[]),...(c.familyTitles||['IPv4','IPv6']).map((label,i)=>({label,value:String(i===0?4:6)}))],e.family||'');
  options(prefix,e.pending?[{label:e.placeholder,value:'',disabled:true},...(e.prefixes||[])]:e.prefixes||[],e.prefix||'');
  address.value=e.suffix||'';
  renderPrefix(e);
  address.placeholder=L(e.placeholder||'填写地址后缀或粘贴完整 IP');
  description.textContent=L(s.description||'');
  mode.title=L(s.networkDetail||'');
  status.textContent=c.current?[c.current.ip,metrics(c.current)].filter(Boolean).join(' · '):L(c.status||'');
  status.hidden=!status.textContent;
  syncControls();
  renderHistory(c.history||[]);
  if(!c.progress)suppressBackgroundProgress=false;
  if(!busy)renderProgress(suppressBackgroundProgress?null:c.progress);
 }
 syncControls();
 async function load(){
  if(busy||disposed||editing)return;
  const generation=++loadGeneration;
  try{
   const snapshot=await rpc('cloudflare-entry',{localOnly:true});
   if(generation===loadGeneration&&!busy&&!disposed&&!editing)render(snapshot);
  }catch(e){if(generation===loadGeneration&&!disposed)error(e);}
 }
 async function save(){try{const generation=++lastEdit;const preview=await rpc('prepare-cloudflare-entry',{fnId:current.fnId,address:{family:family.value,prefix:prefix.value,suffix:address.value}});if(generation!==lastEdit)return;if(preview.editor.error)throw new Error(preview.editor.error);if(!preview.changed)return;if(preview.confirm&&!await confirm('应用入口设置？',L('当前使用 Cloudflare 时会立即重新连接，正在进行的访问可能中断。'),'应用所选入口')){await load();return;}setBusy(true);await rpc('set-cloudflare-entry',{fnId:current.fnId,manualAddress:true,settings:preview.settings,expectedSettings:preview.previous});}catch(e){error(e);}finally{setBusy(false);editing=false;await load();}}
 address.oninput=()=>{editing=true;};address.onchange=save;
 family.onchange=async()=>{editing=true;try{const e=await rpc('cloudflare-address',{family:family.value});options(prefix,e.prefixes||[],e.prefix);renderPrefix(e);address.value='';}catch(e){error(e);}};
 prefix.onchange=async()=>{editing=true;address.value='';try{const e=await rpc('cloudflare-address',{family:family.value,prefix:prefix.value});renderPrefix(e);address.placeholder=L(e.placeholder||'填写地址后缀或粘贴完整 IP');}catch(e){error(e);}};
 mode.onchange=async()=>{
  if(busy||!current)return;
  const selection=mode.value;
  if(selection===current.controls?.selection?.mode)return;
  editing=false;
  setBusy(true);
  try{
   await rpc('entry-selection',{fnId:current.fnId,mode:selection});
   const snapshot=await rpc('cloudflare-entry',{localOnly:true});
   if(!disposed)render(snapshot);
  }catch(e){
   mode.value=current.controls?.selection?.mode||'';
   error(e);
  }finally{
   setBusy(false);
  }
 };
 function review(result){
  const rows=result.view?.rows||[];
  const modal=el('dialog','','cf-dialog cf-review');
  const buttons=el('div','','dialog-actions');
  const list=el('div','','cf-review-list');
  const apply=el('button',L('应用所选入口'),'primary');
  const keep=el('button',L('保留当前配置'));
  let selected=result.applyBlocked?null:rows.find(row=>row.recommended&&row.eligible);
  modal.append(el('h2',L('选择 Cloudflare 入口')));
  if(result.message)modal.append(el('p',L(result.message),'secondary'));
  for(const row of rows){
   const line=el('label','','cf-result-choice'),radio=el('input');
   radio.type='radio';radio.name='entry-result';radio.checked=selected===row;
   radio.disabled=!row.eligible||result.applyBlocked;
   radio.onchange=()=>{selected=row;apply.disabled=false;};
   const label=[row.family&&`IPv${row.family}`,row.ip,row.location].filter(Boolean).join(' · ');
   const detail=[row.downloadMbps==null?'':`${L('下载')} ${speed(row.downloadMbps)}`,row.uploadMbps==null?'':`${L('上传')} ${speed(row.uploadMbps)}`,L(row.status)].filter(Boolean).join(' · ');
   const text=el('span','','cf-result-text');
   text.append(el('strong',label),el('span',detail,'secondary'));
   line.append(radio,text);line.title=row.detail||'';list.append(line);
  }
  apply.disabled=!selected;
  buttons.append(keep,apply);
  modal.append(list,buttons);
  root.append(modal);
  return new Promise(resolve=>{
   const close=()=>{modal.close();modal.remove();resolve();};
   keep.onclick=close;
   modal.oncancel=e=>{e.preventDefault();close();};
   apply.onclick=async()=>{
    apply.disabled=keep.disabled=true;
    try{
     const preview=await rpc('prepare-entry-application',{fnId:result.fnId,ip:selected.ip,testedAt:result.testedAt});
     if(!preview.changed){close();return;}
     if(preview.confirm&&!await confirm(preview.title,L(preview.message),'应用所选入口'))return;
     await rpc('set-cloudflare-entry',preview.request);close();
    }catch(e){error(e);close();}
    finally{apply.disabled=keep.disabled=false;}
   };
   modal.showModal();
  });
 }
 action.onclick=async()=>{if(measuring){canceled=true;suppressBackgroundProgress=true;clearProgress();api.CancelSpeedTest();return;}if(busy||measurementActive())return;setBusy(true);try{const p=await rpc('measurement-preview',{kind:'entry'});if(!await confirm(p.title,p.messages.map(L).join('\n\n'),'开始测试'))return;measuring=true;setBusy(true);canceled=false;syncControls();let last;const off=EventsOn('entry-progress',v=>{if(!canceled){last=v;renderProgress(v.view);}});try{const reply=await api.StreamEntry(p.action);if(reply.error&&!canceled)throw new Error(reply.error.message);if(!canceled&&p.review&&last){clearProgress();await review(last);}}finally{off();}}catch(e){if(!canceled)error(e);}finally{measuring=false;setBusy(false);clearProgress();await load();}};
 const timer=setInterval(()=>{if(!visible()){if(busy){canceled=true;api.CancelSpeedTest();}return;}load();},2000);
 window.addEventListener('pagehide',()=>{disposed=true;clearInterval(timer);if(busy)api.CancelSpeedTest();});
 load();
}
