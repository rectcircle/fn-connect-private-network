#!/usr/bin/env python3
"""Render actual AppKit settings with fixtures; never contacts the installed daemon."""
import argparse
import pathlib
import plistlib
import subprocess
import tempfile

ROOT = pathlib.Path(__file__).resolve().parent.parent
parser = argparse.ArgumentParser()
parser.add_argument('--scenes', default='', help='Comma-separated fixture names; empty renders all')
parser.add_argument('--output', type=pathlib.Path, default=ROOT / 'dist/settings-preview')
args = parser.parse_args()
args.output.mkdir(parents=True, exist_ok=True)
source = (ROOT / 'apps/macos/FnCPNApp.swift').read_text(encoding='utf-8')
source = source.replace('@main\nprivate final class AppDelegate', 'private final class AppDelegate')
start = source.index('private final class LinkSettingsController')
insert = source.index('    required init?(coder:', start)
fixture = r'''
    func renderPreview(_ name: String, directory: String, width: CGFloat, dark: Bool = false) {
        NSApp.appearance = NSAppearance(named: dark ? .darkAqua : .aqua)
        window!.appearance = NSApp.appearance
        window!.setContentSize(NSSize(width: width, height: 720))
        fnID = "Home NAS"; currentPath = "fn-connect"
        links = [["link":"ipv6","enabled":true],["link":"fn-connect","enabled":true],["link":"cloudflare","enabled":true]]
        let editor: [String: Any] = ["family":"4","prefixes":["104.16.0.0/13"],"prefix":"104.16.0.0/13","fixed":"104","separator":".","suffix":"17.145.157"]
        let controls: [String: Any] = ["editor":editor,"editable":!name.contains("cf-smart"),"action":"触发选择","familyTitles":["IPv4","IPv6"],"history":[["at":"2026-11-22T06:00:00Z","reason":"手动发起优化","outcome":"已切换","transition":"104.17.145.157","metrics":["location":"SJC","downloadMbps":25.64,"uploadMbps":114.43]]],"current":["ip":"104.17.145.157","location":"SJC","downloadMbps":25.64,"uploadMbps":114.43,"status":"已完成","testedAt":"2026-11-22T06:00:00Z"]]
        renderCloudflareMode(["controls":controls])
        renderEntrySelection(["titles":["自动（普通网络）","优先性能","节省流量","手动指定"],"index":name.contains("cf-smart") ? 0 : 3,"smart":name.contains("cf-smart"),"available":true,"manualAvailable":true,"editable":!name.contains("cf-smart"),"description":"普通网络下优先性能；计费网络下节省流量。","action":"触发选择"])
        if name.contains("cf-progress") {
            let rows: [[String: Any]] = [["id":"4","ip":"104.16.231.132","family":"4","target":"IPv4 · 104.16.231.132 · SJC","downloadMbps":21.0,"uploadMbps":11.0,"state":"completed","status":"已完成"],["id":"6","ip":"2606:4700::6810:e784","family":"6","target":"IPv6 · 2606:4700::6810:e784 · LAX","downloadMbps":35.0,"state":"running","status":"正在下载"]]
            renderEntryProgress(["view":["scope":"设备到 Cloudflare 入口","rows":Array(rows.prefix(1)),"summary":"正在测试首个候选"]])
            window!.contentView!.layoutSubtreeIfNeeded()
            renderEntryProgress(["view":["scope":"设备到 Cloudflare 入口","steps":[["label":"筛选入口","state":"complete"],["label":"测试候选","state":"running"]],"rows":rows]])
        }
        if name.contains("cf-ipv6") { cfFamily.item(at:1)?.title = "IPv6 (unavailable, using IPv4)"; cfFamily.selectItem(at:1) }
        nas.stringValue = "NAS · Home NAS"; current.stringValue = "FN Connect"
        table.reloadData(); updateSelector()
        let isGeneral = name == "general"
        sidebar.selectRowIndexes(IndexSet(integer: isGeneral ? 0 : 1), byExtendingSelection: false)
        displayPage(isGeneral ? 0 : 1)
        if name.contains("upload") || name.contains("latency") {
            render(["active":true,"stage":name.contains("latency") ? "latency" : name.contains("confirming") ? "upload-confirming" : name.contains("waiting") ? "upload-waiting" : "upload","link":"fn-connect","mbps":86.4,"rttMs":34.2,"sequence":1,"sampleElapsedMs":3600,"targetSampleMs":8000,"echoSent":1,"echoReceived":1,"progress":0.45,"results":[["link":"fn-connect","latencyMs":34.2,"downloadMbps":123.2]]])
        } else if name.contains("complete") {
            render(["active":false,"stage":"completed","results":[["link":"ipv6","latencyMs":18.1,"downloadMbps":235.1,"uploadMbps":86.4],["link":"fn-connect","latencyMs":34.2,"downloadMbps":123.2,"uploadMbps":86.4]]])
        } else if name.contains("error") {
            render(["active":false,"stage":"completed","results":[["link":"ipv6","error":String(repeating:"IPv6 connection unavailable. ",count:12)],["link":"fn-connect","latencyMs":34.2,"downloadMbps":123.2,"error":"Upload interrupted. Retry to start a fresh HTTP request."]]])
        }
        if name.contains("expanded") { toggleErrorDetails() }
        window!.orderFront(nil)
        RunLoop.current.run(until: Date().addingTimeInterval(0.1))
        if name.contains("cf-progress") { scroll.contentView.scroll(to: NSPoint(x: 0, y: max(0, pageDocument.bounds.height - scroll.contentView.bounds.height))); scroll.reflectScrolledClipView(scroll.contentView) }
        if name.contains("cf-progress") {
            cfTestResults.scrollToVisible(cfTestResults.bounds.insetBy(dx: -8, dy: -20))
            scroll.reflectScrolledClipView(scroll.contentView)
        }
        if active {
            followTestBottom(); RunLoop.current.run(until: Date().addingTimeInterval(0.05))
            precondition(pageDocument.bounds.height <= scroll.contentView.bounds.height || abs(scroll.contentView.bounds.maxY - pageDocument.bounds.maxY) < 1, "active test did not follow document bottom")
        }
        let root = window!.contentView!
        root.layoutSubtreeIfNeeded()
        if name.contains("cf-progress") {
            func fields(_ view: NSView) -> [NSTextField] { (view as? NSTextField).map { [$0] } ?? view.subviews.flatMap { fields($0) } }
            let target = fields(cfTestResults).first { $0.stringValue == L("测试目标") }!
            let scope = fields(cfTestResults).first { $0.stringValue == L("设备到 Cloudflare 入口") }!
            let targetX = target.convert(target.bounds, to: cfTestResults).minX
            let scopeX = scope.convert(scope.bounds, to: cfTestResults).minX
            precondition(abs(targetX - scopeX) <= 1 && targetX >= 12, "rebuilt results lost card inset: target=\(targetX), scope=\(scopeX)")
        }
        precondition(sidebar.convert(sidebar.bounds,to:root).width >= 110, "sidebar compressed")
        precondition(abs(pageDocument.frame.width - scroll.contentView.bounds.width) < 1, "document overflow")
        let content = isGeneral ? general : page
        precondition(content.frame.maxX <= pageDocument.frame.width - 20, "page overflow")
        if !isGeneral {
            precondition(cfEntry.bounds.width >= 180, "Cloudflare IP field compressed")
            precondition(cfFamily.bounds.width >= 250, "Cloudflare family field compressed")
        }
        if !resultArea.isHidden { precondition(results.frame.width <= resultArea.bounds.width + 1, "result table overflow") }
        let bitmap = root.bitmapImageRepForCachingDisplay(in:root.bounds)!
        root.cacheDisplay(in:root.bounds,to:bitmap)
        // AppKit's layer snapshots can contain transparency: compose onto the window background.
        let composed = NSBitmapImageRep(bitmapDataPlanes:nil,pixelsWide:bitmap.pixelsWide,pixelsHigh:bitmap.pixelsHigh,bitsPerSample:8,samplesPerPixel:4,hasAlpha:true,isPlanar:false,colorSpaceName:.deviceRGB,bytesPerRow:0,bitsPerPixel:0)!
        composed.size = bitmap.size
        NSGraphicsContext.saveGraphicsState()
        NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep:composed)
        (dark ? NSColor(calibratedWhite:0.12,alpha:1) : NSColor.windowBackgroundColor).setFill()
        NSRect(origin:.zero,size:bitmap.size).fill()
        let image = NSImage(size:bitmap.size); image.addRepresentation(bitmap)
        image.draw(in:NSRect(origin:.zero,size:bitmap.size))
        NSGraphicsContext.restoreGraphicsState()
        try! composed.representation(using:.png,properties:[:])!.write(to:URL(fileURLWithPath:directory).appendingPathComponent(name+".png"))
        canvas.stopAnimation(); window!.orderOut(nil)
    }
'''
source = source[:insert] + fixture + source[insert:]
source = source.replace('private final class HoverHelpButton: SettingsButton {', 'private final class HoverHelpButton: SettingsButton {\n    var previewHelpShown: Bool { popover?.isShown == true }')
source += r'''
@main private enum SettingsPreview {
 static func main() {
  _ = NSApplication.shared
  let directory = CommandLine.arguments[1]
  let windows = (0..<3).map { _ in NSWindow(contentRect:NSRect(x:0,y:0,width:300,height:200),styleMask:[.titled,.closable,.miniaturizable],backing:.buffered,defer:false) }
  for window in windows { window.isReleasedWhenClosed = false; WindowPresence.shared.show(window) }
  precondition(NSApp.activationPolicy() == .regular)
  windows[0].close(); precondition(NSApp.activationPolicy() == .regular)
  windows[1].miniaturize(nil); windows[2].close(); WindowPresence.shared.update()
  precondition(NSApp.activationPolicy() == .regular, "minimized window lost Dock")
  windows[1].close(); precondition(NSApp.activationPolicy() == .accessory, "Dock remained after last close")
  if CommandLine.arguments.count <= 2 || CommandLine.arguments[2].isEmpty || CommandLine.arguments[2].contains("links-cf-results") {
   for dark in [false, true] {
    NSApp.appearance = NSAppearance(named: dark ? .darkAqua : .aqua)
    let a = "104.16.230.132", b = "2606:4700::6810:e784", c = "104.16.231.132", d = "2606:4700::6810:e684"
    let addresses = [a,b,c,d]
    let rows: [[String: Any]] = addresses.enumerated().map { index, ip in ["id":ip,"ip":ip,"family":ip.contains(":") ? "6" : "4","location":"SJC","downloadMbps":23.0,"uploadMbps":2.5,"eligible":index != 2,"recommended":index == 0,"current":index == 1,"detail":index == 2 ? "Upload request timed out" : ""] }
    let result: [String: Any] = ["view":["rows":rows]]
    let list = CloudflareEntryResultList(result: result)
    precondition(list.rows.count == 4 && list.selected?.ip == a && !list.rows[2].eligible)
    func radios(_ view: NSView) -> [NSButton] { (view as? NSButton).map { [$0] } ?? view.subviews.flatMap { radios($0) } }
    let buttons = radios(list)
    precondition(buttons.count == 4 && !buttons[2].isEnabled)
    buttons[1].performClick(nil)
    precondition(list.selected?.ip == b && buttons.filter { $0.state == .on }.count == 1, "manual entry selection failed")
    buttons[0].performClick(nil)
    let failed = CloudflareEntryResultList(result:["view":["rows":rows.map { row -> [String: Any] in var failed = row; failed["eligible"] = false; failed["recommended"] = false; return failed }]])
    precondition(failed.selected == nil && failed.rows.allSatisfy { !$0.eligible })
    var blockedResult = result; blockedResult["applyBlocked"] = true
    let blocked = CloudflareEntryResultList(result:blockedResult)
    precondition(blocked.selected?.ip == a && blocked.rows.count == 4 && !blocked.canApply, "post-test auth failure discarded results or allowed apply")
    radios(blocked)[1].performClick(nil)
    precondition(blocked.selected?.ip == b && !blocked.canApply, "changing selection bypassed validation block")
    precondition(list.canApply, "validated result was blocked")
    let alert = NSAlert(); alert.messageText = L("选择 Cloudflare 入口")
    alert.informativeText = L("推荐按下载 80%、上传 20% 评分。你也可以根据测速结果选择其他入口。")
    alert.accessoryView = list; alert.addButton(withTitle:L("应用所选入口")); alert.addButton(withTitle:L("保留当前配置"))
    alert.layout(); WindowPresence.shared.show(alert.window)
    RunLoop.current.run(until: Date().addingTimeInterval(0.1))
    let root = alert.window.contentView!; root.layoutSubtreeIfNeeded(); root.displayIfNeeded()
    precondition(list.subviews[0].frame.maxX <= list.bounds.maxX && list.subviews[0].frame.maxY <= list.bounds.maxY, "result list overflow")
    let bitmap = root.bitmapImageRepForCachingDisplay(in:root.bounds)!
    root.cacheDisplay(in:root.bounds,to:bitmap)
    let composed = NSBitmapImageRep(bitmapDataPlanes:nil,pixelsWide:bitmap.pixelsWide,pixelsHigh:bitmap.pixelsHigh,bitsPerSample:8,samplesPerPixel:4,hasAlpha:true,isPlanar:false,colorSpaceName:.deviceRGB,bytesPerRow:0,bitsPerPixel:0)!
    composed.size = bitmap.size
    NSGraphicsContext.saveGraphicsState(); NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep:composed)
    (dark ? NSColor(calibratedWhite:0.12,alpha:1) : NSColor.windowBackgroundColor).setFill(); NSRect(origin:.zero,size:bitmap.size).fill()
    let snapshot = NSImage(size:bitmap.size); snapshot.addRepresentation(bitmap); snapshot.draw(in:NSRect(origin:.zero,size:bitmap.size))
    NSGraphicsContext.restoreGraphicsState()
    try! composed.representation(using:.png,properties:[:])!.write(to:URL(fileURLWithPath:directory).appendingPathComponent(dark ? "links-cf-results-dark.png" : "links-cf-results.png"))
    alert.window.close()
   }
  }
  for (name,width,dark) in [("general",840.0,false),("links-idle",840.0,false),("links-cf-smart",840.0,false),("links-cf-progress",1040.0,false),("links-cf-progress-dark",1040.0,true),("links-cf-ipv6",780.0,false),("links-upload",780.0,false),("links-latency",840.0,false),("links-complete",840.0,false),("links-error",780.0,false),("links-error-expanded",780.0,false),("links-upload-dark",840.0,true),("links-upload-confirming",780.0,false),("links-upload-waiting",780.0,false)] {
   if CommandLine.arguments.count > 2 && !CommandLine.arguments[2].isEmpty && !CommandLine.arguments[2].split(separator: ",").contains(Substring(name)) { continue }
   let settings = LinkSettingsController()
   settings.renderPreview(name,directory:directory,width:width,dark:dark)
  }
 }
}
'''
with tempfile.TemporaryDirectory(prefix='fncpn-settings-preview-') as temporary:
    path = pathlib.Path(temporary)
    (path / 'Preview.swift').write_text(source, encoding='utf-8')
    bundle = path / 'SettingsPreview.app/Contents'
    (bundle / 'MacOS').mkdir(parents=True)
    metadata = plistlib.loads((ROOT / 'apps/macos/packaging/Info.plist').read_bytes())
    metadata['CFBundleIdentifier'] = 'cn.rectcircle.fncpn.settings-preview'
    metadata['CFBundleExecutable'] = 'SettingsPreview'
    metadata['FnCPNRevision'] = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=ROOT, text=True).strip()
    metadata['CFBundleVersion'] = subprocess.check_output(['git', 'rev-list', '--count', 'HEAD'], cwd=ROOT, text=True).strip()
    (bundle / 'Info.plist').write_bytes(plistlib.dumps(metadata))
    binary = bundle / 'MacOS/SettingsPreview'
    subprocess.run(['swiftc', '-parse-as-library', str(path / 'Preview.swift'), '-o', str(binary),
                    '-framework', 'AppKit', '-framework', 'ServiceManagement', '-framework', 'UserNotifications',
                    '-framework', 'WebKit'], check=True)
    subprocess.run([str(binary), str(args.output.resolve()), args.scenes], check=True)
print(args.output.resolve())
