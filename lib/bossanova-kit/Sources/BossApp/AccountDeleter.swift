import BossClient
import BossCore
import Dependencies
import Foundation
import Observation

/// Deletes the signed-in account, once the person has signed in again to show it is them.
///
/// That sign-in is held apart from the app's own and dropped afterwards, so one to another account,
/// or one given up half way, changes nothing here.
@MainActor
@Observable
public final class AccountDeleter {
  public enum Step: Equatable {
    case asking
    case signingIn(code: String, url: URL)
    case deleting
  }

  /// Signs in again to `environment`, showing its page through `show`, and returns a backend that
  /// acts as whoever did.
  public typealias SignIn = @MainActor (_ environment: CloudEnvironment, _ show: (Step) -> Void) async throws -> any BossBackend

  public private(set) var deletion: AccountDeletion?
  public private(set) var step = Step.asking
  public var error: String?
  public var canDelete: Bool { deletion?.needingOwner.isEmpty == true && step == .asking }
  @ObservationIgnored private let account: AccountModel?
  @ObservationIgnored private let signIn: SignIn
  @ObservationIgnored private var flow: Task<Void, Never>?
  @ObservationIgnored @Dependency(\.backend) private var router

  public init(account: AccountModel?, signIn: @escaping SignIn = AccountDeleter.signInAgain) {
    self.account = account
    self.signIn = signIn
  }

  public static func signInAgain(_ environment: CloudEnvironment, _ show: (Step) -> Void) async throws -> any BossBackend {
    let auth = CloudAuth(store: MemoryTokenStore())
    let code = try await auth.startDeviceFlow(environment)
    show(.signingIn(code: code.userCode, url: code.verificationURL))
    #if os(macOS)
    Platform.open(code.verificationURL)
    #endif
    _ = try await auth.completeDeviceFlow(code, environment)
    return CloudBackend(environment: environment, auth: auth)
  }

  public func load() async {
    do {
      deletion = try await router.current.accountDeletion()
      error = nil
    } catch is CancellationError {
    } catch { self.error = error.localizedDescription }
  }

  public func delete() {
    guard canDelete, let deletion else { return }
    error = nil
    flow = Task {
      do {
        // The preview world has no cloud to sign in to again.
        let backend = if let env = account?.environment { try await signIn(env) { step = $0 } } else { router.current }
        try Task.checkCancellation()
        step = .deleting
        try await backend.deleteAccount(email: deletion.email)
        account?.forgetDeletedAccount()
      } catch {
        if !Task.isCancelled { self.error = error.localizedDescription }
      }
      if !Task.isCancelled { step = .asking }
    }
  }

  /// Gives up on the sign-in. Once the deletion itself is on its way there is no going back.
  public func cancel() {
    guard case .signingIn = step else { return }
    flow?.cancel()
    step = .asking
  }
}
