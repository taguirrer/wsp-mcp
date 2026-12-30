import Foundation

/// Pone y quita este servidor en el texto de una configuración, sin tocar lo demás.
enum ServerConfig {
    enum Format { case json, toml }
    struct Unreadable: Error {}

    static let name = "wsp"
    /// Como se llamaba hasta la 0.7.
    private static let former = "local-whatsapp"
    /// ChatGPT corta las llamadas a los 60 segundos si no se le dice otra cosa, aunque reciba avisos de
    /// progreso. Una aprobación espera 15 minutos y wait_for_reply, hasta 24 horas: esto son 25.
    private static let toolTimeout = 90_000

    /// El programa que arranca la configuración, o nil si el servidor no está.
    static func command(in text: String, _ format: Format, name: String = name) -> String? {
        switch format {
        case .json:
            return (((try? object(text))?["mcpServers"] as? [String: Any])?[name] as? [String: Any])?["command"] as? String
        case .toml:
            let lines = text.components(separatedBy: "\n")
            for line in tables(in: lines, name).filter(\.isMain).flatMap({ lines[$0.lines] }) {
                let sides = line.split(separator: "=", maxSplits: 1).map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
                guard sides.count == 2, sides[0] == "command" else { continue }
                return (try? JSONSerialization.jsonObject(with: Data(sides[1].utf8), options: .fragmentsAllowed)) as? String
                    ?? sides[1].trimmingCharacters(in: CharacterSet(charactersIn: "\"'"))
            }
            return nil
        }
    }

    static func adding(_ command: String, to text: String, _ format: Format) throws -> String {
        switch format {
        case .json:
            return try editing(text) { $0[name] = ["command": command, "args": ["bridge"]] }
        case .toml:
            // Las tablas que cuelgan de la nuestra guardan lo que el usuario ha permitido: se quedan.
            var rest = try removing(from: text, onlyMain: true)
            while rest.last?.isNewline == true { rest.removeLast() }
            let table = "[mcp_servers.\(name)]\ncommand = \(try quoted(command))\nargs = [\"bridge\"]\nstartup_timeout_sec = 20\ntool_timeout_sec = \(toolTimeout)\n"
            return rest.isEmpty ? table : rest + "\n\n" + table
        }
    }

    static func removing(from text: String, _ format: Format) throws -> String {
        format == .json ? try editing(text) { $0[name] = nil } : try removing(from: text, onlyMain: false)
    }

    /// Si estaba conectada la 0.7, pone este servidor en su lugar; si no, nil. Conserva lo que el
    /// usuario haya permitido en las tablas que cuelgan de la suya.
    static func adopting(_ command: String, in text: String, _ format: Format) throws -> String? {
        guard self.command(in: text, format, name: former)?.hasSuffix("/whatsapp-mcp") == true else { return nil }
        switch format {
        case .json:
            return try adding(command, to: editing(text) { $0[former] = nil }, .json)
        case .toml:
            var lines = text.components(separatedBy: "\n")
            let isNew = tables(in: lines, name).isEmpty
            for t in tables(in: lines, former).reversed() {
                if !isNew { lines.removeSubrange(t.lines); continue }
                let i = t.lines.lowerBound
                if let r = lines[i].range(of: former) { lines[i].replaceSubrange(r, with: name) }
            }
            return try adding(command, to: lines.joined(separator: "\n"), .toml)
        }
    }

    // MARK: TOML

    private static func removing(from text: String, onlyMain: Bool) throws -> String {
        var lines = text.components(separatedBy: "\n")
        // El servidor también se puede escribir sin su propia tabla. Eso no se sabe editar, y añadir la
        // tabla lo repetiría: ChatGPT dejaría de leer el archivo entero.
        let other = #"^\s*(["']?mcp_servers["']?\s*=|(["']?mcp_servers["']?\s*\.\s*)?["']?\#(name)["']?\s*[.=])"#
        guard !lines.contains(where: { $0.range(of: other, options: .regularExpression) != nil }) else { throw Unreadable() }
        for t in tables(in: lines, name).reversed() where t.isMain || !onlyMain { lines.removeSubrange(t.lines) }
        return lines.joined(separator: "\n")
    }

    /// Nuestra tabla y las que cuelgan de ella, sin los comentarios que preceden a la siguiente.
    private static func tables(in lines: [String], _ name: String) -> [(lines: Range<Int>, isMain: Bool)] {
        let headers = lines.indices.compactMap { i -> (line: Int, name: String)? in
            let s = lines[i].trimmingCharacters(in: .whitespaces)
            guard s.hasPrefix("["), let end = s.firstIndex(of: "]") else { return nil }
            return (i, s[..<end].filter { !"[\"' \t".contains($0) })
        }
        let main = "mcp_servers.\(name)"
        return headers.enumerated().compactMap { n, h in
            guard h.name == main || h.name.hasPrefix(main + ".") else { return nil }
            var end = n + 1 < headers.count ? headers[n + 1].line : lines.count
            if end < lines.count {
                while end > h.line + 1, lines[end - 1].trimmingCharacters(in: .whitespaces).hasPrefix("#") { end -= 1 }
            }
            return (h.line..<end, h.name == main)
        }
    }

    /// Los escapes de JSON valen en una cadena de TOML.
    private static func quoted(_ s: String) throws -> String {
        String(decoding: try JSONSerialization.data(withJSONObject: s, options: [.fragmentsAllowed, .withoutEscapingSlashes]), as: UTF8.self)
    }

    // MARK: JSON

    private static func object(_ text: String) throws -> [String: Any] {
        if text.allSatisfy(\.isWhitespace) { return [:] }
        guard let root = (try? JSONSerialization.jsonObject(with: Data(text.utf8))) as? [String: Any] else { throw Unreadable() }
        return root
    }

    private static func editing(_ text: String, _ change: (inout [String: Any]) -> Void) throws -> String {
        var root = try object(text)
        guard root["mcpServers"] == nil || root["mcpServers"] is [String: Any] else { throw Unreadable() }
        var servers = root["mcpServers"] as? [String: Any] ?? [:]
        change(&servers)
        root["mcpServers"] = servers
        return String(decoding: try JSONSerialization.data(withJSONObject: root, options: [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]), as: UTF8.self)
    }
}
