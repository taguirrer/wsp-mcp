// Dibuja el icono: swift scripts/make-icon.swift <carpeta> escribe AppIcon.iconset y una muestra.
//     iconutil -c icns <carpeta>/AppIcon.iconset -o app/Resources/AppIcon.icns
// Es el mensaje de la barra de menús, sobre el grafito y con la luz del icono de Musita.
import AppKit

let folder = URL(filePath: CommandLine.arguments[1])

func color(_ r: Double, _ g: Double, _ b: Double, _ a: Double = 1) -> CGColor { CGColor(srgbRed: r, green: g, blue: b, alpha: a) }
func gradient(_ c: [CGColor]) -> CGGradient { CGGradient(colorsSpace: CGColorSpace(name: CGColorSpace.sRGB)!, colors: c as CFArray, locations: nil)! }
let amber = (1.0, 0.6, 0.18), blue = (0.14, 0.7, 1.0)

func bitmap(_ side: Int, draw: (CGContext) -> Void) -> NSBitmapImageRep {
    let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: side, pixelsHigh: side, bitsPerSample: 8, samplesPerPixel: 4,
                               hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    let c = NSGraphicsContext(bitmapImageRep: rep)!
    NSGraphicsContext.current = c
    c.imageInterpolation = .high
    draw(c.cgContext)
    return rep
}

/// De una pieza, con el pico abajo a la izquierda.
func bubble() -> CGPath {
    let box = CGRect(x: 262, y: 350, width: 500, height: 388), r = 130.0, p = CGMutablePath()
    p.move(to: CGPoint(x: 470, y: box.minY))
    p.addArc(tangent1End: CGPoint(x: box.maxX, y: box.minY), tangent2End: CGPoint(x: box.maxX, y: box.maxY), radius: r)
    p.addArc(tangent1End: CGPoint(x: box.maxX, y: box.maxY), tangent2End: CGPoint(x: box.minX, y: box.maxY), radius: r)
    p.addArc(tangent1End: CGPoint(x: box.minX, y: box.maxY), tangent2End: CGPoint(x: box.minX, y: box.minY), radius: r)
    p.addArc(tangent1End: CGPoint(x: box.minX, y: box.minY), tangent2End: CGPoint(x: 372, y: box.minY), radius: r)
    p.addLine(to: CGPoint(x: 372, y: 268))
    p.closeSubpath()
    return p
}

func icon(_ g: CGContext, small: Bool) {
    let body = CGPath(roundedRect: CGRect(x: 100, y: 100, width: 824, height: 824), cornerWidth: 186, cornerHeight: 186, transform: nil)
    g.saveGState()
    g.setShadow(offset: CGSize(width: 0, height: -14), blur: 30, color: color(0, 0, 0, 0.38))
    g.addPath(body); g.setFillColor(color(0, 0, 0)); g.fillPath()
    g.restoreGState()
    g.saveGState()
    g.addPath(body); g.clip()
    g.drawLinearGradient(gradient([color(0.17, 0.173, 0.187), color(0.05, 0.051, 0.055)]), start: CGPoint(x: 512, y: 924), end: CGPoint(x: 512, y: 100), options: [])
    // La luz: ámbar arriba y azul abajo.
    for (c, y) in [(amber, 660.0), (blue, 400.0)] {
        g.drawRadialGradient(gradient([color(c.0, c.1, c.2, 0.55), color(c.0, c.1, c.2, 0.14), color(c.0, c.1, c.2, 0)]),
                             startCenter: CGPoint(x: 512, y: y), startRadius: 0, endCenter: CGPoint(x: 512, y: y), endRadius: 400, options: [])
    }
    let shape = bubble()
    g.saveGState()
    g.setShadow(offset: CGSize(width: 0, height: -10), blur: 40, color: color(0, 0, 0, 0.45))
    g.addPath(shape); g.setFillColor(color(1, 1, 1)); g.fillPath()
    g.restoreGState()
    g.setFillColor(color(0.1, 0.102, 0.11))
    let height = small ? 62.0 : 44.0
    for (y, width) in [(588.0, 300.0), (478.0, 190.0)] {
        g.addPath(CGPath(roundedRect: CGRect(x: 362, y: y, width: width, height: height), cornerWidth: height / 2, cornerHeight: height / 2, transform: nil))
    }
    g.fillPath()
    g.restoreGState()
}

func image(_ small: Bool) -> NSImage {
    let i = NSImage(size: NSSize(width: 1024, height: 1024))
    i.addRepresentation(bitmap(1024) { icon($0, small: small) })
    return i
}
let whole = image(false), small = image(true)
let set = folder.appending(path: "AppIcon.iconset")
try FileManager.default.createDirectory(at: set, withIntermediateDirectories: true)
for points in [16, 32, 128, 256, 512] {
    for scale in [1, 2] {
        let side = points * scale
        let rep = bitmap(side) { _ in (side <= 32 ? small : whole).draw(in: NSRect(x: 0, y: 0, width: side, height: side)) }
        try rep.representation(using: .png, properties: [:])!.write(to: set.appending(path: "icon_\(points)x\(points)\(scale == 2 ? "@2x" : "").png"))
    }
}
