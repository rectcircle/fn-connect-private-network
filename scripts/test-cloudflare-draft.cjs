#!/usr/bin/env node
const assert=require('node:assert/strict'),fs=require('node:fs'),vm=require('node:vm');
const source=fs.readFileSync(require('node:path').join(__dirname,'../internal/server/web/index.html'),'utf8');
const fields=new Map();const byId=id=>{if(!fields.has(id))fields.set(id,{value:'',checked:false,disabled:false,textContent:'',hidden:false});return fields.get(id)};
let answer={dirty:true,canSave:true,connectionEditable:true,baselineEditable:true,settings:{protocol:'quic',tcp:{windowBytes:8388608}}};
const ctx={savedCloudflare:{tcp:{algorithm:"system"}},byId,t:s=>s,cloudflareSaving:false,cloudflareSaveNote:'',cfOptimizationAbort:null,cfRefreshing:true,api:async()=>answer,JSON,Math,Number,Boolean};vm.createContext(ctx);
const start=source.indexOf('    function normalizeCloudflare('),end=source.indexOf('    let cfCandidatesLoaded',start);vm.runInContext(source.slice(start,end),ctx);
(async()=>{
 await ctx.updateCloudflareForm();assert.equal(byId('cloudflareSave').disabled,false,'candidate loading must not lock an eligible save');
 answer={...answer,canSave:false,mismatch:'wrong family'};await ctx.updateCloudflareForm();assert.equal(byId('cloudflareSave').disabled,true);assert.equal(byId('cloudflareIPMismatch').textContent,'wrong family');
 answer={...answer,canSave:true};ctx.cloudflareSaving=true;await ctx.updateCloudflareForm();assert.equal(byId('cloudflareSave').disabled,true);
 assert(!source.includes('function cfChanges(')&&!source.includes('crypto.getRandomValues(new Uint32Array'),'business policy still lives in frontend');
 assert(source.includes('forceAccessRefresh')&&source.includes('preview.confirmOverride'));
 console.log('Frontend renders backend form policy and forwards force-refresh intent');
})().catch(e=>{console.error(e);process.exitCode=1});
