import BossClient
import BossCore
import Foundation
import Observation

/// One repository's GitHub updates as its page shows them: reads them, and after GitHub was opened
/// asks again until they are instant.
@MainActor @Observable
public final class GitHubUpdatesReader {
  /// Nil until read.
  public private(set) var updates: GitHubUpdates?
  /// Why they could not be read, or the last request was refused.
  public private(set) var error: String?

  @ObservationIgnored private let repository: Repository
  @ObservationIgnored private let backend: @MainActor () -> any BossBackend
  @ObservationIgnored private let open: @MainActor (URL) -> Void
  @ObservationIgnored private let pause: Duration
  @ObservationIgnored private var following: Task<Void, Never>?
  /// At the usual pause, five minutes on GitHub's page.
  private static let mostReads = 100

  public init(
    repository: Repository, pause: Duration = .seconds(3), backend: @escaping @MainActor () -> any BossBackend,
    open: @escaping @MainActor (URL) -> Void
  ) {
    self.repository = repository
    self.pause = pause
    self.backend = backend
    self.open = open
  }

  public func load() async {
    do {
      (updates, error) = (try await backend().gitHubUpdates(repository), nil)
    } catch is CancellationError {
    } catch { self.error = error.localizedDescription }
  }

  /// Opens the GitHub App's page, where the repository is chosen or its account confirmed.
  public func openGitHub() async {
    do {
      open(try await backend().gitHubInstallURL())
      error = nil
      follow()
    } catch { self.error = error.localizedDescription }
  }

  public func turnOff() async {
    guard case .instant(let origin) = updates?.speed else { return }
    do {
      try await backend().turnOffInstantUpdates(origin: origin)
      await load()
    } catch { self.error = error.localizedDescription }
  }

  /// Stops asking, once the page is gone.
  public func stop() { following?.cancel() }

  private func follow() {
    following?.cancel()
    following = Task { [weak self, pause] in
      for _ in 0..<Self.mostReads {
        try? await Task.sleep(for: pause)
        guard !Task.isCancelled, let self else { return }
        if let read = try? await backend().gitHubUpdates(repository), !Task.isCancelled { updates = read }
        if updates?.isInstant == true { return }
      }
    }
  }
}
