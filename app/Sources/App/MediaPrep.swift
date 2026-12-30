import AVFoundation
import ImageIO
import UniformTypeIdentifiers

/// Prepara fotos y vídeos: orientación correcta, formato compatible y sin
/// ubicación, modelo de cámara ni otros metadatos.
enum MediaPrep {
    struct Info { var width = 0, height = 0, seconds = 0 }
    struct Failure: LocalizedError { let errorDescription: String? }

    static func image(_ src: URL, to dst: URL, thumb: URL) throws -> Info {
        guard let s = CGImageSourceCreateWithURL(src as CFURL, nil), let big = scaled(s, 2560), let small = scaled(s, 100) else {
            throw Failure(errorDescription: "la imagen no se puede leer")
        }
        try jpeg(big, to: dst, quality: 0.85)
        try jpeg(small, to: thumb, quality: 0.6)
        return Info(width: big.width, height: big.height)
    }

    private static func scaled(_ s: CGImageSource, _ side: Int) -> CGImage? {
        CGImageSourceCreateThumbnailAtIndex(s, 0, [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: side,
        ] as CFDictionary)
    }

    /// Redibuja sobre blanco en sRGB: así solo pasan los píxeles.
    private static func jpeg(_ i: CGImage, to url: URL, quality: Double) throws {
        let r = CGRect(x: 0, y: 0, width: i.width, height: i.height)
        guard let c = CGContext(data: nil, width: i.width, height: i.height, bitsPerComponent: 8, bytesPerRow: 0,
                                space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue) else {
            throw Failure(errorDescription: "no hay memoria para la imagen")
        }
        c.setFillColor(CGColor(red: 1, green: 1, blue: 1, alpha: 1))
        c.fill(r)
        c.draw(i, in: r)
        guard let out = c.makeImage(), let d = CGImageDestinationCreateWithURL(url as CFURL, UTType.jpeg.identifier as CFString, 1, nil) else {
            throw Failure(errorDescription: "no se pudo crear la imagen")
        }
        CGImageDestinationAddImage(d, out, [kCGImageDestinationLossyCompressionQuality: quality] as CFDictionary)
        guard CGImageDestinationFinalize(d) else { throw Failure(errorDescription: "no se pudo guardar la imagen") }
    }

    static func video(_ src: URL, to dst: URL, thumb: URL) async throws -> Info {
        let asset = AVURLAsset(url: src)
        guard let track = try await asset.loadTracks(withMediaType: .video).first else {
            throw Failure(errorDescription: "el vídeo no se puede leer")
        }
        // H.264 se copia tal cual; lo demás (HEVC del iPhone) se convierte para que se vea en cualquier móvil.
        let h264 = try await track.load(.formatDescriptions).allSatisfy { CMFormatDescriptionGetMediaSubType($0) == kCMVideoCodecType_H264 }
        guard let e = AVAssetExportSession(asset: asset, presetName: h264 ? AVAssetExportPresetPassthrough : AVAssetExportPreset1280x720) else {
            throw Failure(errorDescription: "el vídeo no se puede convertir")
        }
        e.metadata = []
        e.metadataItemFilter = .forSharing()
        e.shouldOptimizeForNetworkUse = true
        try await e.export(to: dst, as: .mp4)

        let g = AVAssetImageGenerator(asset: AVURLAsset(url: dst))
        g.appliesPreferredTrackTransform = true
        let frame = try await g.image(at: .zero).image
        g.maximumSize = CGSize(width: 100, height: 100)
        try jpeg(try await g.image(at: .zero).image, to: thumb, quality: 0.6)
        return Info(width: frame.width, height: frame.height, seconds: Int(try await asset.load(.duration).seconds.rounded()))
    }
}
