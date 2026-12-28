import BossClient
import BossCore
import Foundation
import Observation

/// Signing in to an agent's provider from a sheet: start it, open the provider's page, bring back
/// the code when it shows one, and follow the machine until the account is in.
@MainActor @Observable
public final class AgentSigner {
  public private(set) var signIn: AgentSignIn?
  /// Why it could not start or ended without an account.
  public private(set) var error: String?
  public private(set) var isBusy = false
  /// The account the last sign-in added or renewed.
  public private(set) var accountID = ""

  @ObservationIgnored private let backend: @MainActor () -> any BossBackend
  @ObservationIgnored private let pause: Duration
  @ObservationIgnored private let done: @MainActor (_ provider: String) -> Void
  @ObservationIgnored private var machineID = ""
  @ObservationIgnored private var following: Task<Void, Never>?
  /// Counts the starts and stops, so that a reply to one that was left is dropped.
  @ObservationIgnored private var attempt = 0
  /// A machine that can't be reached is asked less and less often, down to this many pauses.
  private static let slowest = 8

  public init(
    pause: Duration = .milliseconds(1500), backend: @escaping @MainActor () -> any BossBackend,
    done: @escaping @MainActor (_ provider: String) -> Void
  ) {
    self.pause = pause
    self.backend = backend
    self.done = done
  }

  /// The page to open, once there is one.
  public var page: URL? { signIn?.state == .waiting ? signIn?.link : nil }

  /// The machine is waiting, but this device can't read the page it sent.
  public var isPageHidden: Bool { signIn?.state == .waiting && signIn?.link == nil }

  /// `accountID` signs in to an account again; none adds one.
  public func start(machineID: String, provider: String, accountID: String = "") async {
    stop()
    self.machineID = machineID
    let mine = attempt
    let backend = backend()
    (error, isBusy) = (nil, true)
    do {
      let started = try await backend.startAgentSignIn(machineID: machineID, provider: provider, accountID: accountID)
      guard mine == attempt else {
        try? await backend.cancelAgentSignIn(machineID: machineID, id: started.id)
        return
      }
      take(started)
    } catch {
      guard mine == attempt else { return }
      self.error = Self.words(error)
    }
    isBusy = false
  }

  public func submit(_ code: String) async {
    let code = code.trimmingCharacters(in: .whitespacesAndNewlines)
    guard let id = signIn?.id, !code.isEmpty, !isBusy else { return }
    let mine = attempt
    (error, isBusy) = (nil, true)
    do {
      let next = try await backend().submitAgentSignInCode(machineID: machineID, id: id, code: code)
      if mine == attempt { take(next) }
    } catch {
      if mine == attempt { self.error = Self.words(error) }
    }
    if mine == attempt { isBusy = false }
  }

  /// Ends what is under way, as closing the sheet does. The machine ends its side too.
  public func stop() {
    attempt += 1
    following?.cancel()
    following = nil
    if let signIn, signIn.isOpen {
      let (backend, machineID) = (backend(), machineID)
      Task { try? await backend.cancelAgentSignIn(machineID: machineID, id: signIn.id) }
    }
    (signIn, error, isBusy) = (nil, nil, false)
  }

  private func take(_ next: AgentSignIn) {
    switch next.state {
    case .done:
      signIn = nil
      accountID = next.accountID
      done(next.provider)
    case .failed(let why):
      signIn = nil
      error = why.isEmpty ? "The sign-in didn’t finish. Try again." : why
    default:
      signIn = next
      if following == nil { follow(next.id, attempt) }
    }
  }

  private func follow(_ id: String, _ mine: Int) {
    following = Task {
      var unread = 0
      while !Task.isCancelled, mine == attempt, signIn?.isOpen == true {
        try? await Task.sleep(for: pause * (unread + 1))
        // A code on its way answers for itself.
        guard mine == attempt, signIn?.isOpen == true, !isBusy else { continue }
        do {
          let next = try await backend().agentSignIn(machineID: machineID, id: id)
          unread = 0
          if mine == attempt, !isBusy { take(next) }
        } catch let e as BackendError where [.notFound, .refused, .unsupported].contains(e.kind) {
          guard mine == attempt else { break }
          signIn = nil
          error = "This sign-in ended on the computer. Start it again."
        } catch {
          unread = min(unread + 1, Self.slowest - 1)
        }
      }
      if mine == attempt { following = nil }
    }
  }

  private static func words(_ error: Error) -> String {
    if (error as? BackendError)?.kind == .unsupported {
      return "This computer runs a version of Bossanova that can’t sign in from here. Update it first."
    }
    return error.localizedDescription
  }
}
