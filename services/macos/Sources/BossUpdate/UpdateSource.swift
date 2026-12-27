import CryptoKit
import Foundation

/// Where updates come from and how they are made ready. Tests pass their own.
public struct UpdateSource: Sendable {
  var latest: @Sendable () async throws -> UpdateOffer
  /// Fetches the offer's zip, saying how many bytes have come.
  var download: @Sendable (UpdateOffer, @escaping @Sendable (Int64) -> Void) async throws -> URL
  /// Unpacks and checks the zip, and returns the app to put in place.
  var unpack: @Sendable (UpdateOffer, URL) async throws -> URL

  init(
    latest: @escaping @Sendable () async throws -> UpdateOffer,
    download: @escaping @Sendable (UpdateOffer, @escaping @Sendable (Int64) -> Void) async throws -> URL,
    unpack: @escaping @Sendable (UpdateOffer, URL) async throws -> URL
  ) {
    self.latest = latest
    self.download = download
    self.unpack = unpack
  }

  /// The public releases on GitHub, unpacked beside `app` so it can be swapped in with a rename.
  static func releases(replacing app: URL) -> UpdateSource {
    let cache = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0]
      .appendingPathComponent("dev.bossanova.mac/updates", isDirectory: true)
    return UpdateSource(
      latest: { try await Self.read(UpdateOffer.feed) },
      download: { offer, progress in try await Self.fetch(offer, into: cache, progress: progress) },
      unpack: { offer, zip in try await UpdateInstaller.unpack(offer, zip: zip, replacing: app) })
  }

  static func read(_ feed: URL) async throws -> UpdateOffer {
    let request = URLRequest(url: feed, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 30)
    let (data, response) = try await URLSession.shared.data(for: request)
    guard (response as? HTTPURLResponse)?.statusCode == 200, let offer = try? JSONDecoder().decode(UpdateOffer.self, from: data),
      offer.isSound
    else { throw UpdateProblem.unreachable }
    return offer
  }

  /// A finished download is kept until its version is installed, so quitting first costs nothing.
  static func fetch(_ offer: UpdateOffer, into cache: URL, progress: @escaping @Sendable (Int64) -> Void) async throws -> URL {
    let fm = FileManager.default
    try fm.createDirectory(at: cache, withIntermediateDirectories: true)
    let zip = cache.appendingPathComponent("Bossanova-\(offer.version).zip")
    for old in (try? fm.contentsOfDirectory(at: cache, includingPropertiesForKeys: nil)) ?? [] where old.lastPathComponent != zip.lastPathComponent {
      try? fm.removeItem(at: old)
    }
    if matches(offer, zip) { return zip }
    try? fm.removeItem(at: zip)
    try await Download(limit: offer.size, progress: progress).run(offer.url, to: zip)
    guard matches(offer, zip) else {
      try? fm.removeItem(at: zip)
      throw UpdateProblem.damaged(offer.version)
    }
    return zip
  }

  static func matches(_ offer: UpdateOffer, _ zip: URL) -> Bool {
    guard let size = try? FileManager.default.attributesOfItem(atPath: zip.path)[.size] as? Int64, size == offer.size,
      let file = try? FileHandle(forReadingFrom: zip)
    else { return false }
    defer { try? file.close() }
    var hash = SHA256()
    while let part = try? file.read(upToCount: 1 << 20), !part.isEmpty { hash.update(data: part) }
    return hash.finalize().map { String(format: "%02x", $0) }.joined() == offer.sha256.lowercased()
  }
}

/// One file's download, reporting its bytes, stopped when it runs past the size it should be.
private final class Download: NSObject, URLSessionDownloadDelegate, @unchecked Sendable {
  private let limit: Int64
  private let progress: @Sendable (Int64) -> Void
  // Set before the task starts and read on the session's own serial queue after.
  private var target: URL?
  private var done: CheckedContinuation<Void, Error>?
  private var failure: Error?

  init(limit: Int64, progress: @escaping @Sendable (Int64) -> Void) {
    self.limit = limit
    self.progress = progress
  }

  func run(_ url: URL, to target: URL) async throws {
    self.target = target
    let config = URLSessionConfiguration.ephemeral
    config.timeoutIntervalForRequest = 60
    let session = URLSession(configuration: config, delegate: self, delegateQueue: nil)
    defer { session.finishTasksAndInvalidate() }
    let task = session.downloadTask(with: url)
    try await withTaskCancellationHandler {
      try await withCheckedThrowingContinuation { c in
        done = c
        task.resume()
      }
    } onCancel: {
      task.cancel()
    }
  }

  func urlSession(
    _ session: URLSession, downloadTask: URLSessionDownloadTask, didWriteData: Int64, totalBytesWritten: Int64, totalBytesExpectedToWrite: Int64
  ) {
    if totalBytesWritten > limit { downloadTask.cancel() } else { progress(totalBytesWritten) }
  }

  func urlSession(_ session: URLSession, downloadTask: URLSessionDownloadTask, didFinishDownloadingTo location: URL) {
    guard (downloadTask.response as? HTTPURLResponse)?.statusCode == 200, let target else {
      failure = URLError(.badServerResponse)
      return
    }
    do { try FileManager.default.moveItem(at: location, to: target) } catch { failure = error }
  }

  func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
    if let error = error ?? failure { done?.resume(throwing: error) } else { done?.resume() }
    done = nil
  }
}
