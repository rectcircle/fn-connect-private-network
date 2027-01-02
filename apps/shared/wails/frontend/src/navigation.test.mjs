import test from 'node:test';
import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import {presentation,normalizeFNID,fnOSWebLoginURL,describeFailure,directReasons,factorMessages} from './presentation.js';

// Run the actual entry point with a small DOM/bridge fixture, including its handlers.
async function page(opts={}) {
 const elements=new Map(),events={},openedExternal=[];
 const element=id=>{
  if(!elements.has(id))elements.set(id,{textContent:'',value:'',dataset:{},className:'',checked:false,querySelector:selector=>selector==='.button-label'?null:element(id+selector),addEventListener(type,fn){this[type]=fn;},focus(){}});
  return elements.get(id);
 };
 let authorized=false,expireAdmin=false,authError=opts.authError||{code:'UNAVAILABLE',message:'login failed'};
 const status=()=>({fnId:'home',username:'user',status:{state:authorized?'LOCAL':'PAUSED'}});
 const Call=async method=>method==='diagnose'?{result:status()}:method==='authorization-begin'?{result:{requestId:'request'}}:method==='authorize-native'?authorized?{result:{}}:{error:authError}:{result:{}};
 const source=(await readFile(new URL('./main.js',import.meta.url),'utf8')).replace(/^import .*;\n/gm,'');
 element('native-settings').hidden=true;
 const dependencies={openNativeSettings:async()=>{},document:{getElementById:element,querySelector:()=>({querySelectorAll:()=>[]}),querySelectorAll:()=>[],documentElement:{dataset:{}}},fallbackSymbols:{},translations:{},Ready:async()=>{},Call,Info:async()=>({language:'zh',symbols:{},version:'test'}),SetAutoStart:async()=>{},UpdateTray:async()=>{},OpenAdmin:async()=>expireAdmin?{error:{code:'AUTH_REQUIRED'}}:{},OpenNAS:async()=>{},OpenExternal:async url=>{openedExternal.push(url);},OpenLogs:async()=>{},Copy:()=>{},Quit:()=>{},EventsOn:(name,fn)=>{events[name]=fn;},WindowShow:()=>{},WindowGetSize:async()=>({w:494}),WindowSetSize:()=>{},normalizeFNID,fnOSWebLoginURL,presentation,describeFailure,directReasons,factorMessages,setInterval:()=>{},console};
 const run=new (Object.getPrototypeOf(async function(){}).constructor)(...Object.keys(dependencies),source+'\nreturn {login,refresh};');
 const api=await run(...Object.values(dependencies));
 return {element,events,api,openedExternal,setAuthError(err){authError=err;},authorize(){authorized=true;},expireAdmin(){expireAdmin=true;},async submit(fnId='home'){element('fnid').value=fnId;await element('login-form').submit({preventDefault(){}});}};
}
test('failed login stays in form and successful login clears both error areas',async()=>{
 const p=await page();await p.api.login();await p.submit();
 assert.match(p.element('login-error').textContent,/login failed/);
 assert.equal(p.element('notice').textContent,'');
 assert.doesNotMatch(p.element('diagnostics').textContent,/login failed/);
 p.events['daemon-error']('temporary daemon error');p.authorize();await p.submit();
 assert.equal(p.element('login').hidden,true);
 assert.equal(p.element('login-error').textContent,'');assert.equal(p.element('notice').textContent,'');
});
test('expired administration login error cannot carry over on return to main page',async()=>{
 const p=await page();p.expireAdmin();await p.element('admin').onclick();
 assert.equal(p.element('login').hidden,false);
 assert.match(p.element('login-error').textContent,/管理后台登录已过期/);
 assert.equal(p.element('notice').textContent,'');
 await p.element('return').onclick();
 assert.equal(p.element('login').hidden,true);
 assert.equal(p.element('notice').textContent,'');assert.equal(p.element('login-error').textContent,'');
 assert.doesNotMatch(p.element('diagnostics').textContent,/管理后台登录已过期/);
});
test('daemon errors appear only in red diagnostics and clear on a new login',async()=>{
 const p=await page();p.events['daemon-error']('service unavailable');
 assert.equal(p.element('notice').textContent,'');
 assert.match(p.element('diagnostics').textContent,/service unavailable/);
 assert.equal(p.element('diagnostics').className,'diagnostic-error');
 await p.api.login();assert.equal(p.element('notice').textContent,'');
 assert.doesNotMatch(p.element('diagnostics').textContent,/service unavailable/);
 assert.equal(p.element('diagnostics').className,'');
});

test('daemon errors remain visible in the login form without a footer notice',async()=>{
 const p=await page();await p.api.login();p.events['daemon-error']('startup failed');
 assert.equal(p.element('login-error').textContent,'startup failed');
 assert.equal(p.element('notice').textContent,'');
 assert.doesNotMatch(p.element('diagnostics').textContent,/startup failed/);
});

test('TWO_FACTOR_SETUP_REQUIRED shows clickable fnOS web login link and clears on other errors',async()=>{
 const p=await page({authError:{code:'FAILED_PRECONDITION',remoteCode:'TWO_FACTOR_SETUP_REQUIRED',message:'2fa setup required'}});
 await p.api.login();
 await p.submit('rectcircle-mi-nuc');
 const want='https://'+'rectcircle-mi-nuc'+'.fnos.net/login';
 assert.match(p.element('login-error').textContent,/请先在 fnOS 网页端完成绑定/);
 assert.equal(p.element('twofa-setup-guide').hidden,false);
 assert.equal(p.element('twofa-setup-url').textContent,want);
 await p.element('open-twofa-setup').onclick();
 assert.deepEqual(p.openedExternal,[want]);
 p.setAuthError({code:'AUTH_REQUIRED',message:'bad password'});
 await p.submit('rectcircle-mi-nuc');
 assert.equal(p.element('twofa-setup-guide').hidden,true);
 assert.equal(p.element('twofa-setup-url').textContent,'');
});
