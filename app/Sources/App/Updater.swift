import AppKit
import Observation
import Sparkle

/// Actualiza la app descargada, con Sparkle: mira la lista que se publica con cada versión y baja
/// la nueva. La lista y la app tienen que venir firmadas con la clave cuya mitad pública pone
/// scripts/release.sh en Info.plist; las compiladas a mano no la llevan y no se actualizan.
/// Lo descargado se instala al pulsar «Reiniciar», al cerrar la app o cuando nadie la usa.
@MainActor @Observable
final class Updater: NSObject, SPUUpdaterDelegate {
    static let shared = Updater()
    static let isAvailable = Bundle.main.object(forInfoDictionaryKey: "SUFeedURL") != nil

    private(set) var readyVersion: String?
    @ObservationIgnored private var installNow: (() -> Void)?
    @ObservationIgnored private var updater: SPUUpdater?
    @ObservationIgnored private var timer: Timer?

    var isAutomatic: Bool {
        get { updater?.automaticallyChecksForUpdates ?? false }
        set {
            updater?.automaticallyChecksForUpdates = newValue
            updater?.automaticallyDownloadsUpdates = newValue
        }
    }

    func start() {
        guard Self.isAvailable else { return }
        let u = SPUUpdater(hostBundle: .main, applicationBundle: .main,
                           userDriver: SPUStandardUserDriver(hostBundle: .main, delegate: nil), delegate: self)
        updater = u
        do { try u.start() } catch { Log.write("las actualizaciones no arrancan: \(error.localizedDescription)") }
    }

    /// Lo pide el usuario: Sparkle enseña sus ventanas.
    func checkNow() {
        NSApp.activate()
        updater?.checkForUpdates()
    }

    func install() {
        guard let installNow else { return }
        Log.write("se instala la \(readyVersion ?? "?")")
        installNow()
    }

    // MARK: Lo que dice Sparkle, siempre en el hilo principal

    nonisolated func updater(_ updater: SPUUpdater, willInstallUpdateOnQuit item: SUAppcastItem,
                             immediateInstallationBlock install: @escaping () -> Void) -> Bool {
        let version = item.displayVersionString
        nonisolated(unsafe) let install = install
        MainActor.assumeIsolated {
            readyVersion = version
            installNow = install
            timer?.invalidate()
            timer = Timer.scheduledTimer(withTimeInterval: 60, repeats: true) { _ in
                MainActor.assumeIsolated { if Core.shared.isIdle { Updater.shared.install() } }
            }
        }
        return true
    }

    nonisolated func updater(_ updater: SPUUpdater, willInstallUpdate item: SUAppcastItem) {
        MainActor.assumeIsolated { Core.shared.markUpdating() }
    }

    nonisolated func updater(_ updater: SPUUpdater, didAbortWithError error: Error) {
        let e = error as NSError
        guard ![Int(SUError.noUpdateError.rawValue), Int(SUError.installationCanceledError.rawValue)].contains(e.code) else { return }
        Log.write("actualización: \(e.localizedDescription)")
    }
}
