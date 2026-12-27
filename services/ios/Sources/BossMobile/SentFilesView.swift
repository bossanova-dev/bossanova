import BossApp
import BossClient
import BossCore
import ImageIO
import QuickLook
import SwiftUI

/// The files under a message: pictures as thumbnails, any other file by its name. A tap opens the
/// ones this phone has in the system's viewer, which zooms and shares.
struct SentFilesView: View {
  let files: [ShownFile]
  @State private var opened: URL?
  @Environment(AppModel.self) private var model: AppModel?

  /// One picture has room to itself; more sit three to a row.
  static let alone = CGSize(width: 200, height: 240)
  static let tile: CGFloat = 88

  var body: some View {
    let pictures = files.filter { $0.url != nil && $0.size != nil }
    VStack(alignment: .trailing, spacing: Scale.sp6) {
      if pictures.count == 1, let one = pictures.first {
        button(one) { SentPicture(file: one, frame: Self.fit(one.size ?? Self.alone)) }
      } else {
        ForEach(Array(stride(from: 0, to: pictures.count, by: 3)), id: \.self) { at in
          HStack(spacing: Scale.sp6) {
            ForEach(pictures[at..<min(at + 3, pictures.count)]) { p in
              button(p) { SentPicture(file: p, frame: CGSize(width: Self.tile, height: Self.tile)) }
            }
          }
        }
      }
      ForEach(files.filter { $0.url == nil || $0.size == nil }) { f in
        if f.url == nil { FileCard(file: f) } else { button(f) { FileCard(file: f) } }
      }
    }
    .quickLookPreview($opened, in: files.compactMap(\.url))
    // A file shared to the app asks where it goes, over whatever was open.
    .onChange(of: model?.incomingFiles.isEmpty) { if model?.incomingFiles.isEmpty == false { opened = nil } }
  }

  func button(_ file: ShownFile, @ViewBuilder label: () -> some View) -> some View {
    Button { opened = file.url } label: { label() }
      .buttonStyle(.plain)
      .accessibilityLabel(file.isPicture ? "Picture, \(file.name)" : "File, \(file.name)")
      .accessibilityHint("Opens it")
  }

  /// The picture's own shape inside the room one has, but never too thin to tap.
  static func fit(_ size: CGSize) -> CGSize {
    let scale = min(alone.width / size.width, alone.height / size.height, 1)
    return CGSize(width: max(size.width * scale, Phone.target), height: max(size.height * scale, Phone.target))
  }
}

/// A sent picture, read small and off the main thread. Its room is set beforehand, so nothing moves
/// as it arrives.
private struct SentPicture: View {
  let file: ShownFile
  let frame: CGSize
  @State private var picture: UIImage?
  @Environment(\.displayScale) private var scale

  private static let cache: NSCache<NSString, UIImage> = {
    let cache = NSCache<NSString, UIImage>()
    cache.countLimit = 60
    return cache
  }()

  private var key: String { "\(file.id)-\(Int(frame.width))" }

  var body: some View {
    let shown = picture ?? Self.cache.object(forKey: key as NSString)
    ZStack {
      Token.chipFill
      if let shown { Image(uiImage: shown).resizable().aspectRatio(contentMode: .fill) }
    }
    .frame(width: frame.width, height: frame.height)
    .clipShape(.rect(cornerRadius: Scale.sp14, style: .continuous))
    .overlay(RoundedRectangle(cornerRadius: Scale.sp14, style: .continuous).strokeBorder(Palette.cardRing, lineWidth: Scale.strokeHair))
    .contentShape(Rectangle())
    .task(id: key) {
      guard shown == nil, let url = file.url, let size = file.size else { return }
      // The shorter side has to fill the frame, so the longer one is read as large as that takes.
      let fill = max(frame.width / size.width, frame.height / size.height)
      guard let read = await Self.read(url, side: max(size.width, size.height) * fill * scale) else { return }
      Self.cache.setObject(read, forKey: key as NSString)
      picture = read
    }
  }

  @concurrent private static func read(_ url: URL, side: CGFloat) async -> UIImage? {
    guard let source = CGImageSourceCreateWithURL(url as CFURL, nil) else { return nil }
    let options: [CFString: Any] = [
      kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true,
      kCGImageSourceShouldCacheImmediately: true, kCGImageSourceThumbnailMaxPixelSize: Int(side.rounded(.up)),
    ]
    return CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary).map { UIImage(cgImage: $0) }
  }
}

/// A file by its name and kind, with an icon for the kind.
struct FileCard: View {
  let name: String
  let fileExtension: String
  var detail: String?

  init(name: String, fileExtension: String, detail: String? = nil) {
    (self.name, self.fileExtension, self.detail) = (name, fileExtension, detail)
  }

  init(file: ShownFile) {
    self.init(
      name: file.name, fileExtension: file.isPicture && file.fileExtension.isEmpty ? "png" : file.fileExtension,
      detail: file.url == nil ? "Not on this iPhone" : nil)
  }

  /// The web's icons have none for kinds of file.
  var symbol: String {
    switch fileExtension.lowercased() {
    case "png", "jpg", "jpeg", "gif", "webp", "heic", "svg": "photo"
    case "csv", "tsv", "xls", "xlsx", "numbers": "tablecells"
    case "pdf", "doc", "docx", "pages", "rtf", "txt", "md": "doc.text"
    case "zip", "gz", "tar", "7z": "doc.zipper"
    case "mp4", "mov", "webm": "film"
    case "mp3", "m4a", "wav": "waveform"
    case "json", "yml", "yaml", "xml", "html", "css", "js", "ts", "tsx", "py", "go", "swift", "rb", "rs", "sh", "sql", "toml": "curlybraces"
    default: "doc"
    }
  }

  var body: some View {
    HStack(spacing: Scale.sp10) {
      Image(systemName: symbol).font(.system(size: 18)).foregroundStyle(Palette.secondary).frame(width: 24)
      VStack(alignment: .leading, spacing: 1) {
        Text(verbatim: name).font(Face.smallMedium).foregroundStyle(Palette.title).lineLimit(1).truncationMode(.middle)
        let line = detail ?? fileExtension.uppercased()
        if !line.isEmpty { Text(line).font(Face.mini).foregroundStyle(Palette.secondary).lineLimit(1) }
      }
    }
    .padding(.horizontal, Scale.sp12)
    .padding(.vertical, Scale.sp10)
    .frame(minHeight: Phone.target)
    .card(Scale.sp14)
    .contentShape(Rectangle())
    .accessibilityElement(children: .combine)
  }
}
