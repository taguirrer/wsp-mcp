import Foundation

/// Cómo se llama la app, y lo que hereda de cuando se llamaba de otra forma. El nombre está solo
/// en Info.plist; de los datos se ocupa el motor.
enum Identity {
    static let name = Bundle.main.object(forInfoDictionaryKey: "CFBundleName") as? String ?? "WSP-MCP"
    /// La de pruebas es otra app: no hereda ni toca la configuración de nadie.
    static let isTest = Bundle.main.bundleIdentifier?.hasSuffix(".test") == true

    /// La primera vez, trae los ajustes de la 0.7 y pone esta app en su lugar en los asistentes.
    @MainActor static func adoptFormer() {
        let own = UserDefaults.standard, done = "adoptedFormer"
        guard !isTest, !own.bool(forKey: done) else { return }
        if UserDefaults(suiteName: "local.whatsapp-mcp")?.bool(forKey: Core.phoneKey) == true { own.set(true, forKey: Core.phoneKey) }
        var ok = true
        for a in Assistant.allCases {
            do { try a.adoptFormer() } catch {
                ok = false
                Log.write("no se ha podido pasar la conexión con \(a.rawValue): \(error.localizedDescription)")
            }
        }
        if ok { own.set(true, forKey: done) }
    }
}
