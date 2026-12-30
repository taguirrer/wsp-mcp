import AppKit
import SwiftUI

/// Lo que trae una versión. Quien se actualiza lo ve una vez, al abrirse la app; como en Musita.
struct Release {
    /// No cambia una vez publicada: es lo que la marca como vista.
    let id: String
    let title: String
    let features: [Feature]

    struct Feature {
        let symbol: String // de SF Symbols
        let title: String
        let text: String
        var page: Place.Page? // lo que abre su flecha
    }

    /// Las que tienen algo que contar, la más nueva primero.
    static let all = [
        Release(id: "0.10.0", title: "Pídeselo a tu IA", features: [
            Feature(symbol: "waveform", title: "Notas de voz, por escrito",
                    text: "Si tienes Musita en este Mac, tu IA lee lo que dicen los audios. Se transcriben aquí, sin que el audio salga del Mac."),
            Feature(symbol: "slider.horizontal.3", title: "Cambia los ajustes hablando",
                    text: "Dile «no me preguntes al escribir a Ana» o «ábrete al iniciar sesión». Si es para darle más permiso, antes te lo pregunta la app."),
            Feature(symbol: "arrow.down.circle", title: "Actualiza la app desde el chat",
                    text: "Pregúntale si hay una versión nueva y dile que la instale."),
            Feature(symbol: "bubble.left.and.text.bubble.right", title: "¿ChatGPT no ve tu WhatsApp?",
                    text: "En algunos chats de ChatGPT aún no aparece. Si te pasa, úsalo en Codex.", page: .assistants),
        ]),
    ]
}

@MainActor
enum News {
    private static let key = "newsSeen"
    private static var window: NSWindow?

    /// Al abrirse. Quien no tiene cuentas empieza ahora: para esa persona todo es nuevo y ya ve la guía.
    static func showUnseen(isNew: Bool) {
        // Abierta con datos de prueba, no marca como vistas las de la app de verdad.
        guard Identity.isTest || !CommandLine.arguments.contains("-data") else { return }
        let seen = Set(UserDefaults.standard.stringArray(forKey: key) ?? [])
        let unseen = Release.all.filter { !seen.contains($0.id) }
        guard !unseen.isEmpty else { return }
        UserDefaults.standard.set(Array(seen.union(unseen.map(\.id))).sorted(), forKey: key)
        guard !isNew else { return }
        Log.write("se enseñan las novedades de la \(unseen.map(\.id).joined(separator: ", "))")
        DispatchQueue.main.asyncAfter(deadline: .now() + 1) { MainActor.assumeIsolated { show(unseen.reversed(), asked: false) } }
    }

    static func showLatest() { show(Array(Release.all.prefix(1)), asked: true) }

    private static func show(_ releases: [Release], asked: Bool) {
        window?.close()
        let w = NSWindow(contentRect: NSRect(origin: .zero, size: NewsView.size), styleMask: [.titled, .closable, .fullSizeContentView],
                         backing: .buffered, defer: false)
        w.title = "Novedades de \(Identity.name)"
        w.titlebarAppearsTransparent = true
        w.titleVisibility = .hidden
        w.isReleasedWhenClosed = false
        w.isMovableByWindowBackground = true
        w.isOpaque = false
        w.backgroundColor = .clear
        let host = NSHostingView(rootView: NewsView(releases: releases) { [weak w] page in
            w?.close()
            guard let page else { return }
            Place.shared.page = page
            Main.delegate.showWindow()
        })
        host.safeAreaRegions = [] // si no, la ventana crece lo que mide la barra de título
        let frame = NSRect(origin: .zero, size: NewsView.size)
        if #available(macOS 26.0, *) {
            let glass = NSGlassEffectView(frame: frame)
            glass.contentView = host
            w.contentView = glass
        } else {
            let blur = NSVisualEffectView(frame: frame)
            blur.material = .underWindowBackground
            blur.state = .active
            host.frame = frame
            host.autoresizingMask = [.width, .height]
            blur.addSubview(host)
            w.contentView = blur
        }
        w.center()
        window = w
        // Si sale sola, sin quitarle el teclado a nadie: con el Intro de otra app se cerraría sin leerla.
        guard asked else { return w.orderFrontRegardless() }
        NSApp.activate()
        w.makeKeyAndOrderFront(nil)
    }
}

private struct NewsView: View {
    let releases: [Release]
    /// Cierra la ventana y, si se ha pulsado una flecha, abre esa página.
    let close: (Place.Page?) -> Void

    static let size = NSSize(width: 420, height: 540)

    var body: some View {
        VStack(spacing: 0) {
            Text("Novedades").font(.ui(.display, .bold)).padding(.top, 40)
            if releases.count == 1 {
                Text(releases[0].title).font(.ui(.body)).foregroundStyle(Color.quiet).padding(.top, 4)
            }
            ScrollView {
                VStack(alignment: .leading, spacing: 20) {
                    ForEach(Array(releases.flatMap(\.features).enumerated()), id: \.offset) { row($0.element) }
                }
                .padding(.horizontal, 36).padding(.vertical, 26)
            }
            .scrollIndicators(.never)
            Button { close(nil) } label: { Text("Continuar").frame(width: 200) }
                .prominentGlass().controlSize(.large).keyboardShortcut(.defaultAction)
                .padding(.bottom, 26)
        }
        .frame(width: Self.size.width, height: Self.size.height)
    }

    private func row(_ f: Release.Feature) -> some View {
        HStack(alignment: .top, spacing: 14) {
            Image(systemName: f.symbol).font(.ui(.heading)).foregroundStyle(Color.accentColor).frame(width: 34)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(f.title).font(.ui(.body, .semibold))
                Text(f.text).font(.ui(.control)).foregroundStyle(Color.quiet).fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
            if let page = f.page {
                GlassButton(symbol: "arrow.up.forward", help: "Ábrelo", size: 22) { close(page) }
            }
        }
    }
}

private extension View {
    /// El botón destacado del sistema: de cristal desde macOS 26.
    @ViewBuilder func prominentGlass() -> some View {
        if #available(macOS 26.0, *) { buttonStyle(.glassProminent) } else { buttonStyle(.borderedProminent) }
    }
}
