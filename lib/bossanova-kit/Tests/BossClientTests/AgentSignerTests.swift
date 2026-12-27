import BossApp
import BossClient
import BossCore
import Testing

/// Signing in to an agent as a person sees it.
@Suite @MainActor struct AgentSignerTests {
  final class Page { var done: [String] = [] }

  let fake = FakeBackend.designed()
  let page = Page()
  var machineID: String { fake.world.machines[0].id }

  func signer() -> AgentSigner {
    let (fake, page) = (fake, page)
    return AgentSigner(pause: .milliseconds(1), backend: { fake }) { page.done.append($0) }
  }

  func eventually(_ holds: () -> Bool) async throws {
    for _ in 0..<2000 where !holds() { try await Task.sleep(for: .milliseconds(1)) }
    #expect(holds())
  }

  @Test("the code a page shows is passed on and the account is in @accounts.AC542801 @accounts.AC545401")
  func theCodeAPageShowsIsPassedOn() async throws {
    let signer = signer()
    await signer.start(machineID: machineID, provider: "claude")
    #expect(signer.page?.absoluteString == "https://example.com/claude")
    #expect(signer.signIn?.isCodeWanted == true)
    await signer.submit(" from-the-page ")
    try await eventually { page.done == ["claude"] }
    #expect(fake.calls.contains("submitSignInCode \(machineID) sign-in-claude from-the-page"))
  }

  @Test("a page that asks for a code is followed until the account is in @accounts.AC542801 @accounts.AC545401")
  func aPageThatAsksForACodeIsFollowed() async throws {
    let signer = signer()
    await signer.start(machineID: machineID, provider: "codex", accountID: "acct_1")
    #expect(signer.signIn?.code == "DEMO-CODE")
    try await eventually { page.done == ["codex"] }
    #expect(fake.calls.contains("startSignIn \(machineID) codex acct_1"))
  }

  @Test("a refused code says why and can be tried again @accounts.AC542802 @accounts.AC545402")
  func aRefusedCodeSaysWhy() async throws {
    let signer = signer()
    await signer.start(machineID: machineID, provider: "claude")
    await signer.submit("wrong")
    #expect(signer.error == "That code was refused. Start again to get a new one.")
    #expect(signer.signIn == nil)
    await signer.start(machineID: machineID, provider: "claude")
    #expect(signer.error == nil)
    #expect(signer.page != nil)
  }

  @Test("leaving ends the sign-in on the machine too @accounts.AC542802 @accounts.AC545402")
  func leavingEndsIt() async throws {
    let signer = signer()
    await signer.start(machineID: machineID, provider: "claude")
    signer.stop()
    try await eventually { fake.calls.contains("cancelSignIn \(machineID) sign-in-claude") }
    #expect(signer.signIn == nil)
    #expect(page.done.isEmpty)
  }
}
