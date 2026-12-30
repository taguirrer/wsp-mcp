import AppKit
import SwiftUI

@main
enum Main {
    @MainActor static let delegate = AppDelegate()

    @MainActor static func main() {
        let app = NSApplication.shared
        Installation.quitUnlessInstalled()
        let info = Bundle.main.infoDictionary
        Log.write("se abre la \(info?["CFBundleShortVersionString"] ?? "?") (\(info?["CFBundleVersion"] ?? "?")), macOS \(ProcessInfo.processInfo.operatingSystemVersionString)")
        Settings.applyDefaults()
        Identity.adoptFormer()
        app.delegate = delegate
        app.run()
    }
}

/// Vive en la barra de menús. Un clic en el icono abre el panel; con el botón derecho, el menú.
@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate, NSMenuDelegate {
    private var item: NSStatusItem!
    private let popover = NSPopover()
    private var window: NSWindow?
    private let menu = NSMenu()

    func applicationDidFinishLaunching(_ n: Notification) {
        NSApp.mainMenu = Self.editMenu()
        item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        item.button?.target = self
        item.button?.action = #selector(clicked)
        item.button?.sendAction(on: [.leftMouseUp, .rightMouseUp])
        menu.delegate = self

        popover.behavior = .transient
        popover.contentViewController = Self.panel()

        // Sin cuentas no hay nada que enseñar en el icono: se abre la guía.
        Core.shared.onReady = { [weak self] in
            let isNew = Core.shared.accounts.isEmpty
            if isNew { self?.showWindow() }
            News.showUnseen(isNew: isNew)
        }
        Core.shared.start()
        Updater.shared.start()
        refreshIcon()
        #if DEBUG
        SelfTest.start(self)
        #endif
    }

    func applicationWillTerminate(_ n: Notification) { Core.shared.quit() }

    // Abrirla otra vez desde el Finder: el icono puede estar tapado por la muesca.
    // También la abre así el puente cuando una IA la necesita y el motor está parado.
    func applicationShouldHandleReopen(_ s: NSApplication, hasVisibleWindows: Bool) -> Bool {
        Core.shared.retry()
        showWindow()
        return false
    }

    private func refreshIcon() {
        withObservationTracking {
            let core = Core.shared
            item.button?.image = StatusIcon.image(core.icon)
            let trouble = core.problem ?? core.accounts.compactMap { a in a.trouble.map { "\(a.name): \($0)" } }.first
            item.button?.toolTip = trouble.map { "\(Identity.name) · \($0)" } ?? Identity.name
        } onChange: {
            DispatchQueue.main.async { MainActor.assumeIsolated { Main.delegate.refreshIcon() } }
        }
    }

    @objc private func clicked() {
        let e = NSApp.currentEvent
        if e?.type == .rightMouseUp || e?.modifierFlags.contains(.control) == true {
            item.menu = menu
            item.button?.performClick(nil)
            item.menu = nil
        } else {
            togglePanel()
        }
    }

    func togglePanel() {
        if popover.isShown { return popover.performClose(nil) }
        guard let button = item.button else { return }
        window?.close()
        popover.show(relativeTo: button.bounds, of: button, preferredEdge: .minY)
        popover.contentViewController?.view.window?.makeKey()
    }

    /// El mismo panel en una ventana, para el primer arranque y para cuando no se ve el icono.
    func showWindow() {
        popover.performClose(nil)
        if window == nil {
            let host = Self.panel()
            let w = NSWindow(contentViewController: host)
            w.title = Identity.name
            w.styleMask = [.titled, .closable, .fullSizeContentView]
            w.titlebarAppearsTransparent = true
            w.titleVisibility = .hidden
            w.isReleasedWhenClosed = false
            w.center()
            window = w
        }
        NSApp.activate()
        window?.makeKeyAndOrderFront(nil)
    }

    private static func panel() -> NSViewController {
        let host = NSHostingController(rootView: Panel())
        host.sizingOptions = .preferredContentSize
        return host
    }

    func menuNeedsUpdate(_ menu: NSMenu) {
        menu.removeAllItems()
        let login = menu.addItem(withTitle: "Abrir al iniciar sesión", action: #selector(toggleLogin), keyEquivalent: "")
        login.target = self
        login.state = Settings.opensAtLogin ? .on : .off
        if Updater.isAvailable {
            let auto = menu.addItem(withTitle: "Actualizar automáticamente", action: #selector(toggleUpdates), keyEquivalent: "")
            auto.target = self
            auto.state = Updater.shared.isAutomatic ? .on : .off
            menu.addItem(withTitle: "Buscar actualizaciones…", action: #selector(checkUpdates), keyEquivalent: "").target = self
        }
        menu.addItem(withTitle: "Novedades…", action: #selector(showNews), keyEquivalent: "").target = self
        menu.addItem(withTitle: "Mostrar el registro de errores", action: #selector(showLog), keyEquivalent: "").target = self
        menu.addItem(.separator())
        menu.addItem(withTitle: "Salir", action: #selector(NSApplication.terminate), keyEquivalent: "q")
    }

    @objc private func toggleUpdates() { Updater.shared.isAutomatic.toggle() }
    @objc private func checkUpdates() { Updater.shared.checkNow() }
    @objc private func showNews() { News.showLatest() }
    @objc private func showLog() { Log.reveal() }

    @objc private func toggleLogin() {
        do { try Settings.setOpensAtLogin(!Settings.opensAtLogin) } catch { Core.shared.problem = error.localizedDescription }
    }

    /// No se ve, pero sin él no funcionan ⌘C, ⌘V ni ⌘Z al retocar un mensaje.
    private static func editMenu() -> NSMenu {
        let edit = NSMenu(title: "Edición")
        edit.addItem(withTitle: "Deshacer", action: Selector(("undo:")), keyEquivalent: "z")
        edit.addItem(withTitle: "Rehacer", action: Selector(("redo:")), keyEquivalent: "Z")
        edit.addItem(withTitle: "Cortar", action: #selector(NSText.cut), keyEquivalent: "x")
        edit.addItem(withTitle: "Copiar", action: #selector(NSText.copy(_:)), keyEquivalent: "c")
        edit.addItem(withTitle: "Pegar", action: #selector(NSText.paste), keyEquivalent: "v")
        edit.addItem(withTitle: "Seleccionar todo", action: #selector(NSText.selectAll), keyEquivalent: "a")
        edit.addItem(withTitle: "Cerrar", action: #selector(NSWindow.performClose), keyEquivalent: "w")
        let main = NSMenu(), app = main.addItem(withTitle: "", action: nil, keyEquivalent: ""), item = main.addItem(withTitle: "", action: nil, keyEquivalent: "")
        app.submenu = NSMenu()
        app.submenu?.addItem(withTitle: "Salir", action: #selector(NSApplication.terminate), keyEquivalent: "q")
        item.submenu = edit
        return main
    }
}
