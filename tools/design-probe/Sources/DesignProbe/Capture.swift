import CoreMedia
import CoreVideo
import DesignProbeKit
@preconcurrency import ScreenCaptureKit

/// Window captures through ScreenCaptureKit, in sRGB, without the window shadow or cursor.
enum Capture {
  static func window(pid: pid_t) async throws -> SCWindow {
    let content = try await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: true)
    let candidates = content.windows.filter {
      $0.owningApplication?.processID == pid && $0.windowLayer == 0 && $0.frame.width > 200
    }
    guard let w = candidates.max(by: { $0.frame.width * $0.frame.height < $1.frame.width * $1.frame.height })
    else {
      throw ProbeError.message(
        "no capturable window for pid \(pid); Screen Recording may be denied or the screen locked")
    }
    return w
  }

  static func configuration(_ w: SCWindow, scale: Double) -> SCStreamConfiguration {
    let c = SCStreamConfiguration()
    c.width = Int((w.frame.width * scale).rounded())
    c.height = Int((w.frame.height * scale).rounded())
    c.showsCursor = false
    c.colorSpaceName = CGColorSpace.sRGB
    c.ignoreShadowsSingleWindow = true
    c.captureResolution = .best
    c.pixelFormat = kCVPixelFormatType_32BGRA
    return c
  }

  static func still(pid: pid_t) async throws -> (Raster, Double) {
    let w = try await window(pid: pid)
    let filter = SCContentFilter(desktopIndependentWindow: w)
    let scale = Double(filter.pointPixelScale)
    let img = try await SCScreenshotManager.captureImage(
      contentFilter: filter, configuration: configuration(w, scale: scale))
    guard let r = Raster(cgImage: img) else { throw ProbeError.message("could not read the capture") }
    return (r, scale)
  }
}

/// Records a window at up to 120 frames a second. ScreenCaptureKit only delivers a frame when the
/// window's content changes, so each frame's timestamp marks a real change.
final class Recorder: NSObject, SCStreamOutput, @unchecked Sendable {
  struct Frame {
    var time: Double
    var luma: LumaFrame
    var thumb: Raster
  }

  private let queue = DispatchQueue(label: "design-probe.recorder")
  private var stream: SCStream?
  private var frames: [Frame] = []
  private let factor: Int

  /// `factor` downsamples frames before storing them: 4 at 2x keeps one sample per 2pt.
  init(factor: Int = 4) {
    self.factor = factor
  }

  func start(pid: pid_t) async throws {
    let w = try await Capture.window(pid: pid)
    let filter = SCContentFilter(desktopIndependentWindow: w)
    let c = Capture.configuration(w, scale: Double(filter.pointPixelScale))
    c.minimumFrameInterval = CMTime(value: 1, timescale: 120)
    c.queueDepth = 8
    let s = SCStream(filter: filter, configuration: c, delegate: nil)
    try s.addStreamOutput(self, type: .screen, sampleHandlerQueue: queue)
    try await s.startCapture()
    stream = s
  }

  func stop() async throws -> [Frame] {
    try await stream?.stopCapture()
    stream = nil
    return queue.sync { frames }
  }

  /// Seconds on the clock that frame timestamps use.
  static func now() -> Double { CMClockGetTime(CMClockGetHostTimeClock()).seconds }

  func stream(_ stream: SCStream, didOutputSampleBuffer sb: CMSampleBuffer, of type: SCStreamOutputType) {
    guard type == .screen,
      let infos = CMSampleBufferGetSampleAttachmentsArray(sb, createIfNecessary: false) as? [[SCStreamFrameInfo: Any]],
      let raw = infos.first?[.status] as? Int, SCFrameStatus(rawValue: raw) == .complete,
      let pb = CMSampleBufferGetImageBuffer(sb)
    else { return }
    let t = CMSampleBufferGetPresentationTimeStamp(sb).seconds
    CVPixelBufferLockBaseAddress(pb, .readOnly)
    defer { CVPixelBufferUnlockBaseAddress(pb, .readOnly) }
    let w = CVPixelBufferGetWidth(pb) / factor
    let h = CVPixelBufferGetHeight(pb) / factor
    let stride = CVPixelBufferGetBytesPerRow(pb)
    guard let base = CVPixelBufferGetBaseAddress(pb)?.assumingMemoryBound(to: UInt8.self) else { return }
    var luma = [Float](repeating: 0, count: w * h)
    var rgba = [UInt8](repeating: 255, count: w * h * 4)
    let n = Float(factor * factor)
    for ty in 0..<h {
      for tx in 0..<w {
        var r: Float = 0
        var g: Float = 0
        var b: Float = 0
        for dy in 0..<factor {
          let row = base + (ty * factor + dy) * stride
          for dx in 0..<factor {
            let p = row + (tx * factor + dx) * 4
            b += Float(p[0])
            g += Float(p[1])
            r += Float(p[2])
          }
        }
        r /= n
        g /= n
        b /= n
        let i = ty * w + tx
        luma[i] = 0.2126 * r + 0.7152 * g + 0.0722 * b
        rgba[i * 4] = UInt8(r)
        rgba[i * 4 + 1] = UInt8(g)
        rgba[i * 4 + 2] = UInt8(b)
      }
    }
    frames.append(
      Frame(
        time: t, luma: LumaFrame(width: w, height: h, values: luma),
        thumb: Raster(width: w, height: h, pixels: rgba)))
  }
}
