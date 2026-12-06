const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const sourceHTML = fs.readFileSync(path.join(__dirname, 'index.html'), 'utf8');
const rawScript = sourceHTML
  .match(/<script>([\s\S]*?)<\/script>/)[1];
// The page auto-boots after the layout is available; tests drive it manually.
const script = rawScript.replace('boot();', '');

const cloudflareFixture = {enabled:true,protocol:'http2',ipVersion:'4',edgeMode:'auto',tcp:{algorithm:'fncpn',source:'default',windowBytes:4194304,pacingBps:5000000}};
const sample = {
  settings: {cloudflare: cloudflareFixture, overlayCIDR: '10.253.203.0/24', listenPort: 54789, lanCIDRs: ['192.168.1.0/24']},
  network: {fresh: true, network: {active: true}},
  devices: []
};

function page(fetch, language = 'zh-CN') {
  const nodes = new Map();
  const node = () => ({
    value: '', textContent: '', dataset: {}, disabled: false, listeners: {}, children: [],
    classList: {add() {}, remove() {}, toggle() {}},
    add(item) { this.children.push(item); },
    querySelector() { return {textContent:''}; },
    attributes: {}, open: false, returnValue: '', isConnected: true,
    focus() { document.activeElement = this; },
    showModal() { this.open = true; },
    close(value) {
      if (!this.open) return;
      this.open = false;
      if (value !== undefined) this.returnValue = value;
      this.listeners.close?.();
    },
    append(...items) { this.children.push(...items); },
    replaceChildren(...items) { this.children = items; },
    setAttribute(name, value) { this.attributes[name] = value; },
    getAttribute(name) { return this.attributes[name]; },
    addEventListener(name, handler) { this.listeners[name] = handler; },
    get elements() { return ['overlayInput', 'portInput', 'lanInput', 'submit'].map(get); },
    querySelectorAll() { return ['overlayInput', 'portInput', 'lanInput', 'submit'].map(get); }
  });
  const get = id => {
    if (!nodes.has(id)) {
      nodes.set(id, node());
    }
    return nodes.get(id);
  };
  const staticNodes = [...sourceHTML.split('<script>')[0].matchAll(/<[^>]+data-i18n[^>]*>/g)].map(([tag]) => {
    const item = node();
    for (const [, name, value] of tag.matchAll(/(data-i18n(?:-[a-z-]+)?)="([^"]*)"/g)) {
      item.attributes[name] = value;
      if (name === 'data-i18n') item.dataset.i18n = value;
    }
    return item;
  });
  const document = {
    getElementById: get, hidden: true, activeElement: null, addEventListener() {},
    createElement: node, documentElement: {},
    querySelectorAll(selector) { return staticNodes.filter(item => selector.slice(1, -1) in item.attributes); }
  };
  const context = vm.createContext({
    location: {pathname: '/app/fncpn'},
    document, URLSearchParams, AbortController, setTimeout,
    Option: function(text,value) { this.textContent=text; this.value=value; },
    fetch: async (url,options) => {
      if (url.includes('/admin/cloudflare/')) {
        const value=url.includes('form-preview') ? {dirty:false,canSave:false,connectionEditable:true,baselineEditable:true,settings:cloudflareFixture,defaults:cloudflareFixture} : url.includes('/ipv6') ? {available:true} : {candidates:[],locations:{}};
        return {ok:true,json:async()=>value};
      }
      return fetch(url,options);
    },
    navigator: {languages: [language]},
    confirm: () => { throw new Error('native confirm must not be used'); }
  });
  vm.runInContext(script, context);
  function render(snapshot = sample) {
    context.sample = snapshot;
    vm.runInContext('renderSnapshot(sample)', context);
  }
  render();
  return {
    get, render,
    evaluate: code => vm.runInContext(code, context),
    remove: index => get('devices').children[index].children[6].children[0],
    reply: async accepted => get(accepted ? 'confirmationAccept' : 'confirmationCancel').listeners.click(),
    submit: () => get('networkForm').listeners.submit({preventDefault() {}})
  };
}

test('snapshot refresh preserves unsaved network fields', () => {
  const ui = page();
  ui.get('overlayInput').value = '172.20.0.0/24';
  ui.get('portInput').value = '51820';
  ui.get('lanInput').value = '192.168.1.0/24, 192.168.2.0/24';
  ui.render();
  assert.equal(ui.get('overlayInput').value, '172.20.0.0/24');
  assert.equal(ui.get('portInput').value, '51820');
  assert.equal(ui.get('lanInput').value, '192.168.1.0/24, 192.168.2.0/24');
});

test('refresh preserves applying and failed states', async () => {
  let reject;
  const ui = page(() => new Promise((_, failure) => { reject = failure; }));
  ui.get('lanInput').value = '192.168.2.0/24';
  const pending = ui.submit();
  const applying = ui.get('networkState').textContent;
  assert.equal(ui.get('lanInput').disabled, true);
  ui.render();
  assert.equal(ui.get('networkState').textContent, applying);
  reject(new Error('apply failed'));
  await pending;
  const failed = ui.get('networkState').textContent;
  assert.notEqual(failed, applying);
  ui.render();
  assert.equal(ui.get('networkState').textContent, failed);
  assert.equal(ui.get('networkError').textContent, 'apply failed');
  assert.equal(ui.get('lanInput').value, '192.168.2.0/24');
  assert.equal(ui.get('lanInput').disabled, false);
});

test('successful save fills committed settings, not a stale watch response', async () => {
  const settings = {...sample.settings, lanCIDRs: ['192.168.2.0/24']};
  const ui = page(async (_, options) => ({
    ok: true,
    json: async () => options?.method === 'PUT'
      ? {settings}
      : {changed: true, cursor: 'old', snapshot: sample}
  }));
  ui.get('lanInput').value = ' 192.168.2.0/24 ';
  await ui.submit();
  assert.equal(ui.get('lanInput').value, '192.168.2.0/24');
  assert.equal(ui.get('networkError').textContent, '');
  assert.equal(ui.get('submit').disabled, false);
});

test('HTTP error codes and root causes reach the management page', async () => {
  const ui = page(async () => ({
    ok: false, status: 403,
    json: async () => ({error: {
      code: 'PERMISSION_DENIED', message: 'request rejected',
      httpStatus: 403, detail: 'forbidden origin',
      operation: 'relay.handshake', requestId: 'request-123'
    }})
  }));
  await ui.submit();
  const text = ui.get('networkError').textContent;
  for (const part of ['PERMISSION_DENIED', '403', 'forbidden origin', 'relay.handshake', 'request-123']) {
    assert.ok(text.includes(part), `${part} missing from ${text}`);
  }
});

test('background network status errors are visible without replacing form errors', () => {
  const ui = page();
  ui.get('networkError').textContent = 'unsaved form error';
  ui.render({...sample, network: {...sample.network, lastError: {
    code: 'UNAVAILABLE', message: 'network apply failed',
    detail: 'nftables permission denied', operation: 'ipc.apply'
  }}});
  assert.match(ui.get('statusError').textContent, /nftables permission denied/);
  assert.equal(ui.get('networkError').textContent, 'unsaved form error');
  ui.render();
  assert.equal(ui.get('statusError').textContent, '');
});

const offline = {id: 'old-id', name: 'macos.shared', overlayAddress: '10.253.203.2/32', enabled: true, connectionState: 'disconnected'};
const online = {...offline, id: 'active-id', overlayAddress: '10.253.203.3/32', connectionState: 'connected'};
const populated = {...sample, devices: [offline, online, {...offline, id: 'unknown-id', connectionState: 'unknown'}]};
const snapshotResponse = snapshot => ({ok: true, status: 200, json: async () => ({cursor: 'next', changed: true, snapshot})});

test('only offline devices have an enabled delete button; stale snapshots disable all', () => {
  const ui = page();
  ui.render(populated);
  assert.equal(ui.remove(0).disabled, false);
  assert.equal(ui.remove(1).disabled, true);
  assert.equal(ui.remove(2).disabled, true);
  assert.match(ui.remove(0).attributes['aria-label'], /10\.253\.203\.2/);
  ui.render({...populated, network: {fresh: false}});
  for (const index of [0, 1, 2]) assert.equal(ui.remove(index).disabled, true);
});

test('delete confirmation cancellation and online guard send no request', async () => {
  let requests = 0;
  const ui = page(() => { requests++; });
  ui.render(populated);
  const pending = ui.remove(0).listeners.click();
  assert.equal(ui.get('confirmation').open, true);
  assert.equal(requests, 0);
  await ui.reply(false);
  await pending;
  await ui.remove(1).listeners.click();
  await ui.remove(2).listeners.click();
  assert.equal(requests, 0);
});

test('deletion uses ID, blocks duplicate submission, and preserves unsaved network fields', async () => {
  let release;
  let deletes = 0;
  const ui = page(async (url, options) => {
    if (options?.method === 'DELETE') {
      deletes++;
      assert.equal(url, '/app/fncpn/api/v1/admin/devices/old-id');
      return new Promise(resolve => { release = resolve; });
    }
    return snapshotResponse({...sample, devices: [online]});
  });
  ui.render({...sample, devices: [offline, online]});
  ui.get('lanInput').value = '192.168.2.0/24';
  const pending = ui.remove(0).listeners.click();
  assert.match(ui.get('confirmationMessage').textContent, /macos\.shared.*10\.253\.203\.2/);
  assert.equal(deletes, 0);
  await ui.reply(true);
  assert.equal(ui.remove(0).disabled, true);
  assert.equal(ui.remove(0).attributes['aria-busy'], 'true');
  assert.equal(ui.get('refresh').disabled, true);
  await ui.remove(0).listeners.click();
  ui.render({...sample, devices: [offline, online]});
  assert.equal(ui.remove(0).disabled, true);
  release({ok: true, status: 204});
  await pending;
  assert.equal(deletes, 1);
  assert.equal(ui.get('devices').children.length, 1);
  assert.match(ui.remove(0).attributes['aria-label'], /10\.253\.203\.3/);
  assert.equal(ui.get('lanInput').value, '192.168.2.0/24');
  assert.equal(ui.get('refresh').disabled, false);
});

test('backend refuses a reconnected device and error survives background snapshots', async () => {
  const reconnected = {...offline, connectionState: 'connected'};
  const ui = page(async (_, options) => options?.method === 'DELETE'
    ? {ok: false, status: 412, json: async () => ({error: {
      code: 'FAILED_PRECONDITION', message: 'device is online', requestId: 'delete-request'
    }})}
    : snapshotResponse({...sample, devices: [reconnected]}));
  ui.render({...sample, devices: [offline]});
  const pending = ui.remove(0).listeners.click();
  await ui.reply(true);
  await pending;
  assert.match(ui.get('deviceError').textContent, /FAILED_PRECONDITION.*device is online.*delete-request/);
  assert.equal(ui.remove(0).disabled, true);
  ui.render({...sample, devices: [reconnected]});
  assert.match(ui.get('deviceError').textContent, /delete-request/);
});

test('a snapshot started before deletion cannot restore the deleted row', async () => {
  let releaseOld;
  let snapshots = 0;
  const ui = page(async (_, options) => {
    if (options?.method === 'DELETE') return {ok: true, status: 204};
    if (++snapshots === 1) return new Promise(resolve => { releaseOld = resolve; });
    return snapshotResponse(sample);
  });
  ui.render({...sample, devices: [offline]});
  const oldRead = ui.evaluate('refresh()');
  const pending = ui.remove(0).listeners.click();
  await ui.reply(true);
  await pending;
  releaseOld(snapshotResponse({...sample, devices: [offline]}));
  await oldRead;
  assert.equal(ui.get('devices').children.length, 0);
});

test('successful deletion followed by refresh failure does not offer stale actions', async () => {
  const ui = page(async (_, options) => {
    if (options?.method === 'DELETE') return {ok: true, status: 204};
    throw new Error('snapshot unavailable');
  });
  ui.render({...sample, devices: [offline, {...online, connectionState: 'disconnected'}]});
  const pending = ui.remove(0).listeners.click();
  await ui.reply(true);
  await pending;
  assert.equal(ui.get('devices').children.length, 1);
  assert.equal(ui.remove(0).disabled, true);
  assert.match(ui.get('deviceError').textContent, /snapshot unavailable/);
});

test('confirmation observes state changes while open without issuing a delete', async () => {
  for (const state of ['connected', 'unknown', 'missing', 'unavailable']) {
    let requests = 0;
    const ui = page(() => { requests++; });
    ui.render({...sample, devices: [offline]});
    const pending = ui.remove(0).listeners.click();
    ui.render({
      ...sample,
      devices: state === 'missing' ? [] : [{...offline, connectionState: state === 'unavailable' ? 'disconnected' : state}],
      network: state === 'unavailable' ? {fresh: false} : sample.network
    });
    await ui.reply(true);
    await pending;
    assert.equal(requests, 0);
    assert.match(ui.get('deviceError').textContent, /已取消删除/);
  }
});

test('only one confirmation can be pending and closing does not reuse acceptance', async () => {
  const ui = page();
  const first = ui.evaluate('requestConfirmation("first", "message", "accept")');
  assert.equal(await ui.evaluate('requestConfirmation("second", "message", "accept")'), false);
  assert.equal(ui.get('confirmationTitle').textContent, 'first');
  await ui.reply(true);
  assert.equal(await first, true);
  const next = ui.evaluate('requestConfirmation("next", "message", "accept")');
  ui.get('confirmation').close();
  assert.equal(await next, false);
});

test('dialog initialization failure is visible and never sends a delete', async () => {
  let requests = 0;
  const ui = page(() => { requests++; });
  ui.render({...sample, devices: [offline]});
  ui.get('confirmation').showModal = () => { throw new Error('dialog unavailable'); };
  await ui.remove(0).listeners.click();
  assert.match(ui.get('deviceError').textContent, /dialog unavailable/);
  assert.equal(requests, 0);
});

test('Overlay change uses the same in-page confirmation before sending PUT', async () => {
  let updates = 0;
  const settings = {...sample.settings, overlayCIDR: '10.200.0.0/24'};
  const ui = page(async (_, options) => {
    if (options?.method === 'PUT') {
      updates++;
      return {ok: true, status: 200, json: async () => ({settings})};
    }
    return snapshotResponse({...sample, settings});
  });
  ui.get('overlayInput').value = settings.overlayCIDR;
  const canceled = ui.submit();
  assert.equal(ui.get('confirmation').open, true);
  assert.equal(updates, 0);
  await ui.reply(false);
  await canceled;
  assert.equal(updates, 0);
  const accepted = ui.submit();
  await ui.reply(true);
  await accepted;
  assert.equal(updates, 1);
  assert.equal(ui.get('overlayInput').value, settings.overlayCIDR);
});

test('non-admin caller sees a friendly notice instead of a snapshot permission error', async () => {
  let bootstrapCalls = 0;
  const ui = page(async url => {
    if (url === '/app/fncpn/api/v1/bootstrap') {
      bootstrapCalls++;
      return {ok: true, status: 200, json: async () => ({administrator: false})};
    }
    throw new Error(`snapshot must not be fetched for non-admin: ${url}`);
  });
  await ui.evaluate('boot()');
  assert.equal(bootstrapCalls, 1);
  assert.equal(ui.get('mainPanel').hidden, true);
  assert.equal(ui.get('accessDenied').hidden, false);
});

for (const [locale, expected] of [['zh-CN', '运行中'], ['zh-TW', '运行中'], ['en-US', 'Running'], ['de-DE', 'Running']]) {
  test(`UI language selection: ${locale}`, () => {
    const ui = page(undefined, locale);
    assert.equal(ui.get('statusText').textContent, expected);
    ui.evaluate('localizeDocument()');
    assert.equal(ui.evaluate('document.documentElement.lang'), locale.startsWith('zh') ? 'zh-CN' : 'en');
    const staticText = ui.evaluate("Array.from(document.querySelectorAll('[data-i18n]'), node => node.textContent).join('|')");
    assert.match(staticText, locale.startsWith('zh') ? /权限不足/ : /Access denied/);
    if (!locale.startsWith('zh')) assert.doesNotMatch(staticText, /[\u4e00-\u9fff]/);
    const portLabel = ui.evaluate("document.querySelectorAll('[data-i18n-aria-label]')[0].getAttribute('aria-label')");
    assert.equal(portLabel, locale.startsWith('zh') ? 'UDP 监听端口' : 'UDP listening port');
  });
}

test('English device actions, confirmation and parameter substitution preserve user data', async () => {
  const ui = page(undefined, 'en');
  const device = {id: 'd', name: '设备 {1} <img>', overlayAddress: '10.253.203.2/32', enabled: true, connectionState: 'disconnected'};
  ui.render({...sample, devices: [device]});
  assert.equal(ui.remove(0).title, 'Delete device');
  assert.equal(ui.remove(0).attributes['aria-label'], 'Delete 设备 {1} <img> (10.253.203.2/32)');
  const pending = ui.remove(0).listeners.click();
  assert.equal(ui.get('confirmationTitle').textContent, 'Delete device');
  assert.match(ui.get('confirmationMessage').textContent, /Delete device “设备 \{1\} <img>”/);
  await ui.reply(false);
  await pending;
  assert.equal(ui.evaluate("t('missing-key')"), 'missing-key');
});

test('errors have localized summaries, stable 2FA classification and original diagnostics', () => {
  for (const language of ['zh-CN', 'en']) {
    const ui = page(undefined, language);
    const result = ui.evaluate("describeFailure({code: 'TIMEOUT', message: 'remote timed out', requestId: 'request-123'})");
    assert.match(result, language === 'en' ? /The request timed out/ : /请求超时/);
    assert.match(result, /remote timed out/);
    assert.match(result, /request-123/);
    assert.match(ui.evaluate("describeFailure({code: 'FAILED_PRECONDITION', remoteCode: 'TWO_FACTOR_REQUIRED', message: 'arbitrary server text'})"),
      language === 'en' ? /two-factor authentication/ : /两步验证/);
  }
});

test('byte counts use the selected language format', () => {
  const ui = page(undefined, 'en-US');
  assert.equal(ui.evaluate('formatBytes(1536)'), '1.5 KiB');
  assert.equal(ui.evaluate('formatBytes(1048576)'), '1.0 MiB');
});

test('DNS settings save independently without requiring per-device records', async () => {
  let sent;
  const ui = page(async (url, options) => {
    assert.ok(url.endsWith('/api/v1/admin/networks'));
    sent = JSON.parse(options.body);
    return {ok: true, status: 200, json: async () => ({settings: {...sample.settings, ...sent}})};
  });
  ui.get('dnsSuffixInput').value = 'MyHome.FnCPN';
  await ui.get('dnsForm').listeners.submit({preventDefault() {}});
  assert.deepEqual(sent, {dnsSuffix: 'myhome.fncpn'});
  assert.equal(ui.get('dnsState').textContent, '设置已保存');
});

test('DNS test queries only IPv4 and displays source', async () => {
  const sent = [];
  const ui = page(async (url, options) => {
    assert.ok(url.endsWith('/api/v1/admin/dns-test'));
    const query = JSON.parse(options.body); sent.push(query);
    return {ok: true, status: 200, json: async () => ({result: query.type === 'A' ? 'answer' : 'nodata', source: 'mdns', resolvedName: 'abc.local', addresses: query.type === 'A' ? ['192.168.50.20'] : []})};
  });
  ui.get('dnsTestName').value = 'abc';
  await ui.get('dnsTestForm').listeners.submit({preventDefault() {}});
  assert.deepEqual(sent, [{name: 'abc', type: 'A'}]);
  assert.match(ui.get('dnsTestResult').textContent, /abc\.local.*192\.168\.50\.20.*mDNS/);
});

test('DNS uses the current FN ID and opens only the saved suffix', async () => {
 const ui=page(async(url,options)=>({ok:true,status:200,json:async()=> url.endsWith('/api/v1/admin/networks') ? {settings:{...sample.settings,...JSON.parse(options.body)}} : {upstreams:[],searchDomains:[]}}));
 ui.evaluate("applyNASHostname('mi-nuc'); location.search='?fnId=wrong&nasPort=9999'; initializeDNSIdentity({fnId:'home-nas',defaultDNSSuffix:'home-nas.fncpn',fnConnectState:'ready',managementState:'ready',managementScheme:'http',managementPort:5666})");
 assert.equal(ui.get('dnsSuffixInput').value,'home-nas.fncpn');
 assert.equal(ui.evaluate('nasURL'),'http://mi-nuc.home-nas.fncpn:5666/');
 assert.equal(ui.get('openNAS').textContent,'http://mi-nuc.home-nas.fncpn:5666/');
 ui.get('dnsSuffixInput').value='custom.fncpn';
 ui.get('dnsSuffixInput').listeners.input();
 assert.equal(ui.evaluate('nasURL'),'http://mi-nuc.home-nas.fncpn:5666/');
 assert.equal(ui.get('openNAS').textContent,'http://mi-nuc.home-nas.fncpn:5666/');
 await ui.get('dnsForm').listeners.submit({preventDefault(){}});
 assert.equal(ui.evaluate('nasURL'),'http://mi-nuc.custom.fncpn:5666/');
 ui.get('dnsReset').listeners.click();
 await ui.get('dnsForm').listeners.submit({preventDefault(){}});
 assert.equal(ui.evaluate('nasURL'),'http://mi-nuc.home-nas.fncpn:5666/');
 assert.equal(ui.get('openNAS').textContent,'http://mi-nuc.home-nas.fncpn:5666/');
});
test('DNS never invents an FN ID or NAS port',()=>{
 const ui=page();
 assert.equal(ui.get('dnsSuffixInput').value,'');
 assert.equal(ui.get('openNAS').attributes['aria-disabled'],'true');
 ui.evaluate("location.hostname='myhome.fnos.net'; initializeDNSIdentity()");
 assert.equal(ui.get('dnsSuffixInput').value,'');
 assert.equal(ui.get('openNAS').attributes['aria-disabled'],'true');
});
test('DNS form keeps automatic configuration out of the UI',()=>{
 const html=sourceHTML.split('<script>')[0];
 assert.doesNotMatch(html,/dnsUpstreamsInput|dnsSearchInput|dnsUpstreamState|解析诊断|高级 DNS 设置/);
});

test('NAS hostname supplies the default test name and preserves edits',()=>{
 const ui=page();
 ui.evaluate("applyNASHostname('mi-nuc')");
 assert.equal(ui.get('dnsTestName').value,'mi-nuc');
 assert.equal(ui.get('dnsTestName').placeholder,'mi-nuc');
 ui.get('dnsTestName').value='printer.local';
 ui.evaluate("applyNASHostname('mi-nuc')");
 assert.equal(ui.get('dnsTestName').value,'printer.local');
});

test('server metadata supports HTTPS and custom suffix despite FN ID failure',()=>{
 const ui=page();
 ui.evaluate("applyNASHostname('mi-nuc'); savedDNSSuffix='custom.fncpn'; dnsAutomatic=false; byId('dnsSuffixInput').value=savedDNSSuffix; initializeDNSIdentity({fnConnectState:'unavailable',managementState:'ready',managementScheme:'https',managementPort:7443})");
 assert.equal(ui.get('dnsSuffixInput').value,'custom.fncpn');
 assert.equal(ui.evaluate('nasURL'),'https://mi-nuc.custom.fncpn:7443/');
 assert.equal(ui.get('openNAS').attributes['aria-disabled'],'false');
});
test('unconfigured FN Connect is distinguished from a temporary read failure',()=>{
 const ui=page();
 ui.evaluate("initializeDNSIdentity({fnConnectState:'not-configured',managementState:'ready',managementScheme:'http',managementPort:5666})");
 assert.match(ui.get('dnsState').textContent,/尚未配置 FN Connect/);
 ui.evaluate("initializeDNSIdentity({fnConnectState:'unavailable',managementState:'unavailable'})");
 assert.match(ui.get('dnsState').textContent,/暂时无法读取/);
});

test('IPv4 errors retain friendly address diagnostics and real failures',async()=>{
 for (const addressFiltered of [true,false]) {
  const ui=page(async(url,options)=>{
   assert.equal(JSON.parse(options.body).type,'A');
   return {ok:false,status:503,json:async()=>({error:{code:'UNAVAILABLE',remoteCode:addressFiltered?'DNS_NO_REACHABLE_ADDRESS':'',message:addressFiltered?'DNS answer has no address in enabled networks':'upstream timeout',requestId:'request-123'}})};
  });
  ui.get('dnsTestName').value='device';
  await ui.get('dnsTestForm').listeners.submit({preventDefault(){}});
  assert.match(ui.get('dnsTestResult').textContent,addressFiltered?/IPv4: 未找到当前连接可用的地址/:/IPv4: 解析失败/);
  assert.doesNotMatch(ui.get('dnsTestResult').textContent,/IPv6|UNAVAILABLE|request-123/);
  assert.equal(ui.get('dnsTestDetails').hidden,false);
  assert.match(ui.get('dnsTestError').textContent,/request-123/);
 }
});

test('unloaded TCP algorithm shows system and opens SSH instructions without changing saved preference', async () => {
  const loaded = {...sample, cloudflareTCPModule: 'loaded', cloudflareTCPBootLoad: true, cloudflare: {tcp: {state:'ready', algorithm:'system'}}};
  const ui = page(async () => ({ok:true,json:async()=>({changed:true,cursor:'loaded',snapshot:loaded})}));
  const select = ui.get('cloudflareAlgorithm');
  assert.equal(select.value, 'system');
  assert.equal(ui.get('cloudflareCustomAlgorithmOption').textContent, 'FnCPN 专用算法（未加载）');
  select.value = 'fncpn';
  select.listeners.change();
  assert.equal(select.value, 'system');
  assert.equal(ui.get('cloudflareAlgorithmDialog').open, true);
  assert.match(ui.get('cloudflareAlgorithmCommand').textContent, /enable --persist$/);
  assert.equal(ui.evaluate('readCloudflareForm().tcp.algorithm'), 'fncpn');
  await ui.get('cloudflareAlgorithmCheck').listeners.click();
  assert.equal(ui.get('cloudflareAlgorithmDialog').open, false);
  assert.equal(select.value, 'system');
  select.value = 'fncpn';
  select.listeners.change();
  assert.equal(select.value, 'fncpn');
  assert.equal(ui.get('cloudflareAlgorithmDialog').open, false);
  assert.equal(ui.evaluate('readCloudflareForm().tcp.algorithm'), 'fncpn');
});

test('autoload configuration can be removed even if the TCP module failed to load', async () => {
  const unloaded = {...sample, cloudflareTCPModule:'not-loaded'};
  const ui = page(async () => ({ok:true,json:async()=>({changed:true,cursor:'unloaded',snapshot:unloaded})}));
  ui.render({...unloaded,cloudflareTCPBootLoad:true});
  assert.equal(ui.get('cloudflareAlgorithmUnload').hidden,false);
  ui.get('cloudflareAlgorithmUnload').listeners.click();
  assert.match(ui.get('cloudflareAlgorithmCommand').textContent,/disable$/);
  await ui.get('cloudflareAlgorithmCheck').listeners.click();
  assert.equal(ui.get('cloudflareAlgorithmDialog').open,false);
  assert.equal(ui.get('cloudflareAlgorithmUnload').hidden,true);
});
