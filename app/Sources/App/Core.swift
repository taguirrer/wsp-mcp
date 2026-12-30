import AppKit
import Observation

/// A quién escribe la IA sin preguntar.
enum Trust: String { case off, list, all }

struct Account: Identifiable, Hashable {
    let id, name, number, state, detail: String
    let allowAll: Bool
    let trust: Trust
    /// Los archivos se autorizan aparte de los textos.
    let trustFiles: Bool

    /// Qué decir de la cuenta; nil cuando todo va bien.
    var trouble: String? {
        switch state {
        case "connected": nil
        case "unlinked": detail.isEmpty ? "Sesión cerrada" : detail
        case "offline", "error": detail.isEmpty ? "Sin conexión" : detail
        default: "Conectando…"
        }
    }
    /// Un corte pasajero no es un problema; una sesión cerrada, sí.
    var needsUser: Bool { ["unlinked", "offline", "error"].contains(state) }
}

struct Chat: Identifiable, Hashable {
    let id, name: String
    let isGroup: Bool
    var allowed: Bool
    var trusted: Bool
}

/// Un asistente espera a que alguien conteste.
struct Wait: Identifiable, Hashable {
    let id, name, from, by: String
    let until: Date
}

/// Un envío que ha salido sin preguntar.
struct Sent {
    let from, to, text, file: String
    let isGroup: Bool
}

struct Approval: Identifiable {
    struct File { let origin, path, name, kind: String; let size: Int64 }
    /// Qué se pregunta: un envío, un cambio en una ficha o uno en los ajustes.
    enum Kind: String { case send, contact, settings }
    let id: String
    let kind: Kind
    /// Qué asistente lo pide.
    let by: String
    let from, to, detail, warning, text, quote: String
    let isGroup: Bool
    let file: File?
    let seconds: Double
    let deadline: Date
}

/// Junta los trozos que llegan por la tubería en líneas completas.
/// Solo lo usa la cola de lectura del FileHandle, que es secuencial.
private final class LineReader: @unchecked Sendable {
    private var buffer = Data()

    func append(_ d: Data) -> [Data] {
        buffer.append(d)
        var parts = buffer.split(separator: 10, omittingEmptySubsequences: false).map { Data($0) }
        buffer = parts.removeLast()
        return parts
    }
}

/// Arranca chats-mcp y habla con él: una línea JSON por mensaje.
@MainActor @Observable
final class Core {
    static let shared = Core()

    private(set) var accounts: [Account] = []
    /// El código QR de cada cuenta que se está vinculando.
    private(set) var codes: [String: String] = [:]
    private(set) var chats: [String: [Chat]] = [:]
    private(set) var waits: [Wait] = []
    private(set) var people: [Person] = []
    /// Las fichas se crean y se completan solas.
    private(set) var auto = true
    private(set) var contacts: [Contact] = []
    private(set) var ready = false
    /// Lo último que ha ido mal, hasta que el usuario lo quita o algo sale bien.
    var problem: String?
    var pending = 0

    /// Se llama la primera vez que se sabe qué cuentas hay.
    @ObservationIgnored var onReady: () -> Void = {}
    @ObservationIgnored private var process: Process?
    @ObservationIgnored private var input: FileHandle?
    /// El motor se ha parado varias veces seguidas: se sigue intentando, pero cada mucho.
    private(set) var stalled = false
    @ObservationIgnored private var restarts = 0
    @ObservationIgnored private var restart: DispatchWorkItem?
    @ObservationIgnored private var started = Date.distantPast
    /// Por qué dice el motor que se ha parado.
    @ObservationIgnored private var reason = ""
    @ObservationIgnored private var quitting = false
    @ObservationIgnored private var down = false

    static var binary: URL { Bundle.main.bundleURL.appending(path: "Contents/MacOS/chats-mcp") }

    var icon: StatusIcon.State {
        if pending > 0 { return .waiting }
        if problem != nil || accounts.contains(where: \.needsUser) { return .problem }
        if !ready || accounts.contains(where: { $0.trouble != nil }) { return .connecting }
        return accounts.isEmpty ? .empty : .ready
    }

    func start() {
        signal(SIGPIPE, SIG_IGN)
        restart?.cancel()
        restart = nil
        guard process == nil, !quitting else { return }
        started = .now
        reason = ""
        let p = Process(), stdin = Pipe(), stdout = Pipe(), stderr = Pipe()
        p.executableURL = Self.binary
        // En las pruebas se reenvían -data y -demo; en uso normal no hay argumentos.
        p.arguments = CommandLine.arguments.dropFirst().filter { !$0.hasPrefix("-NS") && !$0.hasPrefix("-Apple") }
        p.standardInput = stdin
        p.standardOutput = stdout
        p.standardError = stderr
        let lines = LineReader(), complaints = LineReader()
        stdout.fileHandleForReading.readabilityHandler = { h in
            let d = h.availableData
            if d.isEmpty { h.readabilityHandler = nil; return }
            for line in lines.append(d) {
                DispatchQueue.main.async { MainActor.assumeIsolated { Core.shared.receive(line) } }
            }
        }
        stderr.fileHandleForReading.readabilityHandler = { h in
            let d = h.availableData
            if d.isEmpty { h.readabilityHandler = nil; return }
            for line in complaints.append(d) {
                let s = String(decoding: line, as: UTF8.self)
                Log.write("motor: \(s)")
                let mark = "chats-mcp: "
                if s.hasPrefix(mark) { DispatchQueue.main.async { MainActor.assumeIsolated { Core.shared.reason = String(s.dropFirst(mark.count)) } } }
            }
        }
        // Un momento después, para que dé tiempo a leer el motivo.
        p.terminationHandler = { p in
            let how = "\(p.terminationReason == .uncaughtSignal ? "señal" : "código") \(p.terminationStatus)"
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.2) { MainActor.assumeIsolated { Core.shared.stopped(how) } }
        }
        do {
            try p.run()
            process = p
            input = stdin.fileHandleForWriting
        } catch {
            reason = error.localizedDescription
            stopped("no ha arrancado")
        }
    }

    func quit() {
        quitting = true
        restart?.cancel()
        if Updater.shared.readyVersion != nil { markUpdating() } // se instala al cerrarla
        try? input?.close()
        Log.write("se cierra la app")
        Log.flush()
    }

    private func stopped(_ how: String) {
        process = nil
        input = nil
        guard !quitting else { return }
        Log.write("el motor se ha parado (\(how)) \(reason)")
        ApprovalPanels.shared.closeAll()
        codes = [:]
        waits = []
        problem = "La conexión con WhatsApp se ha parado" + (reason.isEmpty ? "." : ": \(reason).")
        down = true
        // Si llevaba un rato bien, es un fallo suelto y no otro de una racha.
        if started.timeIntervalSinceNow < -60 { restarts = 0 }
        restarts += 1
        stalled = restarts > 5
        let again = DispatchWorkItem { MainActor.assumeIsolated { Core.shared.start() } }
        restart = again
        DispatchQueue.main.asyncAfter(deadline: .now() + (stalled ? 300 : 2), execute: again)
    }

    /// Vuelve a arrancar el motor ya, si está parado.
    func retry() {
        guard process == nil, restart != nil else { return }
        restarts = 0
        stalled = false
        start()
    }

    private func send(_ cmd: String, _ account: String = "", _ more: [String: Any] = [:]) {
        let o = more.merging(["cmd": cmd, "account": account]) { a, _ in a }
        guard let d = try? JSONSerialization.data(withJSONObject: o) else { return }
        try? input?.write(contentsOf: d + [10])
    }

    /// Para que el puente no abra la app mientras se cambia por la nueva.
    func markUpdating() { send("updating") }

    /// Nadie está a medias de nada: se puede reiniciar sin cortar a nadie.
    var isIdle: Bool { pending == 0 && waits.isEmpty && codes.isEmpty && Self.secondsIdle > 600 }

    func add(name: String) { send("add", "", ["name": name]) }
    func pair(_ a: Account) { send("pair", a.id) }
    func cancelPairing(_ a: Account) { codes[a.id] = nil; send("cancel", a.id) }
    func rename(_ a: Account, _ name: String) { send("rename", a.id, ["name": name]) }
    func remove(_ a: Account) { send("remove", a.id) }
    func loadChats(_ a: Account) { send("chats", a.id) }

    func setAccess(_ a: Account, all: Bool, chats: [Chat]) {
        send("allow", a.id, ["mode": all ? "all" : "list", "chats": chats.filter(\.allowed).map(\.id)])
    }

    func setTrust(_ a: Account, _ t: Trust, files: Bool) { send("trust", a.id, ["mode": t.rawValue, "files": files]) }
    func setTrusted(_ a: Account, _ c: Chat, _ on: Bool) { send("trust_chat", a.id, ["chat": c.id, "on": on]) }

    func stop(_ w: Wait) { send("wait_stop", "", ["id": w.id]) }

    func loadContacts() { send("contacts") }
    func setAuto(_ on: Bool) { auto = on; send("auto", "", ["on": on]) }
    func delete(_ p: Person) {
        people.removeAll { $0.id == p.id }
        send("person_delete", "", ["id": p.id])
    }

    /// La pantalla cambia ya; el motor contesta con la lista buena, también si no lo acepta.
    func save(_ p: Person) {
        guard let d = try? JSONEncoder().encode(p), let o = try? JSONSerialization.jsonObject(with: d) else { return }
        if let i = people.firstIndex(where: { $0.id == p.id }) { people[i] = p } else { people.append(p) }
        problem = nil
        send("person", "", ["person": o])
    }

    /// Pregunta también en el chat de WhatsApp del usuario: enseguida si no hay nadie delante del
    /// Mac, o si pasan 20 segundos sin respuesta aquí.
    private func askPhone(_ id: String) {
        guard UserDefaults.standard.bool(forKey: Self.phoneKey) else { return }
        DispatchQueue.main.asyncAfter(deadline: .now() + (Self.isAway ? 0 : 20)) {
            if ApprovalPanels.shared.contains(id) { self.send("phone", "", ["id": id]) }
        }
    }

    static let phoneKey = "approveFromPhone"

    private static var isAway: Bool {
        let session = CGSessionCopyCurrentDictionary() as? [String: Any]
        if session?["CGSSessionScreenIsLocked"] as? Bool == true { return true }
        return secondsIdle > 60
    }

    private static var secondsIdle: Double {
        CGEventSource.secondsSinceLastEventType(.combinedSessionState, eventType: CGEventType(rawValue: ~0)!)
    }

    func answer(_ id: String, ok: Bool, text: String? = nil) {
        send("answer", "", ["id": id, "ok": ok].merging(text.map { ["text": $0] } ?? [:]) { a, _ in a })
        pending = ApprovalPanels.shared.count
    }

    private func receive(_ line: Data) {
        guard let o = try? JSONSerialization.jsonObject(with: line) as? [String: Any], let ev = o["ev"] as? String else { return }
        func str(_ k: String, in d: [String: Any]? = nil) -> String { (d ?? o)[k] as? String ?? "" }
        switch ev {
        case "accounts":
            let before = Dictionary(accounts.map { ($0.id, $0) }) { a, _ in a }
            accounts = (o["accounts"] as? [[String: Any]] ?? []).map {
                Account(id: str("id", in: $0), name: str("name", in: $0), number: str("me", in: $0), state: str("state", in: $0),
                        detail: str("detail", in: $0), allowAll: $0["all"] as? Bool ?? true,
                        trust: Trust(rawValue: str("trust", in: $0)) ?? .off, trustFiles: $0["trust_files"] as? Bool ?? false)
            }
            for (i, a) in accounts.enumerated() where before[a.id]?.state != a.state || before[a.id]?.detail != a.detail {
                Log.write("cuenta \(i + 1): \(a.state) \(a.detail)")
            }
            for a in accounts where a.state != "pairing" { codes[a.id] = nil }
            if down { down = false; stalled = false; problem = nil }
            if !ready {
                ready = true
                onReady()
            }
        case "qr":
            codes[str("account")] = str("code")
        case "chats":
            chats[str("account")] = (o["chats"] as? [[String: Any]] ?? []).map {
                Chat(id: str("jid", in: $0), name: str("name", in: $0), isGroup: $0["group"] as? Bool ?? false, allowed: $0["allowed"] as? Bool ?? false,
                     trusted: $0["trusted"] as? Bool ?? false)
            }
        case "waits":
            waits = (o["waits"] as? [[String: Any]] ?? []).map {
                Wait(id: str("id", in: $0), name: str("name", in: $0), from: str("from", in: $0), by: str("by", in: $0), until: Date(timeIntervalSince1970: $0["until"] as? Double ?? 0))
            }
        case "people", "contacts":
            struct List: Decodable { let people: [Person]?, contacts: [Contact]?, auto: Bool? }
            guard let l = try? JSONDecoder().decode(List.self, from: line) else { return }
            if let p = l.people { people = p }
            if let a = l.auto { auto = a }
            if let c = l.contacts { contacts = c }
        case "approve":
            let file = (o["file"] as? [String: Any]).map {
                Approval.File(origin: str("origin", in: $0), path: str("path", in: $0), name: str("name", in: $0), kind: str("kind", in: $0),
                              size: ($0["size"] as? NSNumber)?.int64Value ?? 0)
            }
            let seconds = o["seconds"] as? Double ?? 300
            ApprovalPanels.shared.show(Approval(
                id: str("id"), kind: Approval.Kind(rawValue: str("kind")) ?? .send, by: str("by"), from: str("from"), to: str("to"), detail: str("detail"), warning: str("warn"), text: str("text"), quote: str("quote"),
                isGroup: o["group"] as? Bool ?? false, file: file, seconds: seconds, deadline: .now + seconds))
            pending = ApprovalPanels.shared.count
            askPhone(str("id"))
        case "cancel":
            ApprovalPanels.shared.close(str("id"))
            pending = ApprovalPanels.shared.count
        case "prepare":
            let id = str("id"), kind = str("kind")
            let src = URL(filePath: str("src")), dst = URL(filePath: str("dst")), thumb = URL(filePath: str("thumb"))
            Task.detached {
                var r: [String: Any] = ["id": id, "ok": true]
                do {
                    let i = kind == "video" ? try await MediaPrep.video(src, to: dst, thumb: thumb) : try MediaPrep.image(src, to: dst, thumb: thumb)
                    r["width"] = i.width; r["height"] = i.height; r["seconds"] = i.seconds
                } catch {
                    r["ok"] = false; r["error"] = error.localizedDescription
                }
                let reply = r
                await MainActor.run { Core.shared.send("answer", "", reply) }
            }
        case "app":
            let id = str("id")
            Task {
                let r = await Settings.handle(o)
                send("answer", "", r.merging(["id": id]) { a, _ in a })
            }
        case "study":
            let id = str("id"), name = str("name"), chunks = o["chunks"] as? [String] ?? []
            Task.detached(priority: .utility) {
                var r: (kinds: [String], topics: [String])?
                if #available(macOS 26.0, *) { r = await Reader.shared.study(name, chunks) }
                let (ok, kinds, topics) = (r != nil, r?.kinds ?? [], r?.topics ?? [])
                await MainActor.run {
                    Core.shared.send("answer", "", ["id": id, "ok": ok, "kinds": kinds, "topics": topics])
                }
            }
        case "sent":
            problem = nil
            if o["trusted"] as? Bool == true {
                SentNotice.shared.show(Sent(from: str("from"), to: str("to"), text: str("text"), file: str("file"), isGroup: o["group"] as? Bool ?? false))
            }
        case "error":
            problem = str("text")
            Log.write("error: \(str("text"))")
        default: break
        }
    }
}
