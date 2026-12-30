import SwiftUI

/// La ficha de una persona, igual que la guarda el motor.
struct Person: Codable, Identifiable, Hashable {
    struct Number: Codable, Hashable { var jid: String; var label = "" }
    /// Con `out`, «esta persona `kind` la otra»; si no, al revés.
    struct Link: Codable, Hashable { var person: String; var kind: String; var out: Bool }

    var id = String(UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased().prefix(12))
    var name: String
    var aliases = "", about = "", notes = "", send = ""
    var numbers: [Number] = []
    /// Cuenta → número al que se le escribe desde ella.
    var routes: [String: String] = [:]
    var links: [Link] = []
    /// Lo que ha anotado la IA y lo que se ha deducido en el Mac.
    var learned = "", hint = ""
}

/// Alguien de la agenda de WhatsApp.
struct Contact: Decodable, Identifiable, Hashable {
    let jid, name, push: String
    var id: String { jid }
    var title: String { name.isEmpty ? push : name }
}

func pretty(_ jid: String) -> String { "+" + (jid.split(separator: "@").first ?? "") }

private func fold(_ s: String) -> String { s.folding(options: [.caseInsensitive, .diacriticInsensitive], locale: nil) }

private func matches(_ query: String, _ fields: String...) -> Bool {
    let hay = fold(fields.joined(separator: " "))
    let number = query.filter(\.isNumber)
    if number.count >= 6, hay.filter(\.isNumber).contains(number) { return true }
    return fold(query).split(separator: " ").allSatisfy { hay.contains($0) }
}

// MARK: La lista

struct PeoplePage: View {
    @State private var core = Core.shared
    @State private var query = ""

    private var people: [Person] {
        query.isEmpty ? core.people : core.people.filter { matches(query, $0.name, $0.aliases, $0.about, $0.numbers.map(\.jid).joined(separator: " ")) }
    }
    private var contacts: [Contact] {
        guard !query.isEmpty else { return [] }
        let taken = Set(core.people.flatMap(\.numbers).map(\.jid))
        return Array(core.contacts.lazy.filter { !taken.contains($0.jid) && matches(query, $0.name, $0.push, $0.jid) }.prefix(40))
    }

    var body: some View {
        Header(back: { Place.shared.page = .home }) {
            Text("Contactos").font(.ui(.title, .semibold))
            Spacer(minLength: 0)
        }
        VStack(spacing: 0) {
            HStack(spacing: 6) {
                Image(systemName: "magnifyingglass").font(.ui(.small)).foregroundStyle(Color.quiet)
                TextField("Buscar en tu agenda", text: $query).textFieldStyle(.plain)
            }
            .padding(.horizontal, 10).frame(height: 32)
            Divider().opacity(0.5)
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) {
                    ForEach(people) { p in
                        row("person.text.rectangle", p.name, [p.about, p.hint, p.numbers.map { pretty($0.jid) }.joined(separator: " · ")].first { !$0.isEmpty } ?? "", "chevron.right") {
                            Place.shared.page = .person(p.id)
                        }
                    }
                    if !contacts.isEmpty {
                        Text("Crear ficha").font(.ui(.small, .medium)).foregroundStyle(Color.quiet).padding(.horizontal, 12).padding(.top, 10).padding(.bottom, 2)
                        ForEach(contacts) { c in
                            row("person", c.title, pretty(c.jid), "plus") { create(c) }
                        }
                    }
                }
                .padding(.vertical, 4)
            }
            .frame(height: 300)
            .overlay {
                if people.isEmpty && contacts.isEmpty {
                    Text(query.isEmpty ? core.auto ? "Las fichas aparecerán aquí según se lean tus chats." : "Busca a alguien para crear su ficha. La IA la tendrá en cuenta al escribirle." : "Nadie coincide")
                        .foregroundStyle(Color.quiet).multilineTextAlignment(.center).padding(30)
                }
            }
        }
        .card()
        Toggle(isOn: Binding(get: { core.auto }, set: { core.setAuto($0) })) {
            VStack(alignment: .leading, spacing: 0) {
                Text("Rellenar solas")
                Text("Aprende de tus chats, en tu Mac, y de lo que anote la IA.").font(.ui(.small)).foregroundStyle(Color.quiet)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .toggleStyle(.switch).controlSize(.small)
        .padding(.horizontal, 12).padding(.vertical, 8).card()
        .onAppear { core.loadContacts() }
    }

    private func create(_ c: Contact) {
        let p = Person(name: c.title, numbers: [.init(jid: c.jid)])
        core.save(p)
        Place.shared.page = .person(p.id)
    }

    private func row(_ icon: String, _ title: String, _ detail: String, _ trailing: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 9) {
                Image(systemName: icon).font(.ui(.small)).foregroundStyle(Color.quiet).frame(width: 18)
                VStack(alignment: .leading, spacing: 0) {
                    Text(title).lineLimit(1)
                    Text(detail).font(.ui(.small)).foregroundStyle(Color.quiet).lineLimit(1)
                }
                Spacer(minLength: 0)
                Image(systemName: trailing).font(.system(size: 10, weight: .semibold)).foregroundStyle(Color.quiet)
            }
            .padding(.horizontal, 12).frame(height: 38).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}

// MARK: Una ficha

struct PersonPage: View {
    let person: Person
    @State private var core = Core.shared
    @State private var number = ""
    @State private var leaving = false

    /// Números con el mismo nombre que aún no son de nadie: mucha gente tiene más de uno.
    private var suggestions: [Contact] {
        let taken = Set(core.people.flatMap(\.numbers).map(\.jid))
        let titles = [person.name] + person.aliases.split(separator: ",").map { $0.trimmingCharacters(in: .whitespaces) }
        return Array(core.contacts.lazy.filter { c in
            !taken.contains(c.jid) && titles.contains { t in
                fold(c.name) == fold(t) || fold(c.push) == fold(t) || t.contains(" ") && (matches(t, c.name) || matches(t, c.push))
            }
        }.prefix(3))
    }

    private func change(_ f: (inout Person) -> Void) {
        guard var p = core.people.first(where: { $0.id == person.id }) else { return } // recién borrada
        f(&p)
        if p != person { core.save(p) }
    }

    var body: some View {
        Header(back: { Place.shared.page = .people }) {
            Field(prompt: "Nombre", value: person.name, title: true) { v in if !v.isEmpty { change { $0.name = v } } }
        }
        ScrollView {
            VStack(alignment: .leading, spacing: 10) {
                numbers
                if person.numbers.count > 1 { routes }
                about
                if !person.learned.isEmpty || !person.hint.isEmpty { learned }
                links
                permission
            }
        }
        .scrollIndicators(.never)
        .frame(height: 440)
        HStack(spacing: 8) {
            Text(leaving ? "Sus mensajes no se tocan." : "Se guarda al momento.").font(.ui(.small)).foregroundStyle(Color.quiet)
            Spacer(minLength: 0)
            if leaving {
                Button("Cancelar") { leaving = false }.buttonStyle(.action)
                Button("Borrar") {
                    core.delete(person)
                    Place.shared.page = .people
                }.buttonStyle(ActionButtonStyle(ink: .red))
            } else {
                Button("Borrar ficha…") { leaving = true }.buttonStyle(.action)
            }
        }
        .padding(.horizontal, 4)
        .onAppear { core.loadContacts() }
    }

    private var numbers: some View {
        VStack(spacing: 0) {
            ForEach(person.numbers, id: \.jid) { n in
                line {
                    Text(pretty(n.jid)).textSelection(.enabled)
                    Field(prompt: "trabajo, personal…", value: n.label) { v in
                        change { p in if let i = p.numbers.firstIndex(where: { $0.jid == n.jid }) { p.numbers[i].label = v } }
                    }
                    icon("xmark", "Quitar este número") { change { p in p.numbers.removeAll { $0.jid == n.jid }; p.routes = p.routes.filter { $0.value != n.jid } } }
                }
            }
            ForEach(suggestions) { c in
                line {
                    VStack(alignment: .leading, spacing: 0) {
                        Text("¿También es \(pretty(c.jid))?")
                        Text(c.title).font(.ui(.small)).foregroundStyle(Color.quiet).lineLimit(1)
                    }
                    Spacer(minLength: 0)
                    icon("plus", "Añadir este número") { add(c.jid) }
                }
            }
            line {
                TextField("Añadir número con prefijo", text: $number).textFieldStyle(.plain).onSubmit(addTyped)
                if !number.isEmpty { icon("plus", "Añadir", addTyped) }
            }
        }
        .card()
    }

    private var routes: some View {
        VStack(spacing: 0) {
            ForEach(core.accounts) { a in
                line {
                    Text("Desde \(a.name)").lineLimit(1)
                    Spacer(minLength: 0)
                    Picker("Desde \(a.name)", selection: Binding(get: { person.routes[a.id] ?? "" }, set: { v in change { $0.routes[a.id] = v.isEmpty ? nil : v } })) {
                        Text("Cualquiera").tag("")
                        ForEach(person.numbers, id: \.jid) { n in Text(n.label.isEmpty ? pretty(n.jid) : "\(n.label) · \(pretty(n.jid))").tag(n.jid) }
                    }
                    .labelsHidden().buttonStyle(.borderless).fixedSize()
                }
            }
        }
        .card()
    }

    private var about: some View {
        VStack(spacing: 0) {
            line { Field(prompt: "Apodos, separados por comas", value: person.aliases) { v in change { $0.aliases = v } } }
            line { Field(prompt: "Quién es: empresa, cargo…", value: person.about) { v in change { $0.about = v } } }
            Field(prompt: "Tus notas para la IA", value: person.notes, lines: 3...8) { v in change { $0.notes = v } }
                .padding(.horizontal, 12).padding(.vertical, 9)
        }
        .card()
    }

    private var learned: some View {
        VStack(alignment: .leading, spacing: 0) {
            if !person.learned.isEmpty {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Anotado por la IA").font(.ui(.small)).foregroundStyle(Color.quiet)
                    Field(prompt: "Anotado por la IA", value: person.learned, lines: 1...8) { v in change { $0.learned = v } }
                }
                .padding(.horizontal, 12).padding(.vertical, 9)
            }
            if !person.hint.isEmpty {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Deducido de vuestros chats").font(.ui(.small)).foregroundStyle(Color.quiet)
                    Text(person.hint).fixedSize(horizontal: false, vertical: true)
                }
                .padding(.horizontal, 12).padding(.vertical, 9)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .card()
    }

    @ViewBuilder private var links: some View {
        let others = core.people.filter { $0.id != person.id }
        if !others.isEmpty {
            VStack(spacing: 0) {
                ForEach(person.links, id: \.self) { l in
                    let other = core.people.first { $0.id == l.person }?.name ?? ""
                    line {
                        Text(l.out ? "\(l.kind) \(other)" : "\(other) \(l.kind) \(person.name)").lineLimit(2)
                        Spacer(minLength: 0)
                        icon("xmark", "Quitar esta relación") { change { p in p.links.removeAll { $0 == l } } }
                    }
                }
                line {
                    Menu("Añadir relación") {
                        ForEach(["trabaja con", "es jefe o jefa de", "es pareja de", "es familia de", "es amistad de"], id: \.self) { kind in
                            Menu(kind) {
                                ForEach(others) { o in
                                    Button(o.name) { change { p in
                                        let l = Person.Link(person: o.id, kind: kind, out: true)
                                        if !p.links.contains(l) { p.links.append(l) }
                                    } }
                                }
                            }
                        }
                    }
                    .menuStyle(.borderlessButton).fixedSize()
                    Spacer(minLength: 0)
                }
            }
            .card()
        }
    }

    private var permission: some View {
        VStack(alignment: .leading, spacing: 6) {
            line {
                Text("Al escribirle")
                Spacer(minLength: 0)
                Picker("Al escribirle", selection: Binding(get: { person.send }, set: { v in change { $0.send = v } })) {
                    Text("Como la cuenta").tag("")
                    Text("Sin preguntarme").tag("free")
                    Text("Preguntarme siempre").tag("ask")
                    Text("No escribirle nunca").tag("never")
                }
                .labelsHidden().buttonStyle(.borderless).fixedSize()
            }
            .card()
            if person.send == "free" {
                Text("Solo textos. Los archivos siguen lo que diga cada cuenta.").font(.ui(.small)).foregroundStyle(Color.quiet).padding(.horizontal, 4)
            }
        }
    }

    private func add(_ jid: String) { change { p in if !p.numbers.contains(where: { $0.jid == jid }) { p.numbers.append(.init(jid: jid)) } } }

    private func addTyped() {
        let digits = number.filter(\.isNumber)
        guard digits.count >= 7 else { return }
        add("\(digits)@s.whatsapp.net")
        number = ""
    }

    private func line(@ViewBuilder _ content: () -> some View) -> some View {
        HStack(spacing: 8, content: content).padding(.horizontal, 12).frame(minHeight: 34)
            .overlay(alignment: .bottom) { Divider().opacity(0.35) }
    }

    private func icon(_ name: String, _ help: String, _ action: @escaping () -> Void) -> some View {
        Button(action: action) { Image(systemName: name).font(.system(size: 10, weight: .semibold)).frame(width: 20, height: 20).contentShape(Rectangle()) }
            .buttonStyle(.plain).foregroundStyle(Color.quiet).help(help).accessibilityLabel(help)
    }
}

/// Un texto que se cambia escribiendo encima y se guarda al salir.
struct Field: View {
    let prompt: String
    let value: String
    var title = false
    var lines: ClosedRange<Int>?
    let save: (String) -> Void
    @State private var text = ""
    @FocusState private var focused: Bool

    var body: some View {
        Group {
            if let lines { TextField(prompt, text: $text, axis: .vertical).lineLimit(lines) } else { TextField(prompt, text: $text) }
        }
        .textFieldStyle(.plain).font(title ? .ui(.title, .semibold) : .ui(.body)).focused($focused)
        .padding(.horizontal, title ? 8 : 0).frame(height: title ? 26 : nil)
        .background(Color.primary.opacity(!title ? 0 : focused ? 0.09 : 0.04), in: RoundedRectangle(cornerRadius: Radius.small, style: .continuous))
        .accessibilityLabel(prompt)
        .onAppear { text = value }
        .onChange(of: value) { if !focused { text = value } }
        .onSubmit { focused = false }
        .onChange(of: focused) { if !focused { commit() } }
        .onDisappear(perform: commit)
        .onReceive(NotificationCenter.default.publisher(for: NSWindow.didResignKeyNotification)) { _ in if focused { commit() } }
    }

    private func commit() {
        let new = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if title && new.isEmpty { text = value } else if new != value { save(new) }
    }
}
