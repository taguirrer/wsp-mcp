#if DEBUG
import AppKit

/// Solo en la compilación de depuración: permite probar las ventanas sin permisos de
/// pantalla. La app que se instala no contiene este código.
@MainActor
enum SelfTest {
    static func start(_ app: AppDelegate) {
        guard let dir = ProcessInfo.processInfo.environment["LWM_SELFTEST"] else { return }
        let cmd = URL(filePath: dir).appending(path: "cmd"), out = URL(filePath: dir).appending(path: "out")
        Timer.scheduledTimer(withTimeInterval: 0.05, repeats: true) { _ in
            MainActor.assumeIsolated {
                guard let s = try? String(contentsOf: cmd, encoding: .utf8) else { return }
                try? FileManager.default.removeItem(at: cmd)
                let p = s.trimmingCharacters(in: .newlines).split(separator: " ", maxSplits: 1).map(String.init)
                try? run(p[0], p.count > 1 ? p[1] : "", dir, app).write(to: out, atomically: true, encoding: .utf8)
            }
        }
    }

    private static var windows: [NSWindow] { NSApp.windows.filter { $0.isVisible && !$0.className.contains("StatusBar") && $0.frame.height > 40 } }

    private static func run(_ verb: String, _ arg: String, _ dir: String, _ app: AppDelegate) -> String {
        switch verb {
        case "open": app.showWindow()
        case "panel": app.togglePanel()
        case "close": windows.last?.performClose(nil)
        case "dark": NSApp.appearance = NSAppearance(named: arg == "0" ? .aqua : .darkAqua)
        case "snap":
            for (i, w) in windows.enumerated() {
                var inner: NSView?
                if #available(macOS 26.0, *) { inner = (w.contentView as? NSGlassEffectView)?.contentView } // el cristal no se deja copiar; lo que lleva dentro, sí
                guard let v = inner ?? w.contentView?.superview ?? w.contentView, let r = v.bitmapImageRepForCachingDisplay(in: v.bounds) else { continue }
                v.cacheDisplay(in: v.bounds, to: r)
                try? r.representation(using: .png, properties: [:])?.write(to: URL(filePath: "\(dir)/\(arg)-\(i).png"))
            }
        case "click": // x y desde la esquina superior izquierda de la última ventana
            let n = arg.split(separator: " ").compactMap { Double($0) }
            guard let w = windows.last, n.count == 2 else { return "sin ventana" }
            let pt = NSPoint(x: n[0], y: w.frame.height - n[1])
            for t in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
                if let e = NSEvent.mouseEvent(with: t, location: pt, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                                              windowNumber: w.windowNumber, context: nil, eventNumber: 0, clickCount: 1, pressure: 1) {
                    NSApp.postEvent(e, atStart: false)
                }
            }
        case "key": // Intro enviado a la app, como si el usuario estuviera escribiendo
            if let w = windows.last, let e = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                                                              windowNumber: w.windowNumber, context: nil, characters: "\r", charactersIgnoringModifiers: "\r", isARepeat: false, keyCode: 36) {
                NSApp.postEvent(e, atStart: false)
            }
        case "type": // en el campo que tenga el foco
            guard let t = windows.last?.firstResponder as? NSTextView else { return "sin campo" }
            t.insertText(arg, replacementRange: NSRange(location: NSNotFound, length: 0))
        case "log": Log.write(arg); Log.flush()
        case "news": News.showLatest()
        case "retry": Core.shared.retry()
        case "update": Updater.shared.install()
        case "icons":
            let all: [StatusIcon.State] = [.ready, .waiting, .connecting, .problem, .empty]
            let r = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: 640, pixelsHigh: 100, bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true,
                                     isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
            NSGraphicsContext.saveGraphicsState()
            NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: r)
            NSColor.white.setFill(); NSRect(x: 0, y: 0, width: 640, height: 100).fill()
            for (i, s) in all.enumerated() { StatusIcon.image(s).draw(in: NSRect(x: 10 + i * 126, y: 10, width: 110, height: 75)) }
            NSGraphicsContext.restoreGraphicsState()
            try? r.representation(using: .png, properties: [:])?.write(to: URL(filePath: "\(dir)/icons.png"))
        default: return "?"
        }
        return windows.map { "\(Int($0.frame.width))x\(Int($0.frame.height))" }.joined(separator: " ")
    }
}
#endif
