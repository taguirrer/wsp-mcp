import AppKit

/// La app tiene que estar donde se vaya a quedar. Abierta desde el instalador, o desde Descargas
/// (macOS la ejecuta entonces en una copia oculta de solo lectura), funciona hasta que ese disco
/// desaparece: las IA conectadas y el arranque al iniciar sesión apuntarían a un sitio que ya no existe.
@MainActor
enum Installation {
    /// Si está en un disco de solo lectura, pide moverla a Aplicaciones y se cierra.
    static func quitUnlessInstalled() {
        let disk = try? Bundle.main.bundleURL.resourceValues(forKeys: [.volumeIsReadOnlyKey])
        guard disk?.volumeIsReadOnly == true else { return }
        Log.write("abierta desde un disco de solo lectura: se pide moverla a Aplicaciones")
        NSApplication.shared.setActivationPolicy(.regular)
        NSApp.activate(ignoringOtherApps: true)
        let alert = NSAlert()
        alert.messageText = "Mueve \(Identity.name) a Aplicaciones"
        alert.informativeText = "Arrástrala a la carpeta Aplicaciones y ábrela desde ahí."
        alert.addButton(withTitle: "Abrir Aplicaciones")
        alert.addButton(withTitle: "Salir")
        if alert.runModal() == .alertFirstButtonReturn {
            NSWorkspace.shared.open(URL(filePath: "/Applications", directoryHint: .isDirectory))
        }
        Log.flush()
        exit(0)
    }
}
