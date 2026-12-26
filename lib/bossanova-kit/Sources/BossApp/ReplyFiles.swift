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
    case failed(String)
  }

  public struct Item: Identifiable, Equatable {
    public let id = UUID()
    public let url: URL
    public var phase: Phase
    public var name: String { url.lastPathComponent }
  }

  public enum Route {
    case paths
    case uploads(any ChatUploadChannel)
  }

  public static let maxActive = 4

  public private(set) var items: [Item] = []
  @ObservationIgnored public let route: Route?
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
    case .failed(let why): set(id, .failed(why))
    }
    pump()
  }

  public func set(_ id: UUID, _ phase: Phase) {
    if let at = items.firstIndex(where: { $0.id == id }) { items[at].phase = phase }
  }
}
