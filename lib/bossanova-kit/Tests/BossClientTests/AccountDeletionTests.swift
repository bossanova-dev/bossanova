import BossApp
import BossCore
import BossProto
import Dependencies
import Foundation
import Testing

@testable import BossClient

@Suite @MainActor struct AccountDeletionTests {
  static let url = URL(string: "https://auth.example.com/device")!

  /// A sign-in that needs no renewing.
  static var tokens: CloudTokens {
    let claims = Data(#"{"exp":\#(Int(Date().timeIntervalSince1970) + 3600)}"#.utf8).base64EncodedString()
    return CloudTokens(accessToken: "h.\(claims).s", refreshToken: "r", email: "dave@example.com", environment: .production)
  }

  /// A person signed in to production, and the backend a second sign-in would act through.
  @MainActor final class Phone {
    let router: BackendRouter
    let current = FakeBackend.preview()
    let again = FakeBackend.preview()
    let store = MemoryTokenStore(CloudTokens(accessToken: "a", refreshToken: "r", email: "dave@example.com", environment: .production))
    let keys = MemoryDeviceKeyStore()

    init() { router = BackendRouter(current) }

    func account() -> AccountModel {
      let current = current
      let keys = keys
      let account = AccountModel(
        auth: CloudAuth(store: store), local: { current }, enrolmentStore: MemoryDeviceEnrolmentStore(), deviceKeyStore: { _ in keys },
        joinAnchorStore: MemoryDeviceJoinAnchorStore(), enrolmentRefresher: { _, _ in .empty })
      _ = account.initialBackend()
      return account
    }
  }

  func eventually(_ holds: () -> Bool) async throws {
    for _ in 0..<2000 where !holds() { try await Task.sleep(for: .milliseconds(1)) }
    #expect(holds())
  }

  @Test func deletingSignsInAgainThenSignsOutForGood_OnboardingAuth_AC544201() async throws {
    let phone = Phone()
    try await withDependencies { $0.backend = phone.router } operation: {
      let account = phone.account()
      let deleter = AccountDeleter(account: account) { environment, show in
        #expect(environment == .production)
        show(.signingIn(code: "ABCD-EFGH", url: Self.url))
        try await Task.sleep(for: .milliseconds(5))
        return phone.again
      }
      await deleter.load()
      #expect(deleter.canDelete)
      deleter.delete()
      try await eventually { deleter.step == .signingIn(code: "ABCD-EFGH", url: Self.url) }
      try await eventually { account.wasDeleted }
      #expect(phone.again.calls == ["deleteAccount dave@example.com"])
      #expect(phone.store.load() == nil)
      #expect(!account.isSignedIn)
    }
  }

  /// The cloud refuses a sign-in to some other account. The person stays signed in to their own.
  @Test func aRefusalKeepsTheSignIn_OnboardingAuth_AC544201() async throws {
    let phone = Phone()
    phone.again.update { $0.accountDeletionError = BackendError(.failed, "you signed in to a different account") }
    try await withDependencies { $0.backend = phone.router } operation: {
      let account = phone.account()
      let deleter = AccountDeleter(account: account) { _, _ in phone.again }
      await deleter.load()
      deleter.delete()
      try await eventually { deleter.error != nil }
      #expect(deleter.error == "you signed in to a different account")
      #expect(deleter.canDelete)
      #expect(phone.store.load() != nil)
      #expect(account.isSignedIn)
    }
  }

  @Test func givingUpTheSignInDeletesNothing_OnboardingAuth_AC544201() async throws {
    let phone = Phone()
    try await withDependencies { $0.backend = phone.router } operation: {
      let account = phone.account()
      let deleter = AccountDeleter(account: account) { _, show in
        show(.signingIn(code: "ABCD-EFGH", url: Self.url))
        try await Task.sleep(for: .seconds(60))
        return phone.again
      }
      await deleter.load()
      deleter.delete()
      try await eventually { deleter.step != .asking }
      deleter.cancel()
      #expect(deleter.step == .asking)
      #expect(deleter.error == nil)
      #expect(phone.again.calls.isEmpty)
      #expect(account.isSignedIn)
    }
  }

  @Test func aTeamWithNoOtherOwnerComesFirst_OnboardingAuth_AC544202() async throws {
    let phone = Phone()
    phone.current.update { $0.accountDeletion = AccountDeletion(email: "dave@example.com", needingOwner: [.init(id: "acme", name: "Acme")]) }
    await withDependencies { $0.backend = phone.router } operation: {
      let deleter = AccountDeleter(account: phone.account())
      await deleter.load()
      #expect(!deleter.canDelete)
      deleter.delete()
      #expect(deleter.step == .asking)
    }
  }

  @Test func theEffectsSayWhatEndsAndWhatStays_OnboardingAuth_AC544202() {
    let acme = AccountDeletion.Team(id: "a", name: "Acme")
    let deletion = AccountDeletion(
      email: "dave@example.com", leaving: [acme], deleting: [.init(id: "s", name: "Side"), .init(id: "t", name: "Tests")], hasPlan: true, losingPlan: [acme])
    #expect(
      deletion.effects.map(\.title) == [
        "Your profile, views and devices are deleted", "Your plan ends now", "Side and Tests are deleted", "You leave Acme",
        "The plan you pay for in Acme ends", "Your computers are signed out",
      ])
    #expect(AccountDeletion(email: "d@x.dev").effects.count == 2)
  }

  @Test func theCloudIsAskedInItsOwnWords_OnboardingAuth_AC544201() async throws {
    var answer = Bossanova_V1_GetUserDeletionResponse()
    answer.accountEmail = "dave@example.com"
    answer.hasPlan_p = true
    answer.leaving = [.with { ($0.id, $0.name) = ("a", "Acme") }]
    let bytes = try answer.serializedData()
    let http = RecordingHTTPClient { $0.url.lastPathComponent == "GetUserDeletion" ? RecordingHTTPClient.ok(bytes) : RecordingHTTPClient.ok() }
    let backend = CloudBackend(
      environment: .production, auth: CloudAuth(store: MemoryTokenStore(Self.tokens)), httpClient: http)
    #expect(try await backend.accountDeletion() == AccountDeletion(email: "dave@example.com", leaving: [.init(id: "a", name: "Acme")], hasPlan: true))
    try await backend.deleteAccount(email: "dave@example.com")
    let sent = try #require(http.bodies(for: "DeleteUser").first)
    #expect(try Bossanova_V1_DeleteUserRequest(serializedBytes: sent).confirmation == "dave@example.com")
  }
}
