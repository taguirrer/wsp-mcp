import AppKit
import QuickLookThumbnailing
import SwiftUI

/// Admite escribir en él sin que la app pase al frente.
private final class NoticePanel: NSPanel {
    override var canBecomeKey: Bool { true }

    convenience init(title: String, width: CGFloat) {
        self.init(contentRect: NSRect(x: 0, y: 0, width: width, height: 160), styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
        self.title = title
        level = .statusBar
        becomesKeyOnlyIfNeeded = true
        hidesOnDeactivate = false
        isReleasedWhenClosed = false
        isOpaque = false
        backgroundColor = .clear
        appearance = NSAppearance(named: .darkAqua)
        collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
    }

    func fill(_ view: NSView) {
        let size = frame.size
        let bounds = NSRect(origin: .zero, size: size)
        if #available(macOS 26.0, *) {
            let glass = NSGlassEffectView(frame: bounds)
            glass.cornerRadius = Radius.notice
            glass.contentView = view
            contentView = glass
        } else {
            let blur = NSVisualEffectView(frame: bounds)
            blur.material = .hudWindow
            blur.state = .active
            blur.wantsLayer = true
            blur.layer?.cornerRadius = Radius.notice
            blur.layer?.cornerCurve = .continuous
            blur.layer?.masksToBounds = true
            view.frame = bounds
            view.autoresizingMask = [.width, .height]
            blur.addSubview(view)
            contentView = blur
        }
        setContentSize(size)
    }
}

/// Un aviso de cristal por cada envío pendiente, arriba en la pantalla. No roba el foco ni
/// reacciona a Intro, para que no se apruebe nada por accidente mientras se escribe en otra app.
@MainActor
final class ApprovalPanels {
    static let shared = ApprovalPanels()
    private var panels: [(id: String, panel: NSPanel)] = []
    var count: Int { panels.count }
    func contains(_ id: String) -> Bool { panels.contains { $0.id == id } }

    func show(_ a: Approval) {
        let p = NoticePanel(title: a.kind.title(a.to), width: ApprovalView.width)
        p.isMovableByWindowBackground = true

        let host = NSHostingView(rootView: ApprovalView(a: a, resized: { [weak p] height in
            // Crece hacia abajo: lo de arriba no se mueve mientras se escribe.
            // En la siguiente vuelta: cambiar la ventana mientras se calcula el contenido lo descoloca.
            DispatchQueue.main.async {
                guard let p, p.frame.height != height else { return }
                p.setFrame(NSRect(x: p.frame.minX, y: p.frame.maxY - height, width: p.frame.width, height: height), display: true)
            }
        }) { [weak self] ok, text in
            self?.close(a.id)
            Core.shared.answer(a.id, ok: ok, text: text)
        })
        p.setContentSize(host.fittingSize)
        host.sizingOptions = []
        p.fill(host)
        if let f = NSScreen.main?.visibleFrame {
            let n = CGFloat(panels.count) * 24
            p.setFrameTopLeftPoint(NSPoint(x: f.midX - p.frame.width / 2 + n, y: f.maxY - 24 - n))
        }
        panels.append((a.id, p))
        p.orderFrontRegardless()
        NSSound(named: "Glass")?.play()
    }

    func close(_ id: String) {
        guard let i = panels.firstIndex(where: { $0.id == id }) else { return }
        panels.remove(at: i).panel.close()
    }

    func closeAll() {
        panels.forEach { $0.panel.close() }
        panels = []
        Core.shared.pending = 0
    }
}

/// Enseña unos segundos, arriba a la derecha, lo que ha salido sin preguntar. Solo informa.
@MainActor
final class SentNotice {
    static let shared = SentNotice()
    private var panel: NSPanel?

    func show(_ s: Sent) {
        panel?.close()
        let p = NoticePanel(title: "Enviado a \(s.to)", width: SentView.width)
        let host = NSHostingView(rootView: SentView(s: s) { [weak p] in p?.close() })
        p.setContentSize(host.fittingSize)
        host.sizingOptions = []
        p.fill(host)
        if let f = NSScreen.main?.visibleFrame { p.setFrameTopLeftPoint(NSPoint(x: f.maxX - p.frame.width - 16, y: f.maxY - 16)) }
        p.orderFrontRegardless()
        panel = p
        DispatchQueue.main.asyncAfter(deadline: .now() + 6) { [weak p] in p?.close() }
    }
}

private struct SentView: View {
    static let width: CGFloat = 300
    let s: Sent
    let close: () -> Void

    var body: some View {
        Button(action: close) {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: s.isGroup ? "person.2.fill" : "person.fill").font(.ui(.small))
                    .frame(width: 26, height: 26).background(.white.opacity(0.16), in: Circle())
                VStack(alignment: .leading, spacing: 2) {
                    Text("Enviado a \(s.to)").font(.ui(.control, .semibold)).lineLimit(2)
                    if !s.file.isEmpty { Label(s.file, systemImage: "paperclip").font(.ui(.small, .medium)).lineLimit(1) }
                    if !s.text.isEmpty { Text(s.text).font(.ui(.small, .medium)).lineLimit(3).multilineTextAlignment(.leading) }
                    if !s.from.isEmpty { Text("Desde \(s.from)").font(.ui(.small)).opacity(0.7).lineLimit(1) }
                }
                Spacer(minLength: 0)
            }
            .foregroundStyle(.white).padding(12).frame(width: Self.width)
            .fixedSize(horizontal: false, vertical: true)
            .background(.black.opacity(0.5)).contentShape(Rectangle())
        }
        .buttonStyle(.plain).help("Cerrar")
    }
}

/// Los dos botones del aviso: blanco para enviar, oscuro para no hacerlo.
private struct NoticeButtonStyle: ButtonStyle {
    var main = false
    @Environment(\.isEnabled) private var isEnabled

    func makeBody(configuration: Configuration) -> some View {
        configuration.label.font(.ui(.control, .semibold))
            .foregroundStyle(main ? Color.black : .white)
            .padding(.horizontal, 14).frame(height: 28)
            .background(main ? Color.white : .white.opacity(0.14), in: Capsule())
            .contentShape(Capsule())
            .opacity(!isEnabled ? 0.5 : configuration.isPressed ? 0.7 : 1)
    }
}

private extension Approval.Kind {
    func title(_ to: String) -> String {
        switch self {
        case .send: "Envío de WhatsApp a \(to)"
        case .contact: "Ficha de \(to)"
        case .settings: to
        }
    }
    var yes: String {
        switch self {
        case .send: "Enviar"
        case .contact: "Guardar"
        case .settings: "Cambiar"
        }
    }
    var no: String { "No \(yes.lowercased())" }
    var late: String {
        switch self {
        case .send: "Si no respondes, no se envía"
        case .contact: "Si no respondes, no se guarda"
        case .settings: "Si no respondes, no se cambia nada"
        }
    }
}

struct ApprovalView: View {
    static let width: CGFloat = 400
    let a: Approval
    let resized: (CGFloat) -> Void
    let done: (Bool, String?) -> Void
    @State private var text: String
    @State private var ready = false
    @State private var preview: NSImage?

    init(a: Approval, resized: @escaping (CGFloat) -> Void, done: @escaping (Bool, String?) -> Void) {
        self.a = a
        self.resized = resized
        self.done = done
        _text = State(initialValue: a.text)
    }

    private var hasText: Bool { a.file.map { $0.kind != "audio" && $0.kind != "voice" } ?? true }
    private var canSend: Bool { ready && (a.file != nil || !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty) }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 10) {
                Image(systemName: a.kind == .settings ? "gearshape.fill" : a.kind == .contact ? "person.text.rectangle.fill" : a.isGroup ? "person.2.fill" : "person.fill").font(.ui(.body))
                    .frame(width: 32, height: 32).background(.white.opacity(0.16), in: Circle())
                VStack(alignment: .leading, spacing: 1) {
                    Text(a.to).font(.ui(.body, .semibold)).lineLimit(2)
                    if a.detail != a.to { Text(a.detail).font(.ui(.small, .medium)).textSelection(.enabled) }
                }
                Spacer(minLength: 0)
                if !a.from.isEmpty {
                    // Con varias cuentas, desde cuál sale importa tanto como a quién va.
                    Text("Desde \(a.from.components(separatedBy: " · ").first ?? a.from)").font(.ui(.small, .semibold)).lineLimit(1)
                        .padding(.horizontal, 9).frame(height: 20).background(.white.opacity(0.16), in: Capsule()).help(a.from)
                }
            }
            if !a.warning.isEmpty {
                Label(a.warning, systemImage: "exclamationmark.triangle.fill").font(.ui(.small, .medium)).foregroundStyle(Color(red: 1, green: 0.84, blue: 0.35))
            }
            if !a.quote.isEmpty {
                Text(a.quote).font(.ui(.small, .medium)).lineLimit(2).padding(.leading, 9)
                    .overlay(alignment: .leading) { Capsule().fill(.white.opacity(0.5)).frame(width: 2) }
            }
            if let f = a.file { file(f) }
            if a.kind != .send {
                ScrollView { Text(a.text).frame(maxWidth: .infinity, alignment: .leading).textSelection(.enabled) }
                    .scrollIndicators(.never).frame(height: height)
                    .padding(.horizontal, 10).padding(.vertical, 4)
                    .background(.white.opacity(0.09), in: RoundedRectangle(cornerRadius: Radius.card, style: .continuous))
            } else if hasText {
                TextEditor(text: $text)
                    .font(.ui(.body)).scrollContentBackground(.hidden).scrollIndicators(.never)
                    .padding(.horizontal, 5).padding(.vertical, 8).frame(height: height)
                    .background(.white.opacity(0.09), in: RoundedRectangle(cornerRadius: Radius.card, style: .continuous))
                    .overlay(alignment: .topLeading) {
                        if text.isEmpty { Text("Añadir un texto").opacity(0.6).padding(.leading, 10).padding(.top, 8).allowsHitTesting(false) }
                    }
                    .accessibilityLabel("Texto del mensaje")
            }
            HStack(spacing: 8) {
                Text("Lo pide \(a.by == "Tu asistente" ? "tu asistente" : a.by)").font(.ui(.small, .medium)).opacity(0.7).lineLimit(1)
                Spacer()
                Button(a.kind.no) { done(false, nil) }.buttonStyle(NoticeButtonStyle())
                Button(a.kind.yes) { done(true, hasText && a.kind == .send ? text : nil) }.buttonStyle(NoticeButtonStyle(main: true)).disabled(!canSend)
            }
        }
        .foregroundStyle(.white)
        .padding(14)
        .frame(width: Self.width)
        .fixedSize(horizontal: false, vertical: true)
        .background(.black.opacity(0.5))
        .overlay(alignment: .bottom) { countdown }
        .onGeometryChange(for: CGFloat.self, of: \.size.height) { resized($0) }
        .frame(maxHeight: .infinity, alignment: .top) // si algo no cabe, que nunca sea el destinatario
        .task {
            try? await Task.sleep(for: .seconds(0.8))
            ready = true
        }
    }

    /// Una línea que se agota. Se redibuja una vez por segundo: animarla sin pausa gasta batería.
    private var countdown: some View {
        TimelineView(.periodic(from: .now, by: 1)) { c in
            Capsule().fill(.white.opacity(0.85))
                .frame(width: (Self.width - Radius.notice * 2) * max(0, min(1, a.deadline.timeIntervalSince(c.date) / a.seconds)), height: 1.5)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, Radius.notice).padding(.bottom, 3)
        .help(a.kind.late)
    }

    private var height: CGFloat {
        let lines = text.split(separator: "\n", omittingEmptySubsequences: false).reduce(0) { $0 + 1 + $1.count / 54 }
        return min(max(CGFloat(lines) * 16 + 18, 34), 220)
    }

    @ViewBuilder private func file(_ f: Approval.File) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            if let preview {
                Image(nsImage: preview).resizable().scaledToFit()
                    .frame(maxWidth: .infinity, maxHeight: 200)
                    .clipShape(RoundedRectangle(cornerRadius: Radius.card, style: .continuous))
                    .accessibilityLabel("Vista previa de \(f.name)")
            }
            VStack(alignment: .leading, spacing: 1) {
                Text("\(f.name) · \(f.size.formatted(.byteCount(style: .file)))").font(.ui(.control, .semibold)).lineLimit(2)
                Text("\((f.origin as NSString).deletingLastPathComponent.replacingOccurrences(of: NSHomeDirectory(), with: "~")) · \(note(f.kind))")
                    .font(.ui(.small, .medium)).lineLimit(3).fixedSize(horizontal: false, vertical: true)
            }
        }
        .task {
            let r = QLThumbnailGenerator.Request(fileAt: URL(filePath: f.path), size: CGSize(width: 372, height: 200), scale: 2,
                                                 representationTypes: f.kind == "document" ? [.thumbnail, .icon] : .thumbnail)
            preview = try? await QLThumbnailGenerator.shared.generateBestRepresentation(for: r).nsImage
        }
    }

    private func note(_ kind: String) -> String {
        switch kind {
        case "image", "video": "sin ubicación ni otros metadatos"
        case "voice": "como nota de voz"
        default: "archivo original, con sus metadatos"
        }
    }
}
