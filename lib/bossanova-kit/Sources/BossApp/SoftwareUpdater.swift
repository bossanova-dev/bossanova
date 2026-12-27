import BossClient
import BossCore
import Observation

/// One computer's software as its page shows it: reads it, updates or restarts it, and follows
/// either until the computer is back.
@MainActor @Observable
public final class SoftwareUpdater {
  /// Nil until read.
  public private(set) var software: MachineSoftware?
  /// Why it could not be read, or the last request was refused.
  public private(set) var error: String?
  /// From the tap until the computer is back, through the time it is offline.
  public private(set) var isBusy = false

  @ObservationIgnored public let machineID: String
  @ObservationIgnored private let hostname: String
  @ObservationIgnored private let backend: @MainActor () -> any BossBackend
  @ObservationIgnored private let say: @MainActor (_ text: String, _ isError: Bool) -> Void
  @ObservationIgnored private let pause: Duration
  /// Reads that may fail in a row: at the usual pause, five minutes of a computer being away.
  private static let mostUnread = 150

  public init(
    machineID: String, hostname: String, pause: Duration = .seconds(2), backend: @escaping @MainActor () -> any BossBackend,
    say: @escaping @MainActor (_ text: String, _ isError: Bool) -> Void
  ) {
    self.machineID = machineID
    self.hostname = hostname
    self.pause = pause
    self.backend = backend
    self.say = say
  }

  public func load() async {
    guard !isBusy else { return }
    do {
      let read = try await backend().software(machineID: machineID)
      guard !isBusy else { return }
      (software, error) = (read, nil)
      // Another of the person's devices began it.
      if read.isBusy { follow(from: read.version) }
    } catch is CancellationError {
    } catch { self.error = words(for: error) }
  }

  public func update() async { await begin { try await $0.updateSoftware(machineID: $1) } }
  public func restart() async { await begin { try await $0.restartMachine(id: $1) } }

  private func begin(_ request: @MainActor (any BossBackend, String) async throws -> MachineSoftware) async {
    guard !isBusy else { return }
    (isBusy, error) = (true, nil)
    let version = software?.version ?? ""
    do {
      software = try await request(backend(), machineID)
      follow(from: version)
    } catch {
      isBusy = false
      self.error = words(for: error)
    }
  }

  private func follow(from version: String) {
    isBusy = true
    Task {
      var unread = 0
      while unread < Self.mostUnread {
        try? await Task.sleep(for: pause)
        guard let read = try? await backend().software(machineID: machineID) else {
          unread += 1
          continue
        }
        unread = 0
        software = read
        if !read.isBusy { return finish(read, from: version) }
      }
      isBusy = false
      error = "\(hostname) hasn’t come back. Check that it is on and connected to the internet."
      say("\(hostname) hasn’t come back", true)
    }
  }

  private func finish(_ read: MachineSoftware, from version: String) {
    isBusy = false
    if case .failed(let why) = read.state { return say("\(hostname): \(why)", true) }
    say(read.version == version ? "\(hostname) restarted" : "\(hostname) is on \(read.version)", false)
  }

  private func words(for error: Error) -> String {
    guard (error as? BackendError)?.kind == .unsupported else { return error.localizedDescription }
    return "\(hostname) can’t be updated from here yet. Update Bossanova once on that computer, and it can be from then on."
  }
}
