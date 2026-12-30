import AppKit

/// Los asistentes de este Mac que pueden arrancar el servidor por su cuenta, una vez añadido a su
/// configuración.
@MainActor
enum Assistant: String, CaseIterable, Identifiable {
    case claude = "Claude"
    /// La app de ChatGPT comparte el archivo con Codex.
    case chatGPT = "ChatGPT"

    nonisolated var id: String { rawValue }

    private var bundleID: String { self == .claude ? "com.anthropic.claudefordesktop" : "com.openai.codex" }
    private var format: ServerConfig.Format { self == .claude ? .json : .toml }
    private var file: URL {
        FileManager.default.homeDirectoryForCurrentUser
            .appending(path: self == .claude ? "Library/Application Support/Claude/claude_desktop_config.json" : ".codex/config.toml")
    }

    var isInstalled: Bool {
        NSWorkspace.shared.urlForApplication(withBundleIdentifier: bundleID) != nil
            || FileManager.default.fileExists(atPath: file.deletingLastPathComponent().path)
    }

    var isConnected: Bool {
        (try? String(contentsOf: file, encoding: .utf8)).flatMap { ServerConfig.command(in: $0, format) } == Core.binary.path
    }

    static var anyConnected: Bool { allCases.contains(where: \.isConnected) }

    func connect() throws { try edit { try ServerConfig.adding(Core.binary.path, to: $0, format) } }
    func disconnect() throws { try edit { try ServerConfig.removing(from: $0, format) } }

    /// Si la versión anterior estaba conectada, conecta esta en su lugar.
    func adoptFormer() throws {
        guard let text = try? String(contentsOf: file, encoding: .utf8),
              try ServerConfig.adopting(Core.binary.path, in: text, format) != nil else { return }
        try edit { try ServerConfig.adopting(Core.binary.path, in: $0, format) ?? $0 }
    }

    /// Para Claude Code, que se configura con su propio comando.
    static var claudeCode: String {
        "claude mcp add --scope user \(ServerConfig.name) -- '\(Core.binary.path.replacingOccurrences(of: "'", with: #"'\''"#))' bridge"
    }

    /// La forma que entienden casi todas las demás apps con MCP.
    static var json: String { (try? ServerConfig.adding(Core.binary.path, to: "", .json)) ?? "" }

    private struct Unreadable: LocalizedError {
        let name: String
        var errorDescription: String? { "La configuración de \(name) no se puede leer o editar; no se ha tocado." }
    }

    private func edit(_ change: (String) throws -> String) throws {
        // Si el archivo es un enlace, se cambia donde está de verdad.
        let url = file.resolvingSymlinksInPath(), files = FileManager.default
        do {
            let exists = files.fileExists(atPath: url.path)
            let text = try change(exists ? String(contentsOf: url, encoding: .utf8) : "")
            // El archivo puede guardar claves de otros servidores: conserva sus permisos.
            let mode = (try? files.attributesOfItem(atPath: url.path)[.posixPermissions]) ?? 0o600
            try files.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
            try text.write(to: url, atomically: true, encoding: .utf8)
            try files.setAttributes([.posixPermissions: mode], ofItemAtPath: url.path)
        } catch is ServerConfig.Unreadable { throw Unreadable(name: rawValue) }
    }
}
