import AppKit

/// Lo que ha ido mal, en ~/Library/Logs, para poder mandarlo cuando algo falla. Con 1 MB pasa a
/// «.1» y empieza de nuevo. No guarda mensajes ni nombres de contactos, y los teléfonos se tapan.
enum Log {
    // La de pruebas es otra app y tiene el suyo.
    private static let url = FileManager.default.homeDirectoryForCurrentUser
        .appending(path: "Library/Logs/\(Identity.name)\(Identity.isTest ? " (pruebas)" : "").log")
    private static let maxBytes: UInt64 = 1 << 20
    private static let maxLine = 4000
    private static let queue = DispatchQueue(label: "log")
    // Solo se toca en la cola.
    nonisolated(unsafe) private static var handle = open()

    static func write(_ message: String) {
        let line = "\(Date().formatted(.iso8601)) \(redact(String(message.prefix(maxLine))))\n"
        queue.async {
            if let size = try? handle?.offset(), size >= maxBytes { rotate() }
            try? handle?.write(contentsOf: Data(line.utf8))
        }
    }

    /// Espera a que lo escrito llegue al archivo.
    static func flush() { queue.sync {} }

    @MainActor static func reveal() {
        flush()
        NSWorkspace.shared.activateFileViewerSelecting([url])
    }

    /// Tapa los teléfonos y los identificadores de chat, que los llevan dentro, y la carpeta del usuario.
    private static func redact(_ s: String) -> String {
        s.replacingOccurrences(of: NSHomeDirectory(), with: "~")
            .replacingOccurrences(of: #"\+\d[\d ().-]{5,}\d|(?<![0-9A-Za-z])\d{7,}"#, with: "[número]", options: .regularExpression)
    }

    private static func open() -> FileHandle? {
        if !FileManager.default.fileExists(atPath: url.path) {
            FileManager.default.createFile(atPath: url.path, contents: nil, attributes: [.posixPermissions: 0o600])
        }
        let h = try? FileHandle(forWritingTo: url)
        _ = try? h?.seekToEnd()
        return h
    }

    private static func rotate() {
        try? handle?.close()
        let old = url.appendingPathExtension("1")
        try? FileManager.default.removeItem(at: old)
        try? FileManager.default.moveItem(at: url, to: old)
        handle = open()
    }
}
