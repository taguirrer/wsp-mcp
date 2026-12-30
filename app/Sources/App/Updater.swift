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
    @ObservationIgnored private var started = false
    @ObservationIgnored private var timer: Timer?
    /// La última que se ha encontrado al buscar para un asistente.
    @ObservationIgnored private(set) var foundVersion: String?
    @ObservationIgnored private var asking: [CheckedContinuation<Void, Error>] = []
    /// Un asistente ha pedido instalarla en cuanto se pueda.
    @ObservationIgnored private var wanted = false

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
        do { try u.start(); started = true } catch { Log.write("las actualizaciones no arrancan: \(error.localizedDescription)") }
    }

    /// Lo pide el usuario: Sparkle enseña sus ventanas.
    func checkNow() {
        NSApp.activate()
        updater?.checkForUpdates()
    }

    /// Lo que contesta el motor a un asistente; los textos están allí, en settings.go.
    enum Answer: String { case unavailable, current, busy, available, ready, restarting, downloading, later, window }

    /// Lo pide un asistente: se busca sin abrir ventanas y, si se pide, se instala.
    func check(install: Bool) async throws -> Answer {
        guard Self.isAvailable, let updater else { return .unavailable }
        guard started else { throw Settings.Failure("las actualizaciones no han arrancado") }
        if readyVersion == nil {
            if asking.isEmpty && updater.sessionInProgress { // ya se está descargando
                wanted = wanted || install && isAutomatic
                return .busy
            }
            foundVersion = nil
            try await withCheckedThrowingContinuation { c in
                asking.append(c)
                if asking.count == 1 { updater.checkForUpdateInformation() }
            }
        }
        if readyVersion != nil {
            guard install else { return .ready }
            wanted = true
            guard Core.shared.pending == 0 else { return .later }
            installSoon()
            return .restarting
        }
        guard foundVersion != nil else { return .current }
        guard install else { return .available }
        // Sparkle avisa de que ha terminado de buscar un poco antes de cerrar la búsqueda, y mientras
        // tanto no hace caso a otra: la descarga no empezaría.
        for _ in 0..<100 where updater.sessionInProgress { try await Task.sleep(for: .milliseconds(50)) }
        guard !updater.sessionInProgress else {
            wanted = isAutomatic
            return .busy
        }
        guard isAutomatic else {
            checkNow()
            return .window
        }
        wanted = true
        updater.checkForUpdatesInBackground()
        guard updater.sessionInProgress else {
            wanted = false
            throw Settings.Failure("la descarga no ha empezado")
        }
        return .downloading
    }

    /// Un momento después, para que al asistente le llegue la respuesta.
    private func installSoon() {
        DispatchQueue.main.asyncAfter(deadline: .now() + 1) { MainActor.assumeIsolated { Updater.shared.installIfFree() } }
    }

    private func installIfFree() {
        if Core.shared.isIdle || wanted && Core.shared.pending == 0 { install() }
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
                MainActor.assumeIsolated { Updater.shared.installIfFree() }
            }
            if wanted { installSoon() }
        }
        return true
    }

    nonisolated func updater(_ updater: SPUUpdater, willInstallUpdate item: SUAppcastItem) {
        MainActor.assumeIsolated { Core.shared.markUpdating() }
    }

    nonisolated func updater(_ updater: SPUUpdater, didFindValidUpdate item: SUAppcastItem) {
        let version = item.displayVersionString
        MainActor.assumeIsolated { foundVersion = version }
    }

    /// Termina una búsqueda, la haya pedido quien la haya pedido.
    nonisolated func updater(_ updater: SPUUpdater, didFinishUpdateCycleFor check: SPUUpdateCheck, error: Error?) {
        let e = error as NSError?
        let failure = e.flatMap { $0.code == Int(SUError.noUpdateError.rawValue) ? nil : $0.localizedDescription }
        let probe = check == .updateInformation
        DispatchQueue.main.async {
            MainActor.assumeIsolated {
                guard probe else {
                    if self.readyVersion == nil { self.wanted = false } // no ha llegado a descargarse
                    return
                }
                let waiting = self.asking
                self.asking = []
                for c in waiting { if let failure { c.resume(throwing: Settings.Failure(failure)) } else { c.resume() } }
            }
        }
    }

    nonisolated func updater(_ updater: SPUUpdater, didAbortWithError error: Error) {
        let e = error as NSError
        guard ![Int(SUError.noUpdateError.rawValue), Int(SUError.installationCanceledError.rawValue)].contains(e.code) else { return }
        Log.write("actualización: \(e.localizedDescription)")
    }
}
