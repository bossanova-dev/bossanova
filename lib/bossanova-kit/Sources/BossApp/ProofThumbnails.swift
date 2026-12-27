import BossCore
import CryptoKit
import Foundation
import ImageIO
import Observation
import UniformTypeIdentifiers
import WebKit

/// The first picture of each session's review page, for the session's card. A page is only readable
/// as a page, since a sealed one opens itself with the key in its address, so each is loaded once in
/// a web view off screen, one at a time, and its picture is kept on this device.
@MainActor @Observable
public final class ProofThumbnails {
  public private(set) var pictures: [String: CGImage] = [:]

  @ObservationIgnored private var waiting: [Session] = []
  @ObservationIgnored private var worker: Task<Void, Never>?
  /// Pages with no picture, and when a page that could not be read was last tried.
  @ObservationIgnored private var blank: Set<String> = []
  @ObservationIgnored private var failed: [String: Date] = [:]
  @ObservationIgnored private let directory: URL
  @ObservationIgnored private let read: @MainActor (URL) async -> ProofPageReader.Answer

  static let retryAfter: TimeInterval = 5 * 60
  static let keptFor: TimeInterval = 14 * 86400

  public convenience init() {
    self.init(directory: URL.cachesDirectory.appending(path: "proof-pictures"), read: { await ProofPageReader.firstPicture(of: $0) })
  }

  init(directory: URL, read: @escaping @MainActor (URL) async -> ProofPageReader.Answer) {
    self.directory = directory
    self.read = read
  }

  /// Names the page a session has now, so a new proof gets a new picture. Nil where there is none.
  static func key(_ s: Session) -> String? {
    guard let href = ProofLink.href(s) else { return nil }
    let page = [s.id, href, s.prProofHeadSHA, s.prProofDigest].joined(separator: "\n")
    return SHA256.hash(data: Data(page.utf8)).map { String(format: "%02x", $0) }.joined()
  }

  public func picture(for s: Session) -> CGImage? { Self.key(s).flatMap { pictures[$0] } }

  /// Finds the session's picture if it is not here yet. `address` gives the page's address for this
  /// viewer, asked for only when the page is about to load, because it lapses.
  public func want(_ s: Session, address: @escaping @MainActor (Session) async throws -> URL?) {
    guard let key = Self.key(s), pictures[key] == nil, !blank.contains(key), !waiting.contains(where: { Self.key($0) == key }) else { return }
    if let last = failed[key], Date().timeIntervalSince(last) < Self.retryAfter { return }
    if let kept = try? Data(contentsOf: file(key)) {
      if let picture = Self.decode(kept) { pictures[key] = picture } else { blank.insert(key) }
      return
    }
    waiting.append(s)
    guard worker == nil else { return }
    worker = Task {
      while let next = waiting.first {
        await find(next, address)
        if !waiting.isEmpty { waiting.removeFirst() }
      }
      worker = nil
    }
  }

  private func find(_ s: Session, _ address: @MainActor (Session) async throws -> URL?) async {
    guard let key = Self.key(s) else { return }
    guard let url = try? await address(s) else {
      failed[key] = Date()
      return
    }
    let answer = await read(url)
    // Signed out while the page loaded.
    guard waiting.contains(where: { $0.id == s.id }) else { return }
    switch answer {
    case .picture(let data):
      guard let picture = Self.decode(data) else { fallthrough }
      pictures[key] = picture
      keep(data, key)
    case .none:
      blank.insert(key)
      keep(Data(), key)
    case .unread: failed[key] = Date()
    }
  }

  static func decode(_ data: Data) -> CGImage? {
    guard let source = CGImageSourceCreateWithData(data as CFData, nil) else { return nil }
    let options: [CFString: Any] = [
      kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceShouldCacheImmediately: true,
      kCGImageSourceThumbnailMaxPixelSize: ProofPageReader.maxSide,
    ]
    return CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary)
  }

  private func file(_ key: String) -> URL { directory.appending(path: "\(key).jpg") }

  private func keep(_ data: Data, _ key: String) {
    try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
    #if os(iOS)
      try? data.write(to: file(key), options: [.atomic, .completeFileProtection])
    #else
      try? data.write(to: file(key), options: .atomic)
    #endif
    prune()
  }

  private func prune(now: Date = Date()) {
    let files = (try? FileManager.default.contentsOfDirectory(at: directory, includingPropertiesForKeys: [.contentModificationDateKey])) ?? []
    for f in files {
      let made = (try? f.resourceValues(forKeys: [.contentModificationDateKey]))?.contentModificationDate ?? now
      if now.timeIntervalSince(made) > Self.keptFor { try? FileManager.default.removeItem(at: f) }
    }
  }

  /// Forgets every picture, as signing out must.
  public func clear() {
    waiting = []
    pictures = [:]
    blank = []
    failed = [:]
    try? FileManager.default.removeItem(at: directory)
  }
}

/// Loads a review page off screen for its first picture.
@MainActor
enum ProofPageReader {
  enum Answer: Equatable {
    case picture(Data)
    /// The page opened and has no picture.
    case none
    /// The page did not open: offline, not signed in to its host, or gone.
    case unread
  }

  static let maxSide = 1200
  private static let world = WKContentWorld.world(name: "review-thumbnail")

  static func firstPicture(of page: URL) async -> Answer {
    let configuration = WKWebViewConfiguration()
    configuration.mediaTypesRequiringUserActionForPlayback = .all
    let view = WKWebView(frame: CGRect(x: 0, y: 0, width: 800, height: 1000), configuration: configuration)
    let load = PageLoad(page: page)
    view.navigationDelegate = load
    defer { view.stopLoading() }
    guard await load.run(view) else { return .unread }
    let answer = try? await view.callAsyncJavaScript(script, arguments: ["maxSide": maxSide], in: nil, contentWorld: world) as? String
    guard let answer else { return .unread }
    if answer.isEmpty { return .none }
    return Data(base64Encoded: answer).map(Answer.picture) ?? .unread
  }

  /// Gives the first picture of any size, "" for a page with none, or null when it never settled. A
  /// sealed page shows its own states while it opens, then puts its pictures in at once.
  private static let script = """
    const isBig = (img) => img.naturalWidth >= 140 && img.naturalHeight >= 60
    const isOpening = () => [...document.querySelectorAll('[data-proof-state]')].some((el) => !el.hidden)
    const encode = (source, width, height) => {
      const scale = Math.min(1, maxSide / Math.max(width, height))
      const canvas = document.createElement('canvas')
      canvas.width = Math.max(1, Math.round(width * scale))
      canvas.height = Math.max(1, Math.round(height * scale))
      const context = canvas.getContext('2d')
      context.fillStyle = '#fff'
      context.fillRect(0, 0, canvas.width, canvas.height)
      context.drawImage(source, 0, 0, canvas.width, canvas.height)
      return canvas.toDataURL('image/jpeg', 0.8).split(',')[1]
    }
    for (let i = 0; i < 40; i++) {
      if (!isOpening()) {
        const images = [...document.images]
        for (const img of images) img.loading = 'eager'
        const loading = images.findIndex((img) => !img.complete)
        const first = images.findIndex((img) => img.complete && isBig(img))
        if (first >= 0 && (loading < 0 || first < loading)) {
          const img = images[first]
          try {
            return encode(img, img.naturalWidth, img.naturalHeight)
          } catch {
            const answer = await fetch(img.currentSrc || img.src, { mode: 'cors', credentials: 'omit' })
            const bitmap = await createImageBitmap(await answer.blob())
            return encode(bitmap, bitmap.width, bitmap.height)
          }
        }
        if (loading < 0 && i > 3) return ''
      }
      await new Promise((done) => setTimeout(done, 250))
    }
    return null
    """
}

/// One page's load, which ends when the page itself has drawn, or has not within 20 seconds.
@MainActor
private final class PageLoad: NSObject, WKNavigationDelegate {
  let page: URL
  private var done: CheckedContinuation<Bool, Never>?

  init(page: URL) { self.page = page }

  func run(_ view: WKWebView) async -> Bool {
    let limit = Task {
      try? await Task.sleep(for: .seconds(20))
      if !Task.isCancelled { finish(false) }
    }
    defer { limit.cancel() }
    return await withCheckedContinuation {
      done = $0
      view.load(URLRequest(url: page))
    }
  }

  private func finish(_ isOpen: Bool) {
    done?.resume(returning: isOpen)
    done = nil
  }

  func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
    // A host that wants a sign-in sends the page elsewhere; the review page itself is where to do it.
    finish(webView.url?.host == page.host && webView.url?.path.hasPrefix("/_signin") == false)
  }

  func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) { finish(false) }
  func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) { finish(false) }

  func webView(
    _ webView: WKWebView, decidePolicyFor response: WKNavigationResponse,
    decisionHandler: @escaping @MainActor (WKNavigationResponsePolicy) -> Void
  ) {
    let isRefused = response.isForMainFrame && (response.response as? HTTPURLResponse).map { $0.statusCode >= 400 } == true
    if isRefused { finish(false) }
    decisionHandler(isRefused ? .cancel : .allow)
  }
}
