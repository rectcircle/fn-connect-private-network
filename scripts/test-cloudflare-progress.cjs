#!/usr/bin/env node
const assert=require('node:assert/strict'),fs=require('node:fs'),vm=require('node:vm');
const source=fs.readFileSync(require('node:path').join(__dirname,'../internal/server/web/index.html'),'utf8');
class Element{
 constructor(tag=""){this.tagName=tag;this.children=[];this.dataset={};this._text='';this.style={};}
 set textContent(v){this._text=String(v);this.children=[];}get textContent(){return this._text+this.children.map(c=>c.textContent||'').join(' ');}
 append(...items){for(const item of items){item.parent=this;this.children.push(item);}}
 get rows(){return this.children.filter(c=>c.tagName==='tr');}get cells(){return this.children.filter(c=>c.tagName==='td');}
 querySelector(selector){for(const c of this.children){if(selector.startsWith('.')?(c.className||'').split(' ').includes(selector.slice(1)):c.tagName===selector)return c;const nested=c.querySelector?.(selector);if(nested)return nested;}return null;}
 remove(){if(this.parent)this.parent.children=this.parent.children.filter(c=>c!==this);}replaceChildren(...items){this._text='';this.children=items;}setAttribute(k,v){(this.attrs??={})[k]=v;} getAttribute(k){return this.attrs?.[k];} insertBefore(item,before){item.remove();const i=before?this.children.indexOf(before):-1;if(i<0)this.children.push(item);else this.children.splice(i,0,item);item.parent=this;} getBoundingClientRect(){return {left:100,top:100,bottom:124,width:300,height:80};} addEventListener(name,callback){this[name]=callback;}
}
let openedFailure='';
const elements=new Map();const context={clearTimeout,setTimeout,window:{innerWidth:1000,innerHeight:700},requestConfirmation:(_title,message)=>{openedFailure=message;},document:{createElement:tag=>new Element(tag)},t:s=>s,byId:id=>{if(!elements.has(id))elements.set(id,new Element());return elements.get(id)}};
vm.createContext(context);let start=source.indexOf('    function renderCFOptimization(row)'),end=source.indexOf('    async function checkCFIPv6()',start);vm.runInContext(source.slice(start,end),context);
const row={id:'one',group:'隧道协议',ip:'198.41.192.7',protocol:'http2',family:'4',downloadMbps:25.01,uploadMbps:2.06,state:'complete',status:'已完成',downloadBytes:1024,downloadMs:10000};
const snapshot={scope:'HTTP path',steps:[{label:'测试组合',state:'running'}],rows:[row],summary:'Testing'};
context.renderCFOptimization({view:snapshot,samples:[],uploadSamples:[]});
let text=elements.get('cloudflareOptimizationResults').textContent;
assert(text.includes('25.01 Mbps')&&text.includes('2.06 Mbps')&&text.includes('已完成'));
snapshot.rows.push({...row,id:'two',ip:'198.41.192.27',uploadMbps:undefined,state:'failed',status:'上传失败',detail:'request timed out'});
context.renderCFOptimization({view:snapshot});text=elements.get('cloudflareOptimizationResults').textContent;
assert(text.includes('25.01 Mbps')&&text.includes('上传失败'));
const table=elements.get('cloudflareOptimizationResults').querySelector('table');assert.equal(table.rows.length,3,'both terminal rows should remain');
 const normal=table.rows[1].cells[4];assert.equal(normal.querySelector('.failure-info'),null,'unnecessary detail button');
 const detail=table.rows[2].cells[4].querySelector('.measurement-status');assert.equal(detail.textContent,'✕ 上传失败');assert.equal(detail.dataset.detail,'request timed out');detail.mouseenter();const tooltip=elements.get('cloudflareOptimizationResults').querySelector('.measurement-tooltip');assert.equal(tooltip.hidden,false);assert.equal(tooltip.textContent,'request timed out');context.renderCFOptimization({view:snapshot});assert.equal(tooltip.hidden,false,'refresh closed hovered failure');assert.equal(tooltip.textContent,'request timed out');detail.keydown({key:'Escape'});assert.equal(tooltip.hidden,true);context.renderCFOptimization({view:snapshot});assert.equal(table.rows[2].cells[4].querySelector('.measurement-status'),detail);
 assert.equal(elements.get('cloudflareOptimizationResults').querySelector('.measurement-diagnostic').hidden,true,'empty diagnostic must stay hidden');
 assert(!source.includes('cloudflareStopOptimize'),'standalone cancel button remains');
const group={id:'protocol',label:'隧道协议',state:'running',rows:snapshot.rows,summary:{...row,recommended:true}};
snapshot.groups=[group];context.renderCFOptimization({view:snapshot});
assert.equal(table.rows.length,3,'running group must expand');assert.equal(table.rows[1].dataset.groupEnd,'false');assert.equal(table.rows[2].dataset.groupEnd,'true');
group.state='complete';context.renderCFOptimization({view:snapshot});
assert.equal(table.rows.length,2,'completed group must collapse to chosen record');
assert(table.rows[1].textContent.includes('推荐'));
table.rows[1].cells[0].querySelector('.stage-toggle').click();
assert.equal(table.rows.length,3,'click must expand all results');
context.renderCFOptimization({view:snapshot});assert.equal(table.rows.length,3,'refresh must preserve manual expansion');
table.rows[1].cells[0].querySelector('.stage-toggle').click();assert.equal(table.rows.length,2);
group.summary={id:'no-selection',state:'failed',status:'未选出结果',detail:'quic · IPv4 · 198.41.192.27 → 上传失败\nrequest timed out'};
context.renderCFOptimization({view:snapshot});
const summary=table.rows[1].cells[4].querySelector('.measurement-status');assert.equal(summary.textContent,'✕ 未选出结果');summary.mouseenter();assert(tooltip.textContent.includes('request timed out')&&tooltip.textContent.includes('198.41.192.27'));
assert(source.includes('row.detail')&&!source.includes('samples.length>=1'),'UI inferred completion instead of rendering backend state');
console.log('Structured measurement rendering and retained terminal metrics passed');
