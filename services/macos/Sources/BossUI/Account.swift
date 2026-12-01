import AppKit
import BossClient
import Dependencies
import Observation
import SwiftUI

/// Signed in, the app reads every machine through Bossanova Cloud; signed out, it reads this
/// Mac's bossd. Signing in or out swaps the backend under the live views.
@MainActor
@Observable
public final class AccountModel {
  public enum State: Equatable {
    case signedOut
    case waiting(code: String, url: URL)
    case signedIn(email: String)
  }

  public private(set) var state: State = .signedOut
  public var isSignedIn: Bool {
    if case .signedIn = state { true } else { false }
  }
  /// The signed-in person's name, empty when the provider gave none.
  public private(set) var name = ""
  /// The cloud the stored sign-in belongs to.
  public var environment: CloudEnvironment? { auth.tokens?.environment }
  public var error: String?
  @ObservationIgnored let auth: CloudAuth
  @ObservationIgnored let local: @Sendable () -> any BossBackend
  /// Moves the views saved here while signed out into the account just signed in to.
  @ObservationIgnored let moveViews: @Sendable (any BossBackend) async -> Void
  @ObservationIgnored var flow: Task<Void, Never>?
  @ObservationIgnored @Dependency(\.backend) var router

  /// `local` builds the signed-out backend; the Mac app passes its daemon backend.
  public init(
    auth: CloudAuth = CloudAuth(), local: @escaping @Sendable () -> any BossBackend,
    moveViews: @escaping @Sendable (any BossBackend) async -> Void = { await LocalSavedViews().moveAll(to: $0) }
  ) {
    self.auth = auth
    self.local = local
    self.moveViews = moveViews
  }

  /// The backend to start with: the cloud when a sign-in is stored, else the local daemon.
  public func initialBackend() -> any BossBackend {
    if let t = auth.tokens {
      state = .signedIn(email: t.email)
      name = t.name ?? ""
      let cloud = CloudBackend(environment: t.environment, auth: auth)
      // Views saved here while signed out, before this Mac moved them on sign-in, go now.
      Task { [moveViews] in await moveViews(cloud) }
      return cloud
    }
    return local()
  }

  public func signIn(_ env: CloudEnvironment = .production) {
    error = nil
    flow?.cancel()
    flow = Task {
      do {
        let code = try await auth.startDeviceFlow(env)
        state = .waiting(code: code.userCode, url: code.verificationURL)
        NSWorkspace.shared.open(code.verificationURL)
        let t = try await auth.completeDeviceFlow(code, env)
        await adopt(t)
      } catch is CancellationError {
        state = .signedOut
      } catch {
        self.error = error.localizedDescription
        state = .signedOut
      }
    }
  }

  /// Shows the account `t` signed in to, then reads through it once this Mac's saved views have
  /// joined it. A sign-out while they move cancels the flow, and the cloud is never installed.
  func adopt(_ t: CloudTokens) async {
    state = .signedIn(email: t.email)
    name = t.name ?? ""
    SessionSnapshot.clear()
    let cloud = CloudBackend(environment: t.environment, auth: auth)
    // Views saved here while signed out join the account before the list reads it.
    await moveViews(cloud)
    guard !Task.isCancelled else { return }
    router.set(cloud)
  }

  public func cancel() {
    flow?.cancel()
    state = .signedOut
  }

  /// Renames the person through the cloud and keeps the stored name in step.
  public func rename(_ newName: String) async throws {
    let stored = try await router.current.renameUser(newName)
    name = stored
    try? auth.setName(stored)
  }

  public func signOut() {
    flow?.cancel()
    flow = nil
    try? auth.signOut()
    name = ""
    SessionSnapshot.clear()
    state = .signedOut
    router.set(local())
  }
}

struct AccountSettings: View {
  let model: AppModel

  var body: some View {
    SettingsPage("Account") {
      if let account = model.account {
        AccountSection(account: account)
      } else {
        SettingsGroup { SettingsEmptyRow(note: "Account settings are unavailable.") }
      }
    }
  }
}

/// This Mac's sign-in to Bossanova Cloud: signed out it reads this Mac's bossd; waiting it shows
/// the code to approve; signed in it names the account.
struct AccountSection: View {
  let account: AccountModel

  var body: some View {
    SettingsSection("Bossanova Cloud") {
      switch account.state {
      case .signedOut:
        SettingsRow("Signed out", description: "The app shows this Mac’s sessions. Sign in to see every machine in your organizations.") {
          Button("Sign In…") { account.signIn() }.pillButton(.accent, small: true)
        }
      case .waiting(let code, let url):
        SettingsRow("Code", description: "Approve the code in your browser to finish signing in.") {
          Text(code).font(.system(size: Scale.fsSmall, design: .monospaced)).foregroundStyle(Palette.title).textSelection(.enabled)
        }
        SettingsEmptyRow(note: "") {
          Button("Cancel") { account.cancel() }.pillButton(small: true)
          Button("Open Browser") { NSWorkspace.shared.open(url) }.pillButton(.accent, small: true)
        }
      case .signedIn(let email):
        SettingsRow("Signed in as", description: email.isEmpty ? "Bossanova Cloud" : email) {
          Button("Sign Out") { account.signOut() }.pillButton(small: true)
        }
      }
      if let e = account.error {
        SettingsEmptyRow(note: e)
      }
    }
  }
}
