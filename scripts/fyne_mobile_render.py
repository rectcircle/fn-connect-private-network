"""Pinned mobile renderer overlay: pre-upload menu text/images without publishing it."""
from pathlib import Path


def prepare(source: Path, local: Path):
    canvas_path = local / 'internal/driver/mobile/canvas.go'
    text = canvas_path.read_text()
    marker = 'type canvas struct {'
    if text.count(marker) != 1:
        raise SystemExit('Review Fyne mobile canvas overlay')
    text = text.replace(marker, marker + '\n prewarmObjects []fyne.CanvasObject\n perfObserver func(string,time.Duration,int)\n', 1)
    focus_marker='\t\tif wid, ok := co.(fyne.Focusable); !ok || wid != c.Focused() {\n\t\t\tc.Unfocus()\n\t\t}'
    if text.count(focus_marker)!=1:raise SystemExit('Review keyboard tap focus hook')
    text=text.replace(focus_marker,'''
        if wid, ok := co.(fyne.Focusable); !ok || wid != c.Focused() {
            policy,deferFocus:=co.(interface{DeferUnfocusOnTap() bool})
            if !deferFocus || !policy.DeferUnfocusOnTap() {c.Unfocus()}
        }''',1)

    # Touch feedback is not a drag handler. Once movement exceeds Fyne's
    # threshold, find the enclosing draggable (e.g. Scroll), cancel the child's
    # pressed state, and suppress taps for the rest of this pointer gesture.
    drag_match = """		if _, ok := object.(fyne.Draggable); ok {
			return true
		} else if _, ok := object.(mobile.Touchable); ok {
			return true
		}

		return false"""
    if text.count(drag_match) != 1:
        raise SystemExit('Review mobile drag arbitration hook')
    text = text.replace(drag_match, """        _, draggable := object.(fyne.Draggable)
        _, longPress := object.(interface{ MobileLongPressDrag() })
        return draggable && !longPress""", 1)
    scroll_match = '\tvar scrollOtherDirection fyne.CanvasObject'
    if text.count(scroll_match) != 1:
        raise SystemExit('Review mobile long-press drag hook')
    text = text.replace(scroll_match, """    if heldForDrag {
        held, heldPos, _ := c.findObjectAtPositionMatching(previousPos, func(object fyne.CanvasObject) bool {
            _, longPress := object.(interface{ MobileLongPressDrag() })
            _, draggable := object.(fyne.Draggable)
            return longPress && draggable
        })
        if held != nil {
            co, objPos = held, heldPos.Add(fyne.NewPos(deltaX, deltaY))
        }
    }
""" + scroll_match, 1)
    text = text.replace('type canvas struct {', 'type canvas struct {\n gestureMoved map[int]bool\n longPressRows map[int]*fncpnLongPressRow\n', 1)
    down = 'func (c *canvas) tapDown(pos fyne.Position, tapID int) {'
    if text.count(down) != 1:
        raise SystemExit('Review mobile gesture start hook')
    text = text.replace(down, down + """
        if c.gestureMoved == nil {c.gestureMoved = make(map[int]bool)}
        c.gestureMoved[tapID] = false
        c.fncpnStartLongPress(tapID, pos)""", 1)
    movement = '\tc.lastTapDownPos[tapID] = pos\n\toffset :='
    if text.count(movement) != 1:
        raise SystemExit('Review mobile gesture movement hook')
    text = text.replace(movement, '\theldForDrag := !c.gestureMoved[tapID] && time.Since(c.lastTapDown[tapID]) >= tapSecondaryDelay\n\tif !heldForDrag && !c.gestureMoved[tapID] { c.fncpnEndLongPress(tapID) }\n\tc.gestureMoved[tapID] = true\n' + movement, 1)
    up = 'func (c *canvas) tapUp('
    start = text.index(up)
    body = text.index(') {', start) + len(') {')
    text = text[:body] + '\n defer delete(c.gestureMoved, tapID)\n defer c.fncpnEndLongPress(tapID)\n' + text[body:]
    duration = '\tduration := time.Since(c.lastTapDown[tapID])'
    if text.count(duration) != 1:
        raise SystemExit('Review mobile gesture release hook')
    text = text.replace(duration, """    if c.gestureMoved[tapID] {
        if touch := c.touched[tapID]; touch != nil {
            touch.TouchCancel(&mobile.TouchEvent{PointEvent: fyne.PointEvent{AbsolutePosition: pos}, ID: tapID})
            c.touched[tapID] = nil
        }
        return
    }
""" + duration, 1)

    text = text.replace('type canvas struct {', 'type canvas struct {\n gestureMotion map[int]*fncpnMotion\n momentum []*fncpnCoast\n', 1)
    text = text.replace(down, down + '\n c.fncpnStopMomentum()\n if c.gestureMotion != nil {delete(c.gestureMotion,tapID)}\n c.fncpnRecordMotion(tapID,pos,time.Now())\n', 1)
    move = 'func (c *canvas) tapMove('
    start = text.index(move)
    body = text.index(') {', start) + len(') {')
    text = text[:body] + '\n c.fncpnRecordMotion(tapID,pos,time.Now())\n' + text[body:]
    text = text.replace('defer delete(c.gestureMoved, tapID)', 'defer delete(c.gestureMoved, tapID)\n defer delete(c.gestureMotion,tapID)', 1)
    # The release callback starts momentum; do not replay the final finger delta.
    start = text.index('func (c *canvas) tapUp(')
    text = text[:start] + text[start:].replace('ev := &fyne.DragEvent{Dragged: previousDelta}', '_ = previousDelta\n ev := &fyne.DragEvent{}', 1)

    text += '''
type fncpnLongPressRow struct {
 row interface{ SetMobileLongPressActive(bool) }
 timer *time.Timer
}

func (c *canvas) fncpnStartLongPress(id int, pos fyne.Position) {
 c.fncpnEndLongPress(id)
 object, _, _ := c.findObjectAtPositionMatching(pos, func(object fyne.CanvasObject) bool {
  _, ok := object.(interface{ SetMobileLongPressActive(bool) })
  return ok
 })
 if object == nil { return }
 if c.longPressRows == nil { c.longPressRows = make(map[int]*fncpnLongPressRow) }
 press := &fncpnLongPressRow{row: object.(interface{ SetMobileLongPressActive(bool) })}
 c.longPressRows[id] = press
 press.timer = time.AfterFunc(tapSecondaryDelay, func() {
  fyne.Do(func() {
   if c.longPressRows[id] == press && object.Visible() { press.row.SetMobileLongPressActive(true) }
  })
 })
}

func (c *canvas) fncpnEndLongPress(id int) {
 if press := c.longPressRows[id]; press != nil {
  delete(c.longPressRows, id)
  press.timer.Stop()
  press.row.SetMobileLongPressActive(false)
 }
}

// Prewarm queues detached menu primitives for the next real GL frame.
// Call on the Fyne event goroutine. No temporary overlay or focus change.
func (c *canvas) SetPerfObserver(observer func(string,time.Duration,int)) {c.perfObserver=observer;textpaint.SetFontPerfObserver(observer)}
func (c *canvas) Prewarm(root fyne.CanvasObject) {
 for _,queued:=range c.prewarmObjects {if queued==root{return}}
 c.prewarmObjects=append(c.prewarmObjects,root)
 c.SetDirty()
}
func (c *canvas) warmPrimitives() {
 roots:=c.prewarmObjects
 if len(roots)==0{return}
 started:=time.Now();primitives:=0
 c.prewarmObjects=nil
 for _,root:=range roots {
  intdriver.WalkVisibleObjectTree(root,func(obj fyne.CanvasObject,pos,clipPos fyne.Position,clipSize fyne.Size) bool {
   switch obj.(type) {
   case *canvaspkg.Text,*canvaspkg.Image:
    primitives++
    c.Painter().Paint(obj,fyne.NewPos(0,0),c.Size(),nil)
   }
   return false
  },nil)
 }
 if c.perfObserver!=nil {c.perfObserver("warm.completed",time.Since(started),primitives)}
 slog.Info("mobile menu textures warmed","primitives",primitives,"elapsed_ms",time.Since(started).Milliseconds())
}
'''
    text = text.replace('"fyne.io/fyne/v2"', '"fyne.io/fyne/v2"\n "log/slog"\n canvaspkg "fyne.io/fyne/v2/canvas"\n textpaint "fyne.io/fyne/v2/internal/painter"', 1)
    canvas_path.chmod(0o644)
    # A stationary hold on a primary-only control must not disappear merely
    # because the framework's secondary-click timer elapsed.
    text=text.replace('if duration < tapSecondaryDelay {', '_, hasSecondary := co.(fyne.SecondaryTappable)\n if duration < tapSecondaryDelay || !hasSecondary {', 1)
    canvas_path.write_text(text)
    momentum_path = local / 'internal/driver/mobile/fncpn_scroll_momentum.go'
    momentum_path.parent.chmod(0o755)
    if momentum_path.exists(): momentum_path.chmod(0o644)
    momentum_path.write_text((Path(__file__).parent / 'fyne/scroll_momentum.go.in').read_text())
    path = local / 'internal/driver/mobile/driver.go'
    text = path.read_text()
    marker = '\td.paintWindow(w, newSize)'
    if text.count(marker) != 1:
        raise SystemExit('Review Fyne mobile paint overlay')
    text = text.replace(marker, '''
 // Upload detached menu text/icons on the active GL context, then clear and
 // render the normal page before Publish. Warm-up pixels never reach display.
 c.Painter().SetOutputSize(d.currentSize.WidthPx,d.currentSize.HeightPx)
 c.warmPrimitives()
''' + marker, 1)
    if text.count('\n\tapp.BeginPaint()')!=1 or text.count('\n\td.app.Publish()')!=1:
        raise SystemExit('Review Fyne paint diagnostic boundaries')
    text=text.replace('\n\tapp.BeginPaint()', '\n\tpaintStarted:=time.Now()\n\tapp.BeginPaint()',1)
    text=text.replace('\n\td.app.Publish()', '\n\td.app.Publish()\n if c.perfObserver!=nil {c.perfObserver("frame.published",time.Since(paintStarted),0)}',1)
    # Foreground re-entry needs a repaint, not invalidating all warmed glyphs.
    text = text.replace('c.Content().Refresh()', 'c.Refresh(c.Content())', 1)
    release_start = text.index('func (d *driver) tapUpCanvas(')
    callback = text.index('\t}, func(wid fyne.Draggable, ev *fyne.DragEvent) {',release_start)
    release_end = text.index('\n\t})\n}',callback)
    text = text[:callback] + '\t}, func(wid fyne.Draggable, ev *fyne.DragEvent) {\n w.canvas.fncpnReleaseDrag(wid,ev,int(tapID))' + text[release_end:]
    if 'math.' not in text: text=text.replace('\n\t"math"','',1)
    text='\n'.join(line for line in text.split('\n') if not line.lstrip().startswith(('tapMoveDecay ', 'tapMoveEndThreshold ')))
    path.chmod(0o644)
    path.write_text(text)

    path=local/'internal/painter/font.go'
    text=path.read_text()
    text=text.replace('"bytes"','"bytes"\n "fmt"\n "time"',1)
    marker='func loadMeasureFont(data fyne.Resource) *font.Face {'
    if text.count(marker)!=1:raise SystemExit('Review font diagnostic hook')
    original='''func loadMeasureFont(data fyne.Resource) *font.Face {
	loaded, err := font.ParseTTF(bytes.NewReader(data.Content()))
	if err != nil {
		fyne.LogError("font load error", err)
		return nil
	}

	return loaded
}'''
    if text.count(original)!=1:raise SystemExit('Review parsed font cache hook')
    text=text.replace(original,'func loadMeasureFont(data fyne.Resource) *font.Face {return fncpnLoadMeasureFont(data)}',1)
    # The source no longer uses bytes after parsing moves into the shared cache.
    text=text.replace('\t"bytes"\n','',1)
    text=text.replace('func ClearFontCache() {','func ClearFontCache() {\n fncpnClearParsedFonts()',1)
    marker='val, ok := fontCache.Load(cacheID{style: style, scope: scope})\n\tif !ok {'
    if text.count(marker)!=1:raise SystemExit('Review font scope diagnostic hook')
    text=text.replace(marker,marker+'\n if observer:=fontPerfObserver();observer!=nil {observer(fmt.Sprintf("font.miss:scope=%s:style=%+v",scope,style),0,0)}\n',1)
    text+='''
var fontPerf struct {sync.RWMutex; observer func(string,time.Duration,int)}
func SetFontPerfObserver(observer func(string,time.Duration,int)) {fontPerf.Lock();fontPerf.observer=observer;fontPerf.Unlock()}
func fontPerfObserver() func(string,time.Duration,int) {fontPerf.RLock();observer:=fontPerf.observer;fontPerf.RUnlock();return observer}
'''
    path.chmod(0o644);path.write_text(text)

    cache_path=local/'internal/painter/fncpn_parsed_font_cache.go'
    cache_path.parent.chmod(0o755)
    if cache_path.exists():cache_path.chmod(0o644)
    cache_path.write_text((Path(__file__).parent/'fyne/parsed_font_cache.go.in').read_text())
