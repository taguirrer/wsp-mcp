import Foundation
import ServiceManagement

/// Los ajustes que guarda la app y no el motor. Los cambian el menú y, a través del motor, los
/// asistentes: es el motor quien pregunta antes al usuario si hace falta.
@MainActor
enum Settings {
    static var opensAtLogin: Bool { SMAppService.mainApp.status == .enabled }

    static func setOpensAtLogin(_ on: Bool) throws {
        if on { try SMAppService.mainApp.register() } else { try SMAppService.mainApp.unregister() }
    }

    /// Recién instalada, se abre al iniciar sesión; se quita en el menú. Las actualizaciones automáticas
    /// vienen activadas en Info.plist (build.sh). A quien ya la usaba no se le cambia nada: se sabe porque
    /// hay carpeta de datos, la de ahora o la de la 0.7 (main.go), que el motor crea al arrancar.
    static func applyDefaults() {
        guard !CommandLine.arguments.contains("-data") else { return } // en las pruebas
        let support = URL.applicationSupportDirectory
        guard !["chats-mcp", "Local WhatsApp MCP"].contains(where: { FileManager.default.fileExists(atPath: support.appending(path: $0).path) }) else { return }
        do {
            try setOpensAtLogin(true)
            Log.write("primera vez: se abrirá al iniciar sesión")
        } catch { Log.write("no se ha podido abrir al iniciar sesión: \(error.localizedDescription)") }
    }

    /// Contesta a lo que pide el motor: consultar, cambiar un ajuste o buscar actualizaciones.
    static func handle(_ o: [String: Any]) async -> [String: Any] {
        do {
            var state = ""
            switch o["do"] as? String {
            case "info": break
            case "set": try set(o["key"] as? String ?? "", o["on"] as? Bool ?? false)
            case "check": state = try await Updater.shared.check(install: o["install"] as? Bool ?? false).rawValue
            default: throw Failure("petición desconocida")
            }
            return ["ok": true, "app": info(state)]
        } catch {
            return ["ok": false, "error": error.localizedDescription]
        }
    }

    private static func set(_ key: String, _ on: Bool) throws {
        switch key {
        case "open_at_login": try setOpensAtLogin(on)
        case "auto_update":
            guard Updater.isAvailable else { throw Failure("esta copia no se actualiza sola") }
            Updater.shared.isAutomatic = on
        case "approve_from_phone": UserDefaults.standard.set(on, forKey: Core.phoneKey)
        default: throw Failure("ajuste desconocido")
        }
    }

    private static func info(_ state: String) -> [String: Any] {
        let i = Bundle.main.infoDictionary, u = Updater.shared
        return ["version": i?["CFBundleShortVersionString"] as? String ?? "?", "build": i?["CFBundleVersion"] as? String ?? "?",
                "updates": Updater.isAvailable, "auto_update": u.isAutomatic, "open_at_login": opensAtLogin,
                "approve_from_phone": UserDefaults.standard.bool(forKey: Core.phoneKey),
                "state": state, "new": u.readyVersion ?? (state.isEmpty ? "" : u.foundVersion ?? "")]
    }

    struct Failure: LocalizedError {
        let errorDescription: String?
        init(_ s: String) { errorDescription = s }
    }
}
