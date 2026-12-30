import AppKit
import SwiftUI

// Medidas, colores y piezas de cristal tomadas de Musita, para que las dos apps se sientan iguales.

enum TypeSize: CGFloat { case small = 11, control = 12, body = 13, title = 15, heading = 22, display = 26 }

extension Font {
    static func ui(_ size: TypeSize, _ weight: Font.Weight = .regular) -> Font { .system(size: size.rawValue, weight: weight) }
}

enum Radius {
    static let small: CGFloat = 5, card: CGFloat = 10, notice: CGFloat = 20
}

extension Color {
    /// Texto secundario. El gris del sistema se pierde sobre el cristal; este mantiene 4,5 a 1.
    static let quiet = Color(nsColor: NSColor(name: nil) { appearance in
        let dark = appearance.bestMatch(from: [.aqua, .darkAqua, .vibrantLight, .vibrantDark]).map { $0 == .darkAqua || $0 == .vibrantDark } ?? false
        if NSWorkspace.shared.accessibilityDisplayShouldIncreaseContrast { return dark ? .white : .black }
        return NSColor(white: dark ? 1 : 0, alpha: dark ? 0.74 : 0.67)
    })
}

extension View {
    /// Un panel tenue con un borde fino.
    func card() -> some View {
        let shape = RoundedRectangle(cornerRadius: Radius.card, style: .continuous)
        return frame(maxWidth: .infinity, alignment: .leading)
            .background(Color.primary.opacity(0.04), in: shape)
            .clipShape(shape)
            .overlay(shape.strokeBorder(Color.primary.opacity(0.09), lineWidth: 0.5))
    }
}

/// El botón: una cápsula gris, o del color de acento cuando es el paso que se espera.
struct ActionButtonStyle: ButtonStyle {
    var prominent = false
    var ink = Color.primary
    @Environment(\.isEnabled) private var isEnabled

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.ui(.control, .medium)).lineLimit(1)
            .foregroundStyle(prominent ? Color.white : ink)
            .padding(.horizontal, 10).frame(height: 22)
            .background(prominent ? Color.accentColor.opacity(configuration.isPressed ? 0.75 : 1)
                        : Color.primary.opacity(configuration.isPressed ? 0.16 : 0.08), in: Capsule())
            .contentShape(Capsule())
            .opacity(isEnabled ? 1 : 0.4)
    }
}

extension ButtonStyle where Self == ActionButtonStyle {
    static var action: ActionButtonStyle { ActionButtonStyle() }
    static var mainAction: ActionButtonStyle { ActionButtonStyle(prominent: true) }
}

/// Las piezas de cristal cercanas se funden entre sí. Antes de macOS 26, van sueltas.
struct GlassGroup<Content: View>: View {
    @ViewBuilder var content: Content

    var body: some View {
        if #available(macOS 26.0, *) { GlassEffectContainer(spacing: 8) { content } } else { content }
    }
}

extension View {
    /// Una cápsula de cristal; antes de macOS 26, una tenue.
    @ViewBuilder func glassCapsule() -> some View {
        if #available(macOS 26.0, *) {
            glassEffect(.regular.interactive(), in: Capsule())
        } else {
            background(Color.primary.opacity(0.07), in: Capsule())
        }
    }
}

/// Un botón de cristal con su símbolo y, si cabe, su nombre.
struct GlassButton: View {
    let symbol: String
    let help: String
    var label: String?
    var size: CGFloat = 32
    let action: () -> Void
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var hovering = false

    var body: some View {
        Button(action: action) {
            HStack(spacing: 5) {
                Image(systemName: symbol).font(.system(size: size * 0.4, weight: .medium))
                if let label { Text(label).font(.ui(.control, .medium)).lineLimit(1) }
            }
            .foregroundStyle(Color.primary)
            .padding(.horizontal, label == nil ? 0 : 10)
            .frame(minWidth: size, minHeight: size, maxHeight: size)
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .glassCapsule()
        .scaleEffect(hovering && !reduceMotion ? 1.02 : 1)
        .onHover { inside in withAnimation(.spring(duration: 0.28, bounce: 0.25)) { hovering = inside } }
        .help(help).accessibilityLabel(help)
    }
}

/// Dos opciones en una cápsula; la elegida, levantada sobre ella.
struct Choice<Value: Hashable>: View {
    let options: [(Value, String)]
    let value: Value
    let pick: (Value) -> Void

    var body: some View {
        HStack(spacing: 0) {
            ForEach(options, id: \.0) { option, name in
                Button { pick(option) } label: {
                    Text(name).font(.ui(.control, .medium))
                        .foregroundStyle(option == value ? Color.primary : Color.quiet)
                        .frame(maxWidth: .infinity).frame(height: 22)
                        .background(Color.primary.opacity(option == value ? 0.13 : 0), in: Capsule())
                        .contentShape(Capsule())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(option == value ? .isSelected : [])
            }
        }
        .padding(2)
        .background(Color.primary.opacity(0.06), in: Capsule())
    }
}

/// El icono de la barra de menús: un mensaje. Dice cómo está la app sin abrir nada. El óvalo es el
/// de Musita, para que se vean iguales uno junto al otro: 25 × 13, y sitio para el pico. Lo que se
/// deja abajo se deja también arriba, o quedaría más alto que el suyo.
enum StatusIcon {
    enum State { case ready, waiting, connecting, problem, empty }

    static func image(_ state: State) -> NSImage {
        let image = NSImage(size: NSSize(width: 25, height: 17), flipped: false) { bounds in
            let box = bounds.insetBy(dx: 0.625, dy: 2.625)
            // De una pieza, con el pico abajo a la izquierda.
            let tail = CGMutablePath()
            tail.addLines(between: [CGPoint(x: 6.2, y: box.midY), CGPoint(x: 6.2, y: 0.8), CGPoint(x: 11.4, y: box.minY + 0.6), CGPoint(x: 11.4, y: box.midY)])
            tail.closeSubpath()
            let oval = NSBezierPath(roundedRect: box, xRadius: 6.5, yRadius: 6.5).cgPath
            let bubble = NSBezierPath(cgPath: oval.union(tail))
            bubble.lineWidth = 1.25
            bubble.lineJoinStyle = .round
            NSColor.black.setFill()
            NSColor.black.setStroke()
            if state == .waiting { bubble.fill() } else { bubble.stroke() }
            let middle = box.midY
            func bar(_ x: CGFloat, _ y: CGFloat, _ width: CGFloat, _ height: CGFloat = 1.5) {
                NSBezierPath(roundedRect: NSRect(x: x, y: y, width: width, height: height), xRadius: 0.75, yRadius: 0.75).fill()
            }
            func dots() { for i in -1...1 { bar(bounds.midX - 0.75 + CGFloat(i) * 4, middle - 0.75, 1.5) } }
            switch state {
            case .ready:
                bar(6, middle + 0.8, 13)
                bar(6, middle - 2.3, 8)
            case .waiting: // lleno: hay un envío esperando respuesta
                NSGraphicsContext.current?.compositingOperation = .destinationOut
                dots()
            case .connecting: dots()
            case .problem:
                bar(bounds.midX - 0.75, middle - 0.9, 1.5, 4.4)
                bar(bounds.midX - 0.75, middle - 3.4, 1.5)
            case .empty: break
            }
            return true
        }
        image.isTemplate = true
        return image
    }
}
