// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "ChatsMCP",
    platforms: [.macOS("14.2")],
    targets: [
        // Actualiza la app descargada: ver Updater.swift.
        .binaryTarget(
            name: "Sparkle",
            url: "https://github.com/sparkle-project/Sparkle/releases/download/2.11.2/Sparkle-for-Swift-Package-Manager.zip",
            checksum: "0510ce38ba0f7404ea1898c90eb6126990f995fca74e6d0e6145651e5896fa68"),
        .executableTarget(name: "ChatsMCP", dependencies: ["Sparkle"], path: "Sources/App",
                          linkerSettings: [.unsafeFlags(["-Xlinker", "-rpath", "-Xlinker", "@executable_path/../Frameworks"])]),
    ],
    swiftLanguageModes: [.v5]
)
