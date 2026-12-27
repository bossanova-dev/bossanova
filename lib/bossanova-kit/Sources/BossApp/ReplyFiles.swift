import BossClient
import BossCore
import Foundation
import Observation

/// The files in one chat's reply box (features/chat/hooks/useChatAttachments.ts). On a machine
/// whose agent runs on this Mac a file goes as its path; otherwise each starts uploading when
/// added, four at a time with the rest queued in pick order.
@MainActor
@Observable
public final class ReplyFiles {
  public enum Phase: Equatable {
    case queued
    case uploading(Double)
    /// The upload id a send names, or the path a local agent reads.
    case ready(String)
    /// Why the file did not go, and whether sending it again can help.
    case failed(String, canRetry: Bool = true)
  }

  public struct Item: Identifiable, Equatable {
    public let id = UUID()
    public let url: URL
    public var phase: Phase
    /// Set on a photo the person marked up.
    public var marked: MarkedPicture?
    /// It came back by name alone, so `url` is not its file.
    var isNameOnly = false
    public var name: String { url.lastPathComponent }
    public var canRetry: Bool { if case .failed(_, canRetry: true) = phase { true } else { false } }
  }

  public enum Route {
    case paths
    case uploads(any ChatUploadChannel)
  }

  public static let maxActive = 4
  /// Only the person has the file, so sending it again cannot help.
  private static let attachAgain = Phase.failed("Attach it again", canRetry: false)

  public private(set) var items: [Item] = []
  @ObservationIgnored public let route: Route?
  /// The files behind this box's uploads, so that one put back is still more than a name.
  @ObservationIgnored private var sources: [String: URL] = [:]
  @ObservationIgnored public var transfers: [UUID: Task<Void, Never>] = [:]

  public init(route: Route?) { self.route = route }

  /// The route the backend offers a chat: paths to a local agent, uploads through the cloud.
  public convenience init(model: AppModel, sessionID: String, chatID: String, daemonID: String) {
    if model.capabilities.contains(.localFiles) {
      self.init(route: .paths)
    } else if model.capabilities.contains(.chatUploads),
      let channel = model.router.current.uploadChannel(sessionID: sessionID, chatID: chatID, daemonID: daemonID)
    {
      self.init(route: .uploads(channel))
    } else {
      self.init(route: nil)
    }
  }

  public var canAttach: Bool { route != nil }
  public var sendsPaths: Bool { if case .paths = route { true } else { false } }
  /// A file is still on its way, which holds the send.
  public var isUploading: Bool {
    items.contains {
      switch $0.phase {
      case .queued, .uploading: true
      default: false
      }
    }
  }

  public func add(_ urls: [URL]) {
    for url in urls where url.isFileURL && !items.contains(where: { $0.url == url }) {
      items.append(Item(url: url, phase: sendsPaths ? .ready(url.path) : .queued))
    }
    pump()
  }

  /// Puts the marked picture where the photo was, and sends that instead.
  public func replace(_ id: UUID, with marked: MarkedPicture) {
    guard let at = items.firstIndex(where: { $0.id == id }) else { return }
    transfers.removeValue(forKey: id)?.cancel()
    items[at] = Item(url: marked.file, phase: sendsPaths ? .ready(marked.file.path) : .queued, marked: marked)
    pump()
  }

  /// Why files could not be sent, each reason once.
  public var failures: [String] {
    items.reduce(into: []) { found, item in
      if case .failed(let why, _) = item.phase, !found.contains(why) { found.append(why) }
    }
  }

  /// Whether sending the files that failed again can help.
  public var canRetry: Bool { items.contains(where: \.canRetry) }

  /// Sends the files that failed again, where that can help.
  public func retry() {
    for item in items where item.canRetry { set(item.id, .queued) }
    pump()
  }

  /// Uploads files as part of a send, for a chat that has only just been recorded. Nil when any
  /// of them failed; the reason goes to `why`.
  public func upload(_ urls: [URL], why: (String) -> Void) async -> [String]? {
    guard case .uploads(let channel) = route else { return sendsPaths ? urls.map(\.path) : nil }
    var ids: [String] = []
    for url in urls {
      switch await channel.upload(url, progress: { _ in }) {
      case .uploaded(let id): ids.append(id)
      case .failed(let reason, _):
        why(reason)
        return nil
      }
    }
    return ids
  }

  /// Uploads a file that failed once more.
  public func retry(_ id: UUID) {
    guard items.first(where: { $0.id == id })?.canRetry == true else { return }
    set(id, .queued)
    pump()
  }

  /// Drops a file, cancelling its transfer.
  public func remove(_ id: UUID) {
    transfers.removeValue(forKey: id)?.cancel()
    items.removeAll { $0.id == id }
    pump()
  }

  /// Takes the finished files for a send and drops the failed ones; a failed send puts them back.
  public func take() -> [Item] {
    let taken = items.filter { if case .ready = $0.phase { true } else { false } }
    items.removeAll {
      switch $0.phase {
      case .ready, .failed: true
      default: false
      }
    }
    return taken
  }

  public func putBack(_ taken: [Item]) { items = taken + items }

  /// An item as another box can hold it; one whose upload has not finished has to be attached again.
  public func file(_ item: Item) -> ReplyFile {
    guard case .ready(let value) = item.phase else { return .missing(name: item.name) }
    if !item.isNameOnly { sources[value] = item.url }
    return sendsPaths ? .path(value) : .upload(id: value, name: item.name)
  }

  /// The files of a reply taken back. One this box cannot name again (an upload from another
  /// device, on a machine whose agent takes paths, or one its machine lost) shows as failed rather
  /// than being left out.
  public func restore(_ files: [ReplyFile]) {
    let restored = files.map { file in
      let phase: Phase =
        switch (file, route) {
        case (.path(let path), .paths): .ready(path)
        case (.upload(let id, _), .uploads): .ready(id)
        default: Self.attachAgain
        }
      switch file {
      case .path(let path): return Item(url: URL(fileURLWithPath: path), phase: phase)
      case .upload(let id, _): if let url = sources[id] { return Item(url: url, phase: phase) }
      case .missing: break
      }
      return Item(url: URL(fileURLWithPath: file.name), phase: phase, isNameOnly: true)
    }
    putBack(restored)
  }

  /// Takes the files of this chat's box on a machine its session has left. That machine keeps what
  /// it was sent, so each file goes again; one known here only by name has to be attached again.
  func move(from old: ReplyFiles) {
    guard case .uploads = route else { return restore(old.items.map(old.file)) }
    items = old.items.map { item in
      var moved = item
      moved.phase = item.isNameOnly ? Self.attachAgain : .queued
      return moved
    }
    pump()
  }

  /// The box left the screen with its files still in it. Uploads go on, and the connection closes
  /// after them.
  public func leave() {
    guard case .uploads(let channel) = route else { return }
    Task {
      while let transfer = transfers.values.first { await transfer.value }
      await channel.close()
    }
  }

  public func close() {
    for t in transfers.values { t.cancel() }
    transfers = [:]
    if case .uploads(let channel) = route { Task { await channel.close() } }
  }

  public func pump() {
    guard case .uploads(let channel) = route else { return }
    var active = items.filter { if case .uploading = $0.phase { true } else { false } }.count
    for item in items where item.phase == .queued && active < Self.maxActive {
      active += 1
      set(item.id, .uploading(0))
      let id = item.id
      transfers[id] = Task { [weak self] in
        let result = await channel.upload(item.url) { share in
          Task { @MainActor in self?.progress(id, share) }
        }
        self?.finish(id, result)
      }
    }
  }

  public func progress(_ id: UUID, _ share: Double) {
    guard case .uploading = items.first(where: { $0.id == id })?.phase else { return }
    set(id, .uploading(share))
  }

  public func finish(_ id: UUID, _ result: UploadResult) {
    transfers[id] = nil
    switch result {
    case .uploaded(let uploadID): set(id, .ready(uploadID))
    case .failed(let why, let canRetry): set(id, .failed(why, canRetry: canRetry))
    }
    pump()
  }

  public func set(_ id: UUID, _ phase: Phase) {
    if let at = items.firstIndex(where: { $0.id == id }) { items[at].phase = phase }
  }
}
