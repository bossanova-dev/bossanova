import DesignProbeKit
import Foundation
import Vision

/// A line of text found in a capture, in capture pixels.
struct TextLine {
  var text: String
  var box: PixelRect
  var confidence: Float
}

enum OCR {
  /// Recognises text inside `rect` of `image`. Accurate mode without language correction, so the
  /// recognised string is what was drawn, not a dictionary guess.
  static func lines(in image: Raster, rect: PixelRect) throws -> [TextLine] {
    let crop = image.crop(rect)
    guard crop.width > 8, crop.height > 8, let cg = crop.cgImage() else { return [] }
    let req = VNRecognizeTextRequest()
    req.recognitionLevel = .accurate
    req.usesLanguageCorrection = false
    try VNImageRequestHandler(cgImage: cg).perform([req])
    let w = Double(crop.width)
    let h = Double(crop.height)
    return (req.results ?? []).compactMap { obs in
      guard let top = obs.topCandidates(1).first else { return nil }
      let b = obs.boundingBox
      let box = PixelRect(
        x: rect.x + Int((b.minX * w).rounded(.down)),
        y: rect.y + Int(((1 - b.maxY) * h).rounded(.down)),
        width: Int((b.width * w).rounded(.up)),
        height: Int((b.height * h).rounded(.up)))
      return TextLine(text: top.string, box: box, confidence: top.confidence)
    }
  }

  /// The widest confidently recognised line: in a row, the title rather than a count or date.
  static func mainLine(in image: Raster, rect: PixelRect) throws -> TextLine? {
    try lines(in: image, rect: rect)
      .filter { $0.confidence >= 0.9 && $0.text.count >= 3 }
      .max { a, b in a.box.width != b.box.width ? a.box.width < b.box.width : a.box.x > b.box.x }
  }
}
