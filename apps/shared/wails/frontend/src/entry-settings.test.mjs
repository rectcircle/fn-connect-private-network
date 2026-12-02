import test from 'node:test';
import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';

class Element {
 constructor(tag){this.tag=tag;this.children=[];this.value='';this.textContent='';this.hidden=false;}
 append(...nodes){for(const n of nodes){n.parentElement=this;this.children.push(n);}}
 replaceChildren(...nodes){this.children=[];this.append(...nodes);}
 setAttribute(name,value){this[name]=value;}
 replaceChild(next,old){this.children.splice(this.children.indexOf(old),1,next);next.parentElement=this;}
}
async function fixture(){
 const source=(await readFile(new URL('./entry-settings.js',import.meta.url),'utf8')).replace('export function','function');
 const root=new Element('root'),calls=[];let tick;
 const controls={editable:false,selection:{available:true,mode:'auto',titles:['自动（普通网络）','优先性能','节省流量','手动指定'],description:'description'},familyTitles:['IPv4','IPv6'],editor:{pending:true,placeholder:'当前网络待选择',prefixes:[]},action:'触发选择',history:[]};
 const rpc=async(method,args)=>{
  calls.push([method,args]);
  if(method==='entry-selection'){
   controls.selection.mode=args.mode;
   controls.editable=controls.selection.editable=args.mode==='manual';
  }
  return {fnId:'home',controls};
 };
 const mount=new Function('document','window','setInterval','clearInterval',source+';return mountEntrySettings;')({createElement:tag=>new Element(tag)},{addEventListener(){}},fn=>{tick=fn;return 1;},()=>{});
 mount(root,{api:{},rpc,L:v=>v,EventsOn:()=>()=>{},visible:()=>true});await new Promise(resolve=>setImmediate(resolve));
 const all=[];const walk=n=>{all.push(n);n.children.forEach(walk);};walk(root);
 return {all,calls,controls,async poll(){await tick();await new Promise(resolve=>setImmediate(resolve));}};
}
test('pending editor stays empty; backend policy enables manual controls and supplies location',async()=>{
 const f=await fixture(),selects=f.all.filter(n=>n.tag==='select'),input=f.all.find(n=>n.tag==='input');
 assert.equal(input.value,'');assert.equal(input.disabled,true);assert.equal(input.placeholder,'当前网络待选择');assert.equal(f.calls.length,1);
 f.controls.editable=true;f.controls.selection.editable=true;f.controls.editor={family:'6',prefix:'2606:4700::/32',prefixes:['2606:4700::/32'],fixed:'2606:4700:',separator:'',suffix:'0:0:0:0:6810:e784'};
 f.controls.current={ip:'2606:4700::6810:e784',location:'SJC',downloadMbps:18.22,uploadMbps:90.05};
 await f.poll();assert.equal(input.disabled,false);assert.equal(input.value,'0:0:0:0:6810:e784');assert.ok(f.all.some(n=>n.textContent.includes('SJC')&&n.textContent.includes('90.05 Mbps')));
 input.value='draft';input.oninput();await f.poll();assert.equal(input.value,'draft');assert.equal(f.calls.length,2);
 assert.equal(selects.length,3);
});

test('mode changes refresh the editor immediately through the local form view',async()=>{
 const f=await fixture();
 const mode=f.all.filter(n=>n.tag==='select').at(-1);
 const address=f.all.find(n=>n.tag==='input');
 mode.value='manual';
 await mode.onchange();
 assert.equal(address.disabled,false);
 assert.deepEqual(f.calls.slice(-2),[
  ['entry-selection',{fnId:'home',mode:'manual'}],
  ['cloudflare-entry',{localOnly:true}],
 ]);
 mode.value='auto';
 await mode.onchange();
 assert.equal(address.disabled,true);
});
