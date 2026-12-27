import BossApp
import BossClient
import BossCore
import ImageIO
import QuickLook
import SwiftUI

/// Brings what another device sent from the chat's computer.
struct FileBringer: Equatable {
  let model: AppModel
  let sessionID: String
  let chatID: String

  static func == (a: Self, b: Self) -> Bool { a.model === b.model && a.sessionID == b.sessionID && a.chatID == b.chatID }

  @MainActor func callAsFunction(_ file: ShownFile, isAsked: Bool) {
    model.sentFiles.bring(file, in: chatID, sessionID: sessionID, from: model.router.current, isAsked: isAsked)
  }
}

extension EnvironmentValues {
  @Entry var bringFile: FileBringer?
}

/// The files under a message: pictures as thumbnails, any other file by its name. A tap opens a
/// picture full screen, and any other file in the system's viewer. A picture from another device
/// comes by itself, and any other file when it is tapped.
struct SentFilesView: View {
  let files: [ShownFile]
  @State private var opened: URL?
  @State private var picture: PictureViewer.Picture?
  /// The file tapped before it was here, which opens once it is.
  @State private var wanted: String?
  @Namespace private var thumbnails
  @Environment(AppModel.self) private var model: AppModel?
  @Environment(\.bringFile) private var bring

  /// One picture has room to itself; more sit three to a row.
  static let alone = CGSize(width: 200, height: 240)
  /// The room of a picture from another device, whose shape is not known until it is here.
  static let brought = CGSize(width: 200, height: 200)
  static let tile: CGFloat = 88

  var body: some View {
    let pictures = files.filter(Self.isTile)
    VStack(alignment: .trailing, spacing: Scale.sp6) {
      if pictures.count == 1, let one = pictures.first {
        button(one) { tile(one, Self.frame(one)) }
      } else {
        ForEach(Array(stride(from: 0, to: pictures.count, by: 3)), id: \.self) { at in
          HStack(spacing: Scale.sp6) {
            ForEach(pictures[at..<min(at + 3, pictures.count)]) { p in
              button(p) { tile(p, CGSize(width: Self.tile, height: Self.tile)) }
            }
          }
        }
      }
      ForEach(files.filter { !Self.isTile($0) }) { f in
        if Self.canTap(f) { button(f) { FileCard(file: f) } } else { FileCard(file: f) }
      }
    }
    .onChange(of: files) {
      guard let file = files.first(where: { $0.id == wanted }) else { return }
      if let url = file.url { (opened, wanted) = (url, nil) } else if file.arrival != .coming { wanted = nil }
    }
    .quickLookPreview($opened, in: files.filter { $0.size == nil }.compactMap(\.url))
    .fullScreenCover(item: $picture) { p in
      PictureViewer(pictures: files.compactMap(Self.picture), shown: p.id)
        .navigationTransition(.zoom(sourceID: p.id, in: thumbnails))
    }
    // A file shared to the app asks where it goes, over whatever was open.
    .onChange(of: model?.incomingFiles.isEmpty) { if model?.incomingFiles.isEmpty == false { (opened, picture) = (nil, nil) } }
  }

  func button(_ file: ShownFile, @ViewBuilder label: () -> some View) -> some View {
    Button {
      picture = Self.picture(file)
      guard picture == nil else { return }
      opened = file.url
      guard file.url == nil else { return }
      bring?(file, isAsked: true)
      if !file.isPicture { wanted = file.id }
    } label: { label() }
      .buttonStyle(.plain)
      .matchedTransitionSource(id: file.id, in: thumbnails) { $0.clipShape(.rect(cornerRadius: Scale.sp14, style: .continuous)) }
      .accessibilityLabel(file.isPicture ? "Picture, \(file.name)" : "File, \(file.name)")
      .accessibilityHint(file.arrival?.line ?? "Opens it")
      .disabled(!Self.canTap(file))
  }

  @ViewBuilder func tile(_ file: ShownFile, _ frame: CGSize) -> some View {
    if file.url == nil {
      AwaitedPicture(file: file, frame: frame).task(id: file.id) { bring?(file, isAsked: false) }
    } else {
      SentPicture(file: file, frame: frame)
    }
  }

  /// A picture that is here, or can come.
  static func isTile(_ file: ShownFile) -> Bool { file.url == nil ? file.isPicture && file.arrival != nil : file.size != nil }

  static func canTap(_ file: ShownFile) -> Bool {
    switch file.arrival {
    case .offered, .failed: true
    case .coming, .gone, .unsupported: false
    case nil: file.url != nil
    }
  }

  /// What the app's own viewer shows: a picture this phone has.
  static func picture(_ file: ShownFile) -> PictureViewer.Picture? {
    guard let url = file.url, file.size != nil else { return nil }
    return .init(id: file.id, url: url, name: file.name)
  }

  /// One from another device keeps the room it waited in, so the chat does not move as it arrives.
  static func frame(_ file: ShownFile) -> CGSize { file.recordedName == nil ? fit(file.size ?? alone) : brought }

  /// The picture's own shape inside the room one has, but never too thin to tap.
  static func fit(_ size: CGSize) -> CGSize {
    let scale = min(alone.width / size.width, alone.height / size.height, 1)
    return CGSize(width: max(size.width * scale, Phone.target), height: max(size.height * scale, Phone.target))
  }
}

extension ReceivedFiles.Arrival {
  /// What a file says while it is not here; nil while there is nothing to say.
  var line: String? {
    switch self {
    case .offered(let bytes): bytes.map { "Tap to show, \($0.formatted(.byteCount(style: .file)))" }
    case .coming: nil
    case .failed: "Tap to try again"
    case .gone: "No longer on the computer"
    case .unsupported: "Not on this iPhone"
    }
  }
}

/// The room of a picture that is not here, with why where there is something to say.
private struct AwaitedPicture: View {
  let file: ShownFile
  let frame: CGSize

  var body: some View {
    VStack(spacing: Scale.sp6) {
      Image(systemName: file.arrival == .failed ? "arrow.clockwise" : "photo").font(.system(size: Scale.fs18)).foregroundStyle(Palette.tertiary)
      if let line = file.arrival?.line {
        Text(line).font(Face.mini).foregroundStyle(Palette.secondary).multilineTextAlignment(.center).minimumScaleFactor(0.8)
      }
    }
    .padding(Scale.sp6)
    .frame(width: frame.width, height: frame.height)
    .background(Token.chipFill, in: .rect(cornerRadius: Scale.sp14, style: .continuous))
    .overlay(RoundedRectangle(cornerRadius: Scale.sp14, style: .continuous).strokeBorder(Palette.cardRing, lineWidth: Scale.strokeHair))
    .contentShape(Rectangle())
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
      detail: file.url == nil ? Self.detail(file) : nil)
  }

  static func detail(_ file: ShownFile) -> String {
    switch file.arrival {
    case nil: "Not on this iPhone"
    case .offered(bytes: nil): "Tap to open"
    case .coming: "Opening…"
    case .some(let arrival): arrival.line ?? ""
    }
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
