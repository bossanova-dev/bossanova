import AppKit
import BossClient
import BossCore
import ImageIO
import QuickLook
import SwiftUI

/// The files under a message: pictures as thumbnails, any other file by its name and size. A click,
/// or Space on the one that has the keyboard, opens those this Mac has in Quick Look.
struct SentFilesView: View {
  let files: [ShownFile]
  @State private var opened: URL?

  /// One picture has room to itself; more sit three to a row.
  static let alone = CGSize(width: 260, height: 220)
  static let tile: CGFloat = 104

  var body: some View {
    let pictures = files.filter { $0.url != nil && $0.size != nil }
    VStack(alignment: .trailing, spacing: Scale.sp6) {
      if pictures.count == 1, let one = pictures.first {
        opens(one) { SentPicture(file: one, frame: Self.fit(one.size ?? Self.alone)) }
      } else {
        ForEach(Array(stride(from: 0, to: pictures.count, by: 3)), id: \.self) { at in
          HStack(spacing: Scale.sp6) {
            ForEach(pictures[at..<min(at + 3, pictures.count)]) { p in
              opens(p) { SentPicture(file: p, frame: CGSize(width: Self.tile, height: Self.tile)) }
            }
          }
        }
      }
      ForEach(files.filter { $0.url == nil || $0.size == nil }) { f in
        if f.url == nil { FileCard(file: f) } else { opens(f) { FileCard(file: f) } }
      }
    }
    .quickLookPreview($opened, in: files.compactMap(\.url))
  }

  func opens(_ file: ShownFile, @ViewBuilder label: () -> some View) -> some View {
    SentFileButton(name: file.isPicture ? "Picture, \(file.name)" : "File, \(file.name)", open: { opened = file.url }, label: label)
      .help(file.name)
  }

  /// The picture's own shape inside the room one has, but never too thin to click.
  static func fit(_ size: CGSize) -> CGSize {
    let scale = min(alone.width / size.width, alone.height / size.height, 1)
    return CGSize(width: max(size.width * scale, Scale.hCtlLg), height: max(size.height * scale, Scale.hCtlLg))
  }
}

/// Takes the keyboard when clicked, so that Space opens it again once the preview has closed.
private struct SentFileButton<Label: View>: View {
  let name: String
  let open: () -> Void
  @ViewBuilder let label: Label
  @FocusState private var isFocused: Bool

  var body: some View {
    label
      .overlay {
        if isFocused { RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Palette.focusRing, lineWidth: Scale.strokeThick) }
      }
      .contentShape(Rectangle())
      .focusable()
      .focused($isFocused)
      .focusEffectDisabled()
      .onKeyPress(.space) {
        open()
        return .handled
      }
      .pressable {
        isFocused = true
        open()
      }
      .linkCursor()
      .accessibilityElement(children: .ignore)
      .accessibilityLabel(name)
      .accessibilityAddTraits(.isButton)
      .accessibilityAction(.default, open)
  }
}

/// A sent picture, read small and off the main thread. Its room is set beforehand, so nothing moves
/// as it arrives.
private struct SentPicture: View {
  let file: ShownFile
  let frame: CGSize
  @State private var picture: CGImage?
  @Environment(\.displayScale) private var scale

  private static let cache: NSCache<NSString, CGImage> = {
    let cache = NSCache<NSString, CGImage>()
    cache.countLimit = 60
    return cache
  }()

  private var key: String { "\(file.id)-\(Int(frame.width))" }

  var body: some View {
    let shown = picture ?? Self.cache.object(forKey: key as NSString)
    ZStack {
      Token.chipFill
      if let shown { Image(decorative: shown, scale: scale).resizable().aspectRatio(contentMode: .fill) }
    }
    .frame(width: frame.width, height: frame.height)
    .clipShape(.rect(cornerRadius: Scale.rControl))
    .overlay(RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Palette.cardRing, lineWidth: Scale.strokeHair))
    .task(id: key) {
      guard shown == nil, let url = file.url, let size = file.size else { return }
      // The shorter side has to fill the frame, so the longer one is read as large as that takes.
      let fill = max(frame.width / size.width, frame.height / size.height)
      guard let read = await Self.read(url, side: max(size.width, size.height) * fill * scale) else { return }
      Self.cache.setObject(read, forKey: key as NSString)
      picture = read
    }
  }

  @concurrent private static func read(_ url: URL, side: CGFloat) async -> CGImage? {
    guard let source = CGImageSourceCreateWithURL(url as CFURL, nil) else { return nil }
    let options: [CFString: Any] = [
      kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true,
      kCGImageSourceShouldCacheImmediately: true, kCGImageSourceThumbnailMaxPixelSize: Int(side.rounded(.up)),
    ]
    return CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary)
  }
}

/// A file by its name and size, with an icon for its kind.
struct FileCard: View {
  let file: ShownFile

  /// The web's icons have none for kinds of file.
  var symbol: String {
    switch file.fileExtension.lowercased() {
    case "png", "jpg", "jpeg", "gif", "webp", "heic", "svg": "photo"
    case "csv", "tsv", "xls", "xlsx", "numbers": "tablecells"
    case "pdf", "doc", "docx", "pages", "rtf", "txt", "md": "doc.text"
    case "zip", "gz", "tar", "7z": "doc.zipper"
    case "mp4", "mov", "webm": "film"
    case "mp3", "m4a", "wav": "waveform"
    case "json", "yml", "yaml", "xml", "html", "css", "js", "ts", "tsx", "py", "go", "swift", "rb", "rs", "sh", "sql", "toml": "curlybraces"
    default: file.isPicture ? "photo" : "doc"
    }
  }

  var detail: String {
    if file.url == nil { return "Not on this Mac" }
    return file.bytes.map { ByteCountFormatter.string(fromByteCount: Int64($0), countStyle: .file) } ?? file.fileExtension.uppercased()
  }

  var body: some View {
    HStack(spacing: Scale.sp10) {
      Image(systemName: symbol).font(.system(size: Scale.fs18)).foregroundStyle(Palette.secondary).frame(width: Scale.sp24)
      VStack(alignment: .leading, spacing: 1) {
        Text(verbatim: file.name).font(.system(size: Scale.fsSmall, weight: .medium)).foregroundStyle(Palette.title)
          .lineLimit(1).truncationMode(.middle)
        if !detail.isEmpty { Text(detail).font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary) }
      }
    }
    .padding(.horizontal, Scale.sp12)
    .padding(.vertical, Scale.sp8)
    .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(Palette.card))
    .overlay(RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(Palette.cardRing, lineWidth: Scale.strokeHair))
    .accessibilityElement(children: .combine)
  }
}
