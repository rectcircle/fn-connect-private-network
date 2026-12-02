import { Client } from '../platform/Client';
import { tr } from '../platform/Messages';
import { EntryMetric, EntryProgress } from './EntryMeasurement';
import { SettingsTest } from '../controller/SettingsTest';
import { EntrySnapshot, EntryPreview, EntryEditPreview, EntryApplyPreview, EntryRow, EntryAddress, EntryStep, EntryRecord, EntryView } from '../controller/EntryModels';


@Component
export struct EntrySettings {
 client: Client = new Client('',false);
 @State snapshot: EntrySnapshot | undefined = undefined;
 @State report: EntrySnapshot | undefined = undefined;
 @State family: number = 0;
 @State prefix: string = '';
 @State prefixes: string[] = [];
 @State fixed: string = '';
 @State address: string = '';
 @State busy: boolean = false;
 @State notice: string = '';
 @State entryHint: boolean = false;
 @State selected: string = '';
 @State progress: EntrySnapshot | undefined = undefined;
 private stream: SettingsTest | undefined;
 private timer: number = -1;
 private disposed: boolean = false;
 private loading: boolean = false;
 private editing: boolean = false;
 private generation: number = 0;
 aboutToAppear(): void { this.disposed=false;this.load();this.timer=setInterval(()=>{this.load();},2000); }
 aboutToDisappear(): void { this.disposed=true;this.generation++;this.stream?.cancel();if(this.timer>=0){clearInterval(this.timer);} }
 private async load(): Promise<void> {
  if(this.disposed||this.busy||this.loading||this.editing||this.report){return;}this.loading=true;
  try {const s=await this.client.call<EntrySnapshot>('cloudflare-entry');if(this.disposed){return;}this.snapshot=s;this.family=s.controls.editor.family==='6'?1:0;this.prefix=s.controls.editor.prefix??'';this.prefixes=s.controls.editor.prefixes??[];this.fixed=(s.controls.editor.fixed??'')+(s.controls.editor.separator??'');this.address=s.controls.editor.suffix??'';}
  catch(e){if(!this.disposed){this.notice=(e as Error).message;}}finally{this.loading=false;}
 }
 private async mode(index: number): Promise<void> {this.editing=false;try{await this.client.call<Object>('entry-selection',{fnId:this.snapshot?.fnId??'',mode:['auto','performance','saving','manual','dns'][index]});await this.load();}catch(e){this.notice=(e as Error).message;} }
 private async changeFamily(index: number): Promise<void> {this.family=index;this.editing=true;try{const e=await this.client.call<EntryAddress>('cloudflare-address',{family:index===1?'6':'4'});this.prefix=e.prefix??'';this.address='';this.prefixes=e.prefixes??[];this.fixed=(e.fixed??'')+(e.separator??'');}catch(e){this.notice=(e as Error).message;} }
 private async changePrefix(value:string):Promise<void>{this.prefix=value;this.address='';this.editing=true;try{const e=await this.client.call<EntryAddress>('cloudflare-address',{family:this.family===1?'6':'4',prefix:value});this.fixed=(e.fixed??'')+(e.separator??'');}catch(e){this.notice=(e as Error).message;}}
 private async save(): Promise<void> {
  this.editing=false;try {const p=await this.client.call<EntryEditPreview>('prepare-cloudflare-entry',{fnId:this.snapshot?.fnId??'',address:{family:this.family===1?'6':'4',prefix:this.prefix,suffix:this.address}});if(p.editor.error){this.notice=p.editor.error;return;}if(!p.changed){return;}
  const apply=async()=>{try{await this.client.call<Object>('set-cloudflare-entry',{fnId:this.snapshot?.fnId??'',manualAddress:true,settings:p.settings,expectedSettings:p.previous});await this.load();}catch(e){this.notice=(e as Error).message;}};
  if(p.confirm){AlertDialog.show({title:tr('应用入口设置？'),message:tr('当前使用 Cloudflare 时会立即重新连接，正在进行的访问可能中断。'),primaryButton:{value:tr('取消'),action:()=>{this.load();}},secondaryButton:{value:tr('应用'),action:()=>{apply();}}});}else{await apply();}
  }catch(e){this.notice=(e as Error).message;}
 }
 private async choose(): Promise<void> {if(this.stream){this.stream.cancel();return;}try{const p=await this.client.call<EntryPreview>('measurement-preview',{kind:'entry'});AlertDialog.show({title:tr(p.title),message:p.messages.map((v:string)=>tr(v)).join('\n\n'),primaryButton:{value:tr('取消'),action:()=>{}},secondaryButton:{value:tr('开始测试'),action:()=>{this.run(p);}}});}catch(e){this.notice=(e as Error).message;} }
 private async run(preview: EntryPreview): Promise<void> {
  const generation=++this.generation;const stream=new SettingsTest();this.stream=stream;this.busy=true;this.notice='';let last:EntrySnapshot|undefined;
  try{await stream.stream(this.client,preview.action,'',(raw:string)=>{const s=JSON.parse(raw) as EntrySnapshot;last=s;if(!this.disposed&&this.generation===generation){this.progress=s;}return s.stage==='completed';});if(!this.disposed&&this.generation===generation&&preview.review&&last?.stage==='completed'){this.report=last;this.selected=last.view.rows.find((r:EntryRow)=>r.recommended)?.ip??'';}}
  catch(e){if(!this.disposed){this.notice=(e as Error).message;}}
  finally{if(this.generation===generation){this.stream=undefined;this.busy=false;if(!this.report){this.progress=undefined;}await this.load();}}
 }
 private finish(): void {this.report=undefined;this.progress=undefined;this.selected='';this.load();}
 private async apply(): Promise<void> {if(!this.report||!this.selected){return;}try{const p=await this.client.call<EntryApplyPreview>('prepare-entry-application',{fnId:this.report.fnId,ip:this.selected,testedAt:this.report.testedAt});if(!p.changed){AlertDialog.show({message:tr(p.title),confirm:{value:tr('知道了'),action:()=>{this.finish();}}});return;}
 const apply=async()=>{try{await this.client.call<Object>('set-cloudflare-entry',{fnId:p.request.fnId,settings:p.request.settings,expectedSettings:p.request.expectedSettings,expectedReportAt:p.request.expectedReportAt});this.finish();}catch(e){this.notice=(e as Error).message;this.finish();}};
 if(p.confirm){AlertDialog.show({title:tr(p.title),message:tr(p.message),primaryButton:{value:tr('取消'),action:()=>{this.finish();}},secondaryButton:{value:tr('应用所选入口'),action:()=>{apply();}}});}else{await apply();}
 }catch(e){this.notice=(e as Error).message;this.finish();}}
 @Builder private row(value: EntryRow){EntryMetric({value:value})}
 @Builder private entryHelp() {
  Text(tr('选择本设备连接当前 NAS 时使用的 Cloudflare 入口 IP。可由客户端自动选择，也可手动指定。仅在使用 Cloudflare 隧道时生效。')).fontSize(13).width(280).padding(14)
 }
 build(){Column({space:12}){
  Row({space:8}){
   Text(tr('Cloudflare 入口配置')).fontSize(20).fontWeight(FontWeight.Bold)
   Button('?').type(ButtonType.Circle).width(28).height(28).backgroundColor($r('app.color.control_background')).fontColor($r('app.color.secondary'))
    .accessibilityText(tr('说明'))
    .onClick(() => { this.entryHint = !this.entryHint; }).onHover((hover: boolean) => { this.entryHint = hover; })
    .bindPopup(this.entryHint, { builder: this.entryHelp, placement: Placement.Bottom, onStateChange: (event) => { this.entryHint = event.isVisible; } })
  }.width('100%')
  if(this.snapshot){
   Text(tr('IP 版本')).fontSize(13)
   Select(this.snapshot.controls.familyTitles.map((title:string):SelectOption=>({value:tr(title)}))).selected(this.snapshot.controls.editor.pending?-1:this.family).value(this.snapshot.controls.editor.pending?tr(this.snapshot.controls.editor.placeholder??'待选择'):(this.snapshot.controls.familyTitles[this.family]??'')).enabled(this.snapshot.controls.editable&&!this.busy).onSelect((i:number)=>{this.changeFamily(i);}).width('100%')
   Text(tr('网段')).fontSize(13)
   Select(this.prefixes.map((value:string):SelectOption=>({value:value}))).value(this.prefix||tr('待选择')).enabled(this.snapshot.controls.editable&&!this.busy).onSelect((i:number,value:string)=>{this.changePrefix(value);}).width('100%')
   Text(tr('入口 IP')).fontSize(13)
   Row({space:8}){
   Text(this.fixed).fontSize(13)
   TextInput({text:this.address,placeholder:tr(this.snapshot.controls.editor.placeholder??'填写地址后缀或粘贴完整 IP')}).enabled(this.snapshot.controls.editable&&!this.busy).onChange((v:string)=>{this.address=v;this.editing=true;}).onSubmit(()=>{this.save();}).onBlur(()=>{if(this.editing&&this.address){this.save();}}).layoutWeight(1)
   }.width('100%')
   Text(tr('入口选择')).fontSize(13)
   Select(this.snapshot.controls.selection.titles.map((title:string):SelectOption=>({value:tr(title)}))).selected(this.snapshot.controls.selection.index).value(tr(this.snapshot.controls.selection.titles[this.snapshot.controls.selection.index]??'')).enabled(!this.busy&&this.snapshot.controls.selection.available).onSelect((i:number)=>{this.mode(i);}).width('100%')
   Text(tr(this.snapshot.controls.selection.description)).fontColor($r('app.color.secondary')).fontSize(12)
   if(this.busy||this.snapshot.controls.action){Button(tr(this.busy?'取消入口测试':this.snapshot.controls.action)).onClick(()=>{this.choose();})}
   if(this.snapshot.controls.current){Text(tr('当前入口最新测试结果')).fontSize(13).fontWeight(FontWeight.Medium).fontColor($r('app.color.secondary'));this.row(this.snapshot.controls.current)}else{Text(tr(this.snapshot.controls.status??'')).fontSize(12)}
  }
  if(!this.report){if(this.progress){EntryProgress({view:this.progress.view})}else if(this.snapshot?.controls.progress){EntryProgress({view:this.snapshot.controls.progress})}}
  if(this.report){Column({space:8}){ForEach(this.report.view.rows,(row:EntryRow)=>{Row(){Radio({value:row.ip,group:'entry-result'}).checked(this.selected===row.ip).enabled(!!row.eligible&&!this.report?.applyBlocked).onChange((yes:boolean)=>{if(yes){this.selected=row.ip;}});this.row(row)}},(row:EntryRow)=>row.id+JSON.stringify(row));Row({space:12}){Button(tr('保留当前配置')).onClick(()=>{this.finish();});Button(tr('应用所选入口')).enabled(!!this.selected&&!this.report.applyBlocked).onClick(()=>{this.apply();})}}}
  if(this.snapshot){Text(tr('最近入口记录')).fontWeight(FontWeight.Bold).width('100%');ForEach((this.snapshot.controls.history??[]).slice().reverse(),(record:EntryRecord)=>{Column({space:4}){Text(record.at+' · '+tr(record.outcome)+' · '+tr(record.reason)).fontSize(12);Text(record.transition).fontSize(13);if(record.metrics){this.row(record.metrics)}}.alignItems(HorizontalAlign.Start)},(record:EntryRecord)=>record.at)}
  if(this.notice){Text(this.notice).fontColor($r('app.color.danger')).fontSize(12)}
 }.width('100%').alignItems(HorizontalAlign.Start).padding(16).backgroundColor($r('app.color.control_background')).borderRadius(12)}
}
