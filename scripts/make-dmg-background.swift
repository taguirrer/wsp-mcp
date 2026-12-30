// Dibuja el fondo de la ventana del instalador: lo usa scripts/make-dmg.sh --layout.
// Claro siempre: el Finder escribe los nombres en negro cuando hay un fondo.
import AppKit

let folder = URL(filePath: CommandLine.arguments[1]), name = CommandLine.arguments[2]
let size = NSSize(width: 660, height: 420)

func line(_ text: String, _ font: NSFont, _ white: CGFloat, top: CGFloat) {
    let s = NSAttributedString(string: text, attributes: [.font: font, .foregroundColor: NSColor(white: white, alpha: 1)])
    s.draw(at: NSPoint(x: (size.width - s.size().width) / 2, y: size.height - top - s.size().height))
}

for scale in [1, 2] {
    let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(size.width) * scale, pixelsHigh: Int(size.height) * scale,
                               bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    rep.size = size
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
    NSGradient(starting: NSColor(white: 0.985, alpha: 1), ending: NSColor(white: 0.915, alpha: 1))!.draw(in: NSRect(origin: .zero, size: size), angle: -90)
    line("Arrastra \(name) a Aplicaciones", .systemFont(ofSize: 20, weight: .semibold), 0.12, top: 38)
    line("Drag \(name) to Applications", .systemFont(ofSize: 14), 0.42, top: 68)
    // Los tres puntos de quien está escribiendo, hacia la carpeta.
    let y = size.height - 200
    NSColor(white: 0.45, alpha: 1).set()
    for i in 0..<3 { NSBezierPath(ovalIn: NSRect(x: 298 + CGFloat(i) * 18, y: y - 4.5, width: 9, height: 9)).fill() }
    let tip = NSBezierPath()
    tip.move(to: NSPoint(x: 354, y: y + 9)); tip.line(to: NSPoint(x: 364, y: y)); tip.line(to: NSPoint(x: 354, y: y - 9))
    tip.lineWidth = 5; tip.lineCapStyle = .round; tip.lineJoinStyle = .round
    tip.stroke()
    try rep.representation(using: .png, properties: [:])!.write(to: folder.appending(path: scale == 1 ? "background.png" : "background@2x.png"))
}
