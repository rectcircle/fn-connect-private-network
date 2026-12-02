import { tr } from '../platform/Messages';
import { EntryRow, EntryStep, EntryView } from '../controller/EntryModels';

@Component
export struct EntryMetric {
 @Prop value: EntryRow;
 @Builder private speed(label: string, value: number | undefined) {
  Column({space:4}) {
   Text(tr(label)).fontSize(12).fontColor($r('app.color.secondary'))
   Text(value===undefined?'—':value.toFixed(2)+' Mbps').fontSize(20).fontWeight(FontWeight.Bold).maxLines(1)
  }.alignItems(HorizontalAlign.Start).layoutWeight(1)
 }
 build(){
  Column({space:12}) {
   Scroll(){Row({space:6}){
    if(this.value.family){Text(this.value.family==='4'?'IPv4':this.value.family==='6'?'IPv6':this.value.family).fontSize(13).fontColor($r('app.color.secondary')).flexShrink(0)}
    Text(this.value.ip).fontSize(14).fontWeight(FontWeight.Medium).flexShrink(0)
    if(this.value.location){Text('· '+this.value.location).fontSize(13).fontColor($r('app.color.secondary')).flexShrink(0)}
    if(this.value.recommended){Text(tr('推荐')).fontSize(12).fontColor($r('app.color.primary')).flexShrink(0)}
   }}.align(Alignment.Start).scrollable(ScrollDirection.Horizontal).scrollBar(BarState.Auto).width('100%').height(24)
   Row({space:16}){this.speed('下载',this.value.downloadMbps);this.speed('上传',this.value.uploadMbps)}.width('100%')
   Text((this.value.state==='failed'?'⚠ ':this.value.state==='complete'?'✓ ':this.value.state==='running'?'◉ ':'')+tr(this.value.status))
    .fontSize(13).fontColor(this.value.state==='failed'?$r('app.color.danger'):this.value.state==='running'?$r('app.color.primary'):$r('app.color.secondary'))
    .width('100%').onClick(()=>{if(this.value.detail){AlertDialog.show({message:this.value.detail,confirm:{value:tr('知道了'),action:()=>{}}});}})
  }.alignItems(HorizontalAlign.Start).width('100%').padding(12).backgroundColor($r('app.color.surface')).borderRadius(8)
 }
}

@Component
export struct EntryProgress {
 @Prop view: EntryView;
 build(){
  Column({space:12}){
   Scroll(){Row({space:18}){
    ForEach(this.view.steps??[],(step:EntryStep)=>{
     Row({space:5}){
      Text(step.state==='complete'?'✓':step.state==='running'?'◉':step.state==='failed'?'⚠':'○').fontSize(14).height(24).fontColor(step.state==='running'?$r('app.color.primary'):step.state==='complete'?$r('app.color.success'):$r('app.color.secondary'))
      Text(tr(step.label)).fontSize(13).fontWeight(FontWeight.Medium).height(24).fontColor(step.state==='running'?$r('app.color.primary'):step.state==='complete'?$r('app.color.success'):$r('app.color.secondary'))
     }.height(24).flexShrink(0).alignItems(VerticalAlign.Center)
    },(step:EntryStep)=>step.label+step.state)
   }.alignItems(VerticalAlign.Center)}.align(Alignment.Start).scrollable(ScrollDirection.Horizontal).scrollBar(BarState.Auto).width('100%').height(32)
   Text(tr(this.view.scope)).fontSize(12).fontColor($r('app.color.secondary')).width('100%')
   if(this.view.summary){Text(tr(this.view.summary)).fontSize(13).width('100%')}
   ForEach(this.view.rows??[],(row:EntryRow)=>{EntryMetric({value:row})},(row:EntryRow)=>row.id+JSON.stringify(row))
  }.alignItems(HorizontalAlign.Start).padding(12).width('100%').backgroundColor($r('app.color.page_background'))
   .border({width:1,color:$r('app.color.divider')}).borderRadius(10)
 }
}
