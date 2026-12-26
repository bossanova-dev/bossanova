import CoreGraphics
import CoreImage
import CoreImage.CIFilterBuiltins
import SwiftUI

struct QRMatrix: Equatable, Sendable {
  let width: Int
  let height: Int
  private let modules: [Bool]

  init?(text: String) {
    let filter = CIFilter.qrCodeGenerator()
    filter.message = Data(text.utf8)
    filter.correctionLevel = "M"
    guard let image = filter.outputImage else { return nil }
    let extent = image.extent.integral
    let width = Int(extent.width)
    let height = Int(extent.height)
    guard width > 0, height > 0 else { return nil }
    let context = CIContext(options: [.useSoftwareRenderer: true])
    guard let cgImage = context.createCGImage(image, from: extent) else { return nil }
    var pixels = [UInt8](repeating: 255, count: width * height)
    let drew = pixels.withUnsafeMutableBytes { buffer -> Bool in
      guard let baseAddress = buffer.baseAddress,
        let bitmap = CGContext(
          data: baseAddress,
          width: width,
          height: height,
          bitsPerComponent: 8,
          bytesPerRow: width,
          space: CGColorSpaceCreateDeviceGray(),
          bitmapInfo: CGImageAlphaInfo.none.rawValue
        )
      else { return false }
      bitmap.interpolationQuality = .none
      bitmap.draw(cgImage, in: CGRect(x: 0, y: 0, width: width, height: height))
      return true
    }
    guard drew else { return nil }
    let raw = pixels.map { $0 < 128 }
    // Trim any quiet-zone margin emitted by CIQRCodeGenerator so JoinQRCode draws a uniform border.
    var minRow = height
    var maxRow = -1
    var minCol = width
    var maxCol = -1
    for r in 0..<height {
      for c in 0..<width where raw[r * width + c] {
        minRow = min(minRow, r)
        maxRow = max(maxRow, r)
        minCol = min(minCol, c)
        maxCol = max(maxCol, c)
      }
    }
    guard minRow <= maxRow, minCol <= maxCol else { return nil }
    let trimmedW = maxCol - minCol + 1
    let trimmedH = maxRow - minRow + 1
    var trimmed = [Bool](repeating: false, count: trimmedW * trimmedH)
    for r in 0..<trimmedH {
      for c in 0..<trimmedW {
        trimmed[r * trimmedW + c] = raw[(r + minRow) * width + (c + minCol)]
      }
    }
    self.width = trimmedW
    self.height = trimmedH
    self.modules = trimmed
  }

  func isDark(row: Int, col: Int) -> Bool {
    guard row >= 0, row < height, col >= 0, col < width else { return false }
    return modules[row * width + col]
  }
}

/// Draws a scannable QR code in SwiftUI Canvas using only the web's fixed QR ink and paper tokens.
public struct JoinQRCode: View {
  let text: String
  var size: CGFloat = 168

  public init(text: String, size: CGFloat = 168) {
    self.text = text
    self.size = size
  }

  public var body: some View {
    let matrix = QRMatrix(text: text)
    let shape = RoundedRectangle(cornerRadius: Scale.rMd)
    Canvas { context, canvas in
      context.fill(Path(CGRect(origin: .zero, size: canvas)), with: .color(Token.qrPaper))
      guard let matrix else { return }
      let quiet = 3
      let totalWidth = CGFloat(matrix.width + quiet * 2)
      let totalHeight = CGFloat(matrix.height + quiet * 2)
      let module = min(canvas.width / totalWidth, canvas.height / totalHeight)
      let offsetX = (canvas.width - module * totalWidth) / 2
      let offsetY = (canvas.height - module * totalHeight) / 2
      var ink = Path()
      for row in 0..<matrix.height {
        for col in 0..<matrix.width where matrix.isDark(row: row, col: col) {
          ink.addRect(
            CGRect(
              x: offsetX + CGFloat(col + quiet) * module,
              y: offsetY + CGFloat(row + quiet) * module,
              width: module,
              height: module
            ))
        }
      }
      context.fill(ink, with: .color(Token.qrInk))
    }
    .frame(width: size, height: size)
    .clipShape(shape)
    .overlay(shape.strokeBorder(Token.ring, lineWidth: Scale.strokeHair))
    .accessibilityLabel("Device approval QR code")
  }
}
