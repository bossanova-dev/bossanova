import BossCore
import Foundation
import ImageIO
import Observation

/// One file under a message: as this device sent it, or as much as the transcript says of it.
public struct ShownFile: Sendable, Equatable, Identifiable {
  public let id: String
  /// The name it was sent under, or what kind of file it is.
  public let name: String
  public let fileExtension: String
  public let isPicture: Bool
  /// This device's copy.
  public let url: URL?
  /// A picture's size once turned upright.
  public let size: CGSize?
  public var bytes: Int?
  /// What the chat's computer calls it, for one that another device sent.
  public var recordedName: String?
  /// Where it stands while it is not here; nil for one that can only be shown by its kind.
  public var arrival: ReceivedFiles.Arrival?
}

/// The files sent from this device, kept so that a chat can show them: a transcript has only the
/// path its machine gave each one. They stay until there are too many, or the person signs out.
@MainActor
@Observable
public final class SentFiles {
  struct File: Codable, Equatable {
    let id: UUID
    let name: String
    /// Set when a copy is kept: how much room it takes.
    var bytes: Int?
    var width: Double?
    var height: Double?
    /// Where it was typed from, for an agent on this computer.
    var path: String?
  }

  struct Send: Codable, Equatable {
    let id: UUID
    let chatID: String
    let words: String
    let at: Date
    var files: [File]
    /// The name of the turn it became, once that shows.
    var turn: String?

    /// The files went as their own paths, which `words` begins with.
    var isTyped: Bool { files.contains { $0.path != nil } }
  }

  static let maxSends = 300
  static let maxFileBytes = 50 << 20
  static let maxBytes = 500 << 20
  /// How far the machine's clock may be behind this device's.
  static let clockSlack: TimeInterval = 300

  private(set) var sends: [Send] = []
  /// Where they are kept; nil keeps none.
  @ObservationIgnored public var directory: URL? {
    didSet {
      received.directory = directory?.appending(path: "received", directoryHint: .isDirectory)
      read()
    }
  }
  /// The files other devices sent.
  @ObservationIgnored let received = ReceivedFiles()
  /// Until the index is read, as while the phone is locked, saving would lose it.
  @ObservationIgnored private var isRead = false

  public init() {}

  private var index: URL? { directory?.appendingPathComponent("index.json") }
  private func place(_ file: File) -> URL? {
    guard file.bytes == nil else { return directory?.appendingPathComponent(file.id.uuidString, isDirectory: true).appendingPathComponent(file.name) }
    return file.path.flatMap { FileManager.default.fileExists(atPath: $0) ? URL(fileURLWithPath: $0) : nil }
  }

  // MARK: Sending

  /// Keeps what a message carries, from the moment it is sent. `id` is its outbox entry's.
  /// `typed` says that the files went as their own paths, which `words` begins with.
  public func keep(_ urls: [URL], of id: UUID, words: String, chatID: String, typed: Bool = false, at: Date = Date()) {
    read()
    guard isRead, let directory, !urls.isEmpty else { return }
    let files = urls.map { url in
      var file = File(id: UUID(), name: url.lastPathComponent, path: typed ? url.path : nil)
      let bytes = (try? url.resourceValues(forKeys: [.fileSizeKey]))?.fileSize ?? .max
      let to = directory.appendingPathComponent(file.id.uuidString, isDirectory: true)
      guard bytes <= Self.maxFileBytes, (try? Self.makePrivate(to)) != nil,
        (try? FileManager.default.copyItem(at: url, to: to.appendingPathComponent(file.name))) != nil
      else { return file }
      file.bytes = bytes
      let size = Self.pictureSize(url)
      (file.width, file.height) = (size.map { Double($0.width) }, size.map { Double($0.height) })
      return file
    }
    sends.append(Send(id: id, chatID: chatID, words: words, at: at, files: files))
    drop { sends in
      var room = Self.maxBytes
      let newest = sends.reversed().prefix(Self.maxSends).prefix { send in
        room -= send.files.reduce(0) { $0 + ($1.bytes ?? 0) }
        return room >= 0
      }
      return Set(newest.map(\.id))
    }
  }

  /// The message did not go, or the person took it back.
  public func forget(_ id: UUID) { drop { Set($0.map(\.id)).subtracting([id]) } }

  /// Finds the turns that sent files became, oldest first. A turn's `key` is its block's.
  public func settle(_ turns: [(key: String, text: String, at: Date?)], in chatID: String) {
    guard sends.contains(where: { $0.chatID == chatID && $0.turn == nil }) else { return }
    var next = sends
    var taken = Set(sends.filter { $0.chatID == chatID }.compactMap(\.turn))
    for i in next.indices where next[i].chatID == chatID && next[i].turn == nil {
      let send = next[i]
      let turn = turns.first { turn in
        !taken.contains(turn.key) && (turn.at.map { $0 > send.at.addingTimeInterval(-Self.clockSlack) } ?? true)
          && RecordedFiles.isTurn(turn.text, words: send.words, names: send.isTyped ? [] : send.files.map(\.name))
      }
      guard let turn else { continue }
      taken.insert(turn.key)
      next[i].turn = turn.key
    }
    guard next != sends else { return }
    sends = next
    save()
  }

  // MARK: Showing

  /// The files of a message that has not shown as a turn yet.
  public func files(of id: UUID) -> [ShownFile] { sends.first { $0.id == id }.map(shown) ?? [] }

  /// The files of a turn: this device's own where it sent them, else what the turn says of each and
  /// what `bring` brought here.
  public func files(ofTurn key: String, recorded: [RecordedFiles.File], in chatID: String) -> [ShownFile] {
    if let send = send(ofTurn: key, in: chatID), send.isTyped || !recorded.isEmpty { return shown(send) }
    return recorded.enumerated().map { at, file in
      let kind = file.fileExtension.uppercased()
      let kept = file.name.flatMap { received.kept($0, in: chatID) }
      return ShownFile(
        id: file.path ?? "\(key)-\(at)", name: file.isPicture ? "Picture" : kind.isEmpty ? "File" : "\(kind) file", fileExtension: file.fileExtension,
        isPicture: file.isPicture, url: kept?.url, size: kept?.size, bytes: kept?.bytes, recordedName: file.name,
        arrival: kept == nil ? file.name.map { received.arrival($0, in: chatID) } : nil)
    }
  }

  /// Changes as files of other devices come, for a view that stays at its end.
  public var arrivals: Int { received.moves }

  /// Brings a file another device sent from the chat's computer. Pictures come as they are shown;
  /// `isAsked` says that the person tapped it, which also brings a large one or tries again.
  public func bring(_ file: ShownFile, in chatID: String, sessionID: String, from backend: any BossBackend, isAsked: Bool) {
    guard let name = file.recordedName, isAsked || file.isPicture else { return }
    received.bring(name, in: chatID, sessionID: sessionID, from: backend, isAsked: isAsked)
  }

  /// A turn's words, without the paths and marks its files show as.
  public func words(ofTurn key: String, text: String, in chatID: String) -> String {
    guard let send = send(ofTurn: key, in: chatID), send.isTyped else { return RecordedFiles(text).words }
    return RecordedFiles.words(of: text, typed: send.files.compactMap(\.path))
  }

  /// The files of a reply that has not shown as a turn yet: this device's own, else by the names it
  /// was sent under elsewhere.
  public func files(of entry: OutboxEntry) -> [ShownFile] {
    let own = files(of: entry.id)
    guard own.isEmpty else { return own }
    return (entry.attachments ?? []).enumerated().map { at, file in
      ShownFile(
        id: "\(entry.id)-\(at)", name: file.name, fileExtension: URL(fileURLWithPath: file.name).pathExtension, isPicture: false, url: nil, size: nil)
    }
  }

  private func send(ofTurn key: String, in chatID: String) -> Send? { sends.first { $0.turn == key && $0.chatID == chatID } }

  private func shown(_ send: Send) -> [ShownFile] {
    send.files.map { file in
      let size = if let w = file.width, let h = file.height { CGSize(width: w, height: h) } else { CGSize?.none }
      return ShownFile(
        id: file.id.uuidString, name: file.name, fileExtension: URL(fileURLWithPath: file.name).pathExtension, isPicture: size != nil,
        url: place(file), size: size, bytes: file.bytes)
    }
  }

  /// A picture's size as it is seen, or nil for a file that is not one.
  nonisolated static func pictureSize(_ url: URL) -> CGSize? {
    guard let source = CGImageSourceCreateWithURL(url as CFURL, nil),
      let facts = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
      let width = facts[kCGImagePropertyPixelWidth] as? Double, let height = facts[kCGImagePropertyPixelHeight] as? Double, width > 0, height > 0
    else { return nil }
    let isTurned = (facts[kCGImagePropertyOrientation] as? Int ?? 1) >= 5
    return isTurned ? CGSize(width: height, height: width) : CGSize(width: width, height: height)
  }

  // MARK: On disk

  /// Leaves nothing on disk, for a person who signs out.
  public func clear() {
    sends = []
    received.clear()
    isRead = directory != nil
    if let directory { try? FileManager.default.removeItem(at: directory) }
  }

  private func drop(keeping kept: ([Send]) -> Set<UUID>) {
    let ids = kept(sends)
    for file in sends.filter({ !ids.contains($0.id) }).flatMap(\.files) {
      if let folder = place(file)?.deletingLastPathComponent() { try? FileManager.default.removeItem(at: folder) }
    }
    sends.removeAll { !ids.contains($0.id) }
    save()
  }

  private func read() {
    guard !isRead, let index else { return }
    let data: Data
    do { data = try Data(contentsOf: index) } catch CocoaError.fileReadNoSuchFile { return isRead = true } catch { return }
    sends = (try? JSONDecoder().decode([Send].self, from: data)) ?? []
    isRead = true
  }

  private func save() {
    guard isRead, let directory, let index, let data = try? JSONEncoder().encode(sends) else { return }
    try? Self.makePrivate(directory)
    try? Self.write(data, to: index)
  }

  static func write(_ data: Data, to place: URL) throws {
    #if os(iOS)
    try data.write(to: place, options: [.atomic, .completeFileProtection])
    #else
    try data.write(to: place, options: .atomic)
    #endif
  }

  /// The person's own files, so the phone keeps them unreadable while it is locked, and out of backups.
  static func makePrivate(_ folder: URL) throws {
    #if os(iOS)
    try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true, attributes: [.protectionKey: FileProtectionType.complete])
    #else
    try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
    #endif
    var folder = folder
    var values = URLResourceValues()
    values.isExcludedFromBackup = true
    try folder.setResourceValues(values)
  }
}
