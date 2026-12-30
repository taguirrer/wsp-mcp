import AppKit
import CoreImage.CIFilterBuiltins
import SwiftUI

/// Dónde está el panel. Es uno solo, se abra desde el icono o en su ventana.
@MainActor @Observable
final class Place {
    enum Page: Equatable { case home, link(String?), account(String), people, person(String), assistants }
    static let shared = Place()
    var page = Page.home
}

/// Todo lo que la app tiene que enseñar: las cuentas y la conexión con los asistentes. No
/// es un lector de WhatsApp: los mensajes se leen y se escriben desde Claude o ChatGPT.
struct Panel: View {
    @State private var core = Core.shared
    @State private var place = Place.shared

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            switch place.page {
            case .home:
                if core.ready && core.accounts.isEmpty { Welcome() } else { Home() }
            case .link(let id): LinkPage(relinking: id)
            case .account(let id):
                if let a = core.accounts.first(where: { $0.id == id }) { AccountPage(account: a).id(id) } else { Home() }
            case .people: PeoplePage()
            case .person(let id):
                if let p = core.people.first(where: { $0.id == id }) { PersonPage(person: p).id(id) } else { PeoplePage() }
            case .assistants: AssistantsPage()
            }
            if let problem = core.problem { ProblemLine(text: problem) }
            if let v = Updater.shared.readyVersion { UpdateLine(version: v) }
        }
        .font(.ui(.body))
        .padding(12)
        .frame(width: 340)
    }
}

/// Una línea, solo cuando algo ha ido mal.
private struct ProblemLine: View {
    let text: String

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Circle().fill(.red).frame(width: 6, height: 6)
            Text(text).font(.ui(.small)).foregroundStyle(Color.quiet).fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
            if Core.shared.stalled {
                Button("Reintentar") { Core.shared.retry() }.buttonStyle(.action)
            } else {
                Button { Core.shared.problem = nil } label: { Image(systemName: "xmark").font(.system(size: 9, weight: .semibold)) }
                    .buttonStyle(.plain).foregroundStyle(Color.quiet).help("Quitar")
            }
        }
        .padding(.horizontal, 4)
    }
}

/// Hay una versión descargada, lista para instalar.
private struct UpdateLine: View {
    let version: String

    var body: some View {
        HStack(spacing: 6) {
            Text("Versión \(version) lista").font(.ui(.small)).foregroundStyle(Color.quiet)
            Spacer(minLength: 0)
            Button("Reiniciar") { Updater.shared.install() }.buttonStyle(.action).help("Se instala y se vuelve a abrir")
        }
        .padding(.horizontal, 4)
    }
}

struct Header<Trailing: View>: View {
    let back: () -> Void
    @ViewBuilder var content: Trailing

    var body: some View {
        HStack(spacing: 10) {
            GlassButton(symbol: "chevron.left", help: "Volver", action: back)
            content
        }
    }
}

// MARK: Las cuentas

private struct Welcome: View {
    /// El modelo de lenguaje viene con macOS 26.
    private static var local: String {
        if #available(macOS 26.0, *) { "Las fichas se crean en tu Mac, con modelos locales." } else { "Las fichas se crean en tu Mac." }
    }

    var body: some View {
        VStack(spacing: 10) {
            Image(nsImage: StatusIcon.image(.ready)).resizable().scaledToFit().frame(height: 30)
            Text("Tu IA ya sabe quién es quién").font(.ui(.title, .semibold))
            Text("Aprende de tus chats quién es cada contacto, de qué habláis y cómo le escribes. Con eso responde con contexto y sabe a qué número escribir desde cada WhatsApp.")
                .foregroundStyle(Color.quiet).multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
            Button("Vincular WhatsApp", action: linkNew).buttonStyle(.mainAction).padding(.top, 4)
            Text(Self.local)
                .font(.ui(.small)).foregroundStyle(Color.quiet).multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity).padding(.vertical, 14).padding(.horizontal, 8)
    }
}

/// El nombre se propone y se puede cambiar mientras se vincula: es como el asistente distingue las cuentas.
@MainActor private func linkNew() {
    let n = Core.shared.accounts.count
    Core.shared.add(name: n == 0 ? "Personal" : n == 1 ? "Trabajo" : "Cuenta \(n + 1)")
    Place.shared.page = .link(nil)
}

private struct Home: View {
    @State private var core = Core.shared

    var body: some View {
        GlassGroup {
            HStack(spacing: 8) {
                GlassButton(symbol: "plus", help: "Vincular otra cuenta de WhatsApp", label: "Cuenta", action: linkNew)
                Spacer(minLength: 0)
                GlassButton(symbol: "person.text.rectangle", help: "Fichas de tus contactos", label: "Contactos") { Place.shared.page = .people }
                GlassButton(symbol: "link", help: "Conectar con Claude o ChatGPT", label: "Asistentes") { Place.shared.page = .assistants }
            }
        }
        VStack(spacing: 0) {
            ForEach(core.accounts) { a in
                if a.id != core.accounts.first?.id { Divider().opacity(0.5).padding(.leading, 48) }
                AccountRow(account: a)
            }
            if core.accounts.isEmpty { ProgressView().controlSize(.small).frame(maxWidth: .infinity).padding(20) }
        }
        .card()
        if !core.waits.isEmpty { Waits() }
    }
}

/// Las respuestas que espera algún asistente, solo mientras las haya.
private struct Waits: View {
    @State private var core = Core.shared

    var body: some View {
        VStack(spacing: 0) {
            ForEach(core.waits) { w in
                if w.id != core.waits.first?.id { Divider().opacity(0.5).padding(.leading, 48) }
                HStack(spacing: 10) {
                    Image(systemName: "hourglass").foregroundStyle(Color.quiet).frame(width: 28).accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 1) {
                        Text("\(w.by) espera a \(w.name)").lineLimit(1)
                        Text([w.from, "hasta \(Calendar.current.isDateInToday(w.until) ? "" : "mañana ")\(w.until.formatted(date: .omitted, time: .shortened))"].filter { !$0.isEmpty }.joined(separator: " · "))
                            .font(.ui(.small)).foregroundStyle(Color.quiet).lineLimit(1)
                    }
                    Spacer(minLength: 0)
                    Button { core.stop(w) } label: { Image(systemName: "xmark").font(.system(size: 10, weight: .semibold)).frame(width: 20, height: 20).contentShape(Rectangle()) }
                        .buttonStyle(.plain).foregroundStyle(Color.quiet).help("Dejar de esperar").accessibilityLabel("Dejar de esperar a \(w.name)")
                }
                .padding(.horizontal, 10).padding(.vertical, 8)
            }
        }
        .card()
    }
}

private struct AccountRow: View {
    let account: Account
    @State private var hovering = false

    var body: some View {
        HStack(spacing: 0) {
            Button { Place.shared.page = .account(account.id) } label: { summary }
                .buttonStyle(.plain).disabled(account.number.isEmpty)
            if account.state == "unlinked" || account.state == "pairing" {
                Button("Vincular") {
                    if account.state == "unlinked" { Core.shared.pair(account) }
                    Place.shared.page = .link(account.number.isEmpty ? nil : account.id)
                }
                .buttonStyle(.mainAction).padding(.trailing, 10)
            }
        }
        .background(Color.primary.opacity(hovering ? 0.035 : 0))
        .onHover { hovering = $0 }
    }

    private var summaryLine: String {
        [account.number, account.allowAll ? nil : "chats elegidos", account.trust == .off ? nil : "envía sin preguntar"].compactMap { $0 }.joined(separator: " · ")
    }

    private var summary: some View {
        HStack(spacing: 10) {
            Text(account.name.prefix(1).uppercased())
                .font(.ui(.body, .semibold))
                .frame(width: 28, height: 28).background(Color.primary.opacity(0.09), in: Circle())
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 1) {
                Text(account.name).fontWeight(.medium).lineLimit(1)
                Text(account.trouble ?? summaryLine)
                    .font(.ui(.small)).foregroundStyle(account.needsUser ? AnyShapeStyle(.orange) : AnyShapeStyle(Color.quiet))
                    .lineLimit(3).fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
            if account.state != "unlinked" && account.state != "pairing" {
                Image(systemName: "chevron.right").font(.system(size: 10, weight: .semibold)).foregroundStyle(Color.quiet).opacity(hovering ? 1 : 0.5)
            }
        }
        .padding(.horizontal, 10).padding(.vertical, 9)
        .contentShape(Rectangle())
    }
}

/// El nombre de una cuenta, que se cambia escribiendo encima.
private struct NameField: View {
    let account: Account

    var body: some View {
        Field(prompt: "Nombre de la cuenta", value: account.name, title: true) { Core.shared.rename(account, $0) }.help("Con este nombre la distingue tu asistente")
    }
}

// MARK: Vincular

private struct LinkPage: View {
    /// La cuenta cuya sesión se cerró; nil si es nueva.
    let relinking: String?
    @State private var core = Core.shared
    /// La cuenta nueva, desde que el motor la crea.
    @State private var created: String?

    private var account: Account? {
        if let id = relinking ?? created { return core.accounts.first { $0.id == id } }
        return core.accounts.first { $0.number.isEmpty }
    }

    var body: some View {
        Header(back: back) {
            if let account { NameField(account: account).id(account.id) } else { Spacer() }
        }
        VStack(spacing: 12) {
            if let a = account, let code = core.codes[a.id], let image = Self.qr(code) {
                Image(nsImage: image).interpolation(.none).resizable().frame(width: 216, height: 216)
                    .padding(12).background(.white, in: RoundedRectangle(cornerRadius: Radius.card, style: .continuous))
                    .accessibilityLabel("Código QR para vincular WhatsApp")
                Text("En el móvil: Ajustes › Dispositivos vinculados › Vincular un dispositivo.")
                    .foregroundStyle(Color.quiet).multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
                Text("Esta app no es oficial: WhatsApp podría bloquear la cuenta.")
                    .font(.ui(.small)).foregroundStyle(Color.quiet).multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
            } else if let a = account, a.state == "unlinked" {
                Text(a.detail.isEmpty ? "Para vincularla hace falta un código nuevo." : a.detail)
                    .foregroundStyle(Color.quiet).multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
                Button("Mostrar otro código") { core.pair(a) }.buttonStyle(.mainAction)
            } else {
                ProgressView().controlSize(.small)
            }
        }
        .frame(maxWidth: .infinity, minHeight: 120).padding(.vertical, 6)
        .onChange(of: account, initial: true) { old, a in
            guard let a else { return }
            if relinking == nil { created = a.id }
            let wasLinking = old?.state == "pairing" || old?.state == "connecting"
            guard !a.number.isEmpty, wasLinking || relinking == nil, a.state == "connecting" || a.state == "connected" else { return }
            // Recién vinculada: si ningún asistente la puede usar aún, ese es el siguiente paso.
            Place.shared.page = Assistant.anyConnected || core.accounts.count > 1 ? .home : .assistants
        }
    }

    private func back() {
        if let account, account.state == "pairing" || account.number.isEmpty { core.cancelPairing(account) }
        Place.shared.page = .home
    }

    private static func qr(_ s: String) -> NSImage? {
        let f = CIFilter.qrCodeGenerator()
        f.message = Data(s.utf8)
        f.correctionLevel = "L"
        guard let o = f.outputImage, let c = CIContext().createCGImage(o, from: o.extent) else { return nil }
        return NSImage(cgImage: c, size: o.extent.size)
    }
}

// MARK: Una cuenta

private struct AccountPage: View {
    let account: Account
    @State private var core = Core.shared
    @State private var leaving = false

    private var chats: [Chat] { core.chats[account.id] ?? [] }
    /// Con las dos listas a la vista, cada una ocupa menos.
    private var listHeight: CGFloat { !account.allowAll && account.trust == .list ? 140 : 220 }

    var body: some View {
        Header(back: { Place.shared.page = .home }) { NameField(account: account) }
        section("Qué ve la IA", account.allowAll ? "Puede leer todos los chats de esta cuenta." : "Solo ve los chats marcados y solo escribe en ellos.") {
            Choice(options: [(true, "Todos los chats"), (false, "Solo los elegidos")], value: account.allowAll) { core.setAccess(account, all: $0, chats: chats) }
        }
        if !account.allowAll {
            ChatList(chats: chats, height: listHeight, isOn: \.allowed) { c, on in
                core.setAccess(account, all: false, chats: chats.map { var y = $0; if y.id == c.id { y.allowed = on }; return y })
            }
        }
        section("Enviar sin preguntarte", trustDetail) {
            Choice(options: [(Trust.off, "Nunca"), (.list, "Chats elegidos"), (.all, "Todos")], value: account.trust) { core.setTrust(account, $0, files: account.trustFiles) }
        }
        if account.trust == .list {
            ChatList(chats: account.allowAll ? chats : chats.filter(\.allowed), height: listHeight, isOn: \.trusted) { core.setTrusted(account, $0, $1) }
        }
        if account.trust != .off {
            Toggle(isOn: Binding(get: { account.trustFiles }, set: { core.setTrust(account, account.trust, files: $0) })) {
                HStack { Text("También fotos y archivos"); Spacer(minLength: 0) }
            }
            .toggleStyle(.switch).controlSize(.mini).padding(.horizontal, 12).frame(height: 34).card()
        }
        HStack(spacing: 8) {
            if leaving {
                Text("Se borra su copia local.").font(.ui(.small)).foregroundStyle(Color.quiet)
                Spacer(minLength: 0)
                Button("Cancelar") { leaving = false }.buttonStyle(.action)
                Button("Desvincular") {
                    core.remove(account)
                    Place.shared.page = .home
                }.buttonStyle(ActionButtonStyle(ink: .red))
            } else {
                Text(account.number).font(.ui(.small)).foregroundStyle(Color.quiet).textSelection(.enabled)
                Spacer(minLength: 0)
                Button("Desvincular…") { leaving = true }.buttonStyle(.action)
            }
        }
        .padding(.horizontal, 4)
        .onAppear { core.loadChats(account) }
    }

    private var trustDetail: String {
        switch account.trust {
        case .off: "Apruebas cada envío."
        case .list: "A los chats marcados les escribe sin que lo apruebes."
        case .all: "Escribe a cualquiera sin que lo apruebes, aunque lo haya engañado un mensaje que ha leído."
        }
    }

    private func section(_ title: String, _ detail: String, @ViewBuilder control: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title).fontWeight(.medium).padding(.horizontal, 4)
            control()
            Text(detail).font(.ui(.small)).foregroundStyle(Color.quiet).fixedSize(horizontal: false, vertical: true).padding(.horizontal, 4)
        }
    }
}

/// Chats con un interruptor cada uno.
private struct ChatList: View {
    let chats: [Chat]
    let height: CGFloat
    let isOn: KeyPath<Chat, Bool>
    let set: (Chat, Bool) -> Void
    @State private var query = ""

    private var shown: [Chat] { query.isEmpty ? chats : chats.filter { $0.name.localizedStandardContains(query) } }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 6) {
                Image(systemName: "magnifyingglass").font(.ui(.small)).foregroundStyle(Color.quiet)
                TextField("Buscar", text: $query).textFieldStyle(.plain)
            }
            .padding(.horizontal, 10).frame(height: 30)
            Divider().opacity(0.5)
            ScrollView {
                LazyVStack(spacing: 0) { ForEach(shown) { row($0) } }
            }
            .frame(height: height)
            .overlay { if shown.isEmpty { Text(query.isEmpty ? "No hay chats" : "Ninguno coincide").foregroundStyle(Color.quiet) } }
        }
        .card()
    }

    private func row(_ c: Chat) -> some View {
        Toggle(isOn: Binding(get: { c[keyPath: isOn] }, set: { set(c, $0) })) {
            HStack(spacing: 8) {
                Image(systemName: c.isGroup ? "person.2" : "person").font(.ui(.small)).foregroundStyle(Color.quiet).frame(width: 18)
                Text(c.name).lineLimit(1)
                Spacer(minLength: 0)
            }
        }
        .toggleStyle(.switch).controlSize(.mini)
        .padding(.horizontal, 10).frame(height: 30)
    }
}

// MARK: Asistentes

private struct CopyButton: View {
    let text: String
    @State private var copied = false

    var body: some View {
        Button(copied ? "Copiado" : "Copiar") {
            NSPasteboard.general.clearContents()
            NSPasteboard.general.setString(text, forType: .string)
            copied = true
            DispatchQueue.main.asyncAfter(deadline: .now() + 1.2) { copied = false }
        }
        .buttonStyle(.action).help(text)
    }
}

private struct AssistantsPage: View {
    @State private var connected = Set(Assistant.allCases.filter(\.isConnected))
    @State private var changed: Set<Assistant> = []
    @AppStorage(Core.phoneKey) private var phone = false

    var body: some View {
        Header(back: { Place.shared.page = .home }) {
            Text("Asistentes").font(.ui(.title, .semibold))
            Spacer(minLength: 0)
        }
        VStack(spacing: 0) {
            ForEach(Assistant.allCases) { a in
                let on = connected.contains(a)
                row("App de \(a.rawValue)", detail(a, on)) {
                    Button(on ? "Desconectar" : "Conectar") { toggle(a) }
                        .buttonStyle(ActionButtonStyle(prominent: !on)).disabled(!a.isInstalled)
                }
                Divider().opacity(0.5).padding(.leading, 12)
            }
            row("Claude Code", "Pega el comando en la Terminal") {
                CopyButton(text: Assistant.claudeCode)
            }
            Divider().opacity(0.5).padding(.leading, 12)
            row("Otra app con MCP", "Pega esto en su configuración de servidores") {
                CopyButton(text: Assistant.json)
            }
        }
        .card()
        row("Aprobar desde el móvil", "Si no estás en el Mac, te lo pregunta en tu propio chat de WhatsApp") {
            Toggle("Aprobar desde el móvil", isOn: $phone).labelsHidden().toggleStyle(.switch).controlSize(.mini)
        }
        .card()
    }

    private func row(_ title: String, _ detail: String, @ViewBuilder control: () -> some View) -> some View {
        HStack(spacing: 10) {
            VStack(alignment: .leading, spacing: 1) {
                Text(title).fontWeight(.medium)
                Text(detail).font(.ui(.small)).foregroundStyle(Color.quiet).fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
            control()
        }
        .padding(.horizontal, 12).padding(.vertical, 9)
    }

    private func detail(_ a: Assistant, _ on: Bool) -> String {
        if !a.isInstalled { return "No está en este Mac" }
        // ChatGPT arranca el servidor, pero no en todos los chats le da las herramientas al modelo: github.com/openai/codex/issues/38162
        let modes = "Si un chat no la ve, úsala en Codex"
        if changed.contains(a) { return "Reinicia \(a.rawValue) para que lo note" + (on && a == .chatGPT ? ". \(modes)" : "") }
        if a == .chatGPT { return on ? "Conectada. \(modes)" : modes }
        return on ? "Conectada" : "Se añade a su configuración"
    }

    private func toggle(_ a: Assistant) {
        do {
            if connected.contains(a) { try a.disconnect() } else { try a.connect() }
            connected = Set(Assistant.allCases.filter(\.isConnected))
            changed.insert(a)
        } catch { Core.shared.problem = error.localizedDescription }
    }
}
