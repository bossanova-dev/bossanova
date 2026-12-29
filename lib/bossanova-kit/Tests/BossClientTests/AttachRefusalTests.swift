import BossCrypto
import CryptoKit
import Foundation
import Synchronization
import Testing

@testable import BossApp
@testable import BossClient

/// What a person is told when an upload or a terminal cannot open. "Approve" is only for a device
/// that is not approved, since on an approved one it leads nowhere.
@Suite struct AttachRefusalTests {
  /// An account whose first computer added a second one and a browser. The browser approved this
  /// device, and later added a third computer.
  struct Account {
    let device: DeviceKeys
    let browser = Curve25519.Signing.PrivateKey()
    let second = Curve25519.Signing.PrivateKey()
    let roster: VerifiedRoster
    let records: [RosterRecord]

    init(isDeviceRevoked: Bool = false) throws {
      device = try DeviceKeys.generate()
      let first = Curve25519.Signing.PrivateKey()
      let removed = Curve25519.Signing.PrivateKey()
      var chain = SealedAttachTests.RosterChainBuilder()
      let firstID = try chain.appendGenesis(kind: .daemon, signingKey: first, cloudID: "first", label: "")
      _ = try chain.appendAdd(
        kind: .daemon, signingPub: second.publicKey.rawRepresentation, cloudID: "second", label: "", signerID: firstID, signerKey: first)
      let browserID = try chain.appendAdd(
        kind: .browser, signingPub: browser.publicKey.rawRepresentation, label: "Chrome", signerID: firstID, signerKey: first)
      let deviceID = try chain.appendAdd(
        kind: .browser, signingPub: device.signingPublicKey, sealingPub: device.sealingPublicKey, label: "Phone",
        signerID: browserID, signerKey: browser)
      _ = try chain.appendAdd(
        kind: .daemon, signingPub: Curve25519.Signing.PrivateKey().publicKey.rawRepresentation, cloudID: "third", label: "",
        signerID: browserID, signerKey: browser)
      let removedID = try chain.appendAdd(
        kind: .daemon, signingPub: removed.publicKey.rawRepresentation, cloudID: "removed", label: "", signerID: browserID,
        signerKey: browser)
      try chain.appendRevoke(deviceID: removedID, signerID: browserID, signerKey: browser)
      if isDeviceRevoked { try chain.appendRevoke(deviceID: deviceID, signerID: browserID, signerKey: browser) }
      roster = try chain.verify()
      records = chain.records
    }

    func custody(
      keyStore: (any DeviceKeyStore)? = nil,
      pins: any ComputerPinStore = MemoryComputerPinStore(), read: (@Sendable () async throws -> RosterRead)? = nil
    ) throws -> EnrolledDeviceCustody {
      let roster = roster
      return EnrolledDeviceCustody(
        enrolment: DeviceEnrolment(deviceID: device.deviceID, registryID: "reg-1"), keyStore: keyStore ?? MemoryDeviceKeyStore(device),
        pinStore: pins, environment: .production, accountScope: "user_1",
        readRoster: read ?? { .verified(roster) })
    }
  }

  private struct LockedKeyStore: DeviceKeyStore {
    func load() throws -> DeviceKeys? { throw DeviceKeyError.keychainError(-25308) }
    func loadOrCreate() throws -> DeviceKeys { throw DeviceKeyError.keychainError(-25308) }
    func delete() throws {}
  }

  /// What an upload and then a terminal say, through the same custody and with no connection made.
  static func refusals(_ custody: EnrolledDeviceCustody, computer: String) async throws -> (upload: String, terminal: String) {
    let connects = Mutex(0)
    let seal: @Sendable (String) async throws -> SealedAttach = { nonce in
      let key = try custody.viewerKey()
      let identity = try await custody.daemonIdentity(daemonID: computer)
      return SealedAttach(
        daemonID: computer, chatID: "chat-1", viewerDeviceID: custody.viewerDeviceID, viewerKey: key, daemonIdentity: identity, nonce: nonce)
    }
    let connect: @Sendable (String?) async throws -> any AttachSocket = { _ in
      connects.withLock { $0 += 1 }
      throw URLError(.badServerResponse)
    }
    let file = FileManager.default.temporaryDirectory.appendingPathComponent("refusal-\(UUID().uuidString).png")
    try Data("picture".utf8).write(to: file)
    defer { try? FileManager.default.removeItem(at: file) }
    var upload = ""
    if case .failed(let why, _) = await AttachUploadChannel(seal: seal, connect: connect).upload(file, progress: { _ in }) { upload = why }
    var terminal = ""
    let channel = AttachTerminalChannel(backoff: { _ in .zero }, seal: seal, connect: connect)
    for await event in await channel.events() {
      if case .ended(let why) = event { terminal = why }
      if event == .reconnecting { break }
    }
    await channel.close()
    #expect(connects.withLock { $0 } == 0)
    return (upload, terminal)
  }

  @Test("asks for approval only when this device is not approved @device-roster.AC535901") func onlyADeviceThatIsNotApprovedIsAskedForApproval() async throws {
    let revoked = try Account(isDeviceRevoked: true)
    let approved = try Account()
    let unapproved: [(String, EnrolledDeviceCustody)] = [
      ("removed from the roster", try revoked.custody()),
      ("no roster at all", try approved.custody(read: { .empty })),
      ("its keys are gone", try approved.custody(keyStore: MemoryDeviceKeyStore(nil))),
      ("the cloud says so", try approved.custody(read: { throw BackendError.deviceNotApproved })),
    ]
    for (label, custody) in unapproved {
      let said = try await Self.refusals(custody, computer: "third")
      #expect(said.upload.hasPrefix("Approve this Mac"), "\(label): \(said.upload)")
      #expect(said.terminal.hasPrefix("Approve this Mac"), "\(label): \(said.terminal)")
    }
  }

  @Test("tells an approved device what stopped it @device-roster.AC535901") func anApprovedDeviceIsToldWhatStoppedIt() async throws {
    let account = try Account()
    let forgotten = MemoryComputerPinStore()
    try forgotten.forget(computer: "third", environment: .production, accountScope: "user_1")
    let cases: [(String, EnrolledDeviceCustody, computer: String, says: String)] = [
      ("a changed key was forgotten", try account.custody(pins: forgotten), "third", "has a new key"),
      ("the computer was removed", try account.custody(), "removed", "can’t join again"),
      ("the keychain is locked", try account.custody(keyStore: LockedKeyStore()), "third", "couldn’t read its keys"),
      ("the sign-in lapsed", try account.custody(read: { throw BackendError(.unauthenticated, "expired") }), "third", "sign-in has expired"),
      ("the roster is forged", try account.custody(read: { throw RosterError.badSignature }), "third", "failed its security check"),
      ("the roster went back", try account.custody(read: { throw RosterError.rollback }), "third", "older list"),
      ("the app is too old for the roster", try account.custody(read: { throw RosterError.unknownEntryKind }), "third", "Update Bossanova"),
      ("the request failed", try account.custody(read: { throw BackendError(.failed, "HTTP 500") }), "third", "Try again"),
      ("the certificate is wrong", try account.custody(read: { throw URLError(.serverCertificateUntrusted) }), "third", "Try again"),
      ("the request was dropped", try account.custody(read: { throw URLError(.cancelled) }), "third", "Try again"),
    ]
    for (label, custody, computer, says) in cases {
      let said = try await Self.refusals(custody, computer: computer)
      #expect(said.upload.contains(says), "\(label): \(said.upload)")
      #expect(said.terminal == said.upload, "\(label)")
      #expect(!said.upload.contains("Approve this"), "\(label): \(said.upload)")
    }
  }

  /// "second" was on the list before the browser that approved this device, and nothing links them.
  @Test("opens every computer on the list, whoever added it @device-roster.AC560201") func anApprovedDeviceTrustsEveryComputerOnItsList() async throws {
    let account = try Account()
    let custody = try account.custody()
    for computer in ["first", "second", "third"] { _ = try await custody.daemonIdentity(daemonID: computer) }
    #expect(try await custody.daemonIdentity(daemonID: "second").rawRepresentation == account.second.publicKey.rawRepresentation)
  }

  @Test func aResetWaitingForThePersonIsNamed() async throws {
    let account = try Account()
    let reset = RosterReset(
      seq: 9, hash: Data(count: 32), createdAt: 1, deviceID: "dev_other", deviceKind: .daemon, fingerprint: "AAAA", isPending: true)
    let roster = account.roster
    let custody = try account.custody(read: { .pendingReset(PendingRosterReset(reset: reset, roster: roster, records: [])) })
    let said = try await Self.refusals(custody, computer: "third")
    #expect(said.upload.contains("devices were reset"), "\(said.upload)")
    #expect(said.terminal == said.upload)
  }

  @Test func aLapsedSignInOrLostApprovalIsNamedWhenTheTokenIsRefused() async throws {
    let cases: [(BackendError, String)] = [
      (BackendError(.unauthenticated, "expired"), "sign-in has expired"), (.deviceNotApproved, "Approve this Mac"),
      (BackendError(.offline, "unreachable"), "Could not reach Bossanova Cloud"),
    ]
    let file = FileManager.default.temporaryDirectory.appendingPathComponent("refusal-\(UUID().uuidString).png")
    try Data("picture".utf8).write(to: file)
    defer { try? FileManager.default.removeItem(at: file) }
    for (error, says) in cases {
      let channel = AttachUploadChannel(
        seal: { nonce in
          SealedAttach(
            daemonID: "third", chatID: "chat-1", viewerDeviceID: "dev", viewerKey: .init(),
            daemonIdentity: Curve25519.Signing.PrivateKey().publicKey, nonce: nonce)
        },
        connect: { _ in throw error })
      guard case .failed(let why, _) = await channel.upload(file, progress: { _ in }) else {
        Issue.record("expected a refusal")
        return
      }
      #expect(why.contains(says), "\(why)")
    }
  }

  /// It used to say "reconnecting" for as long as the terminal stayed open.
  @Test("ends a terminal whose token is refused, and tries again when the cloud does not answer @device-roster.AC535901")
  func aRefusedTokenEndsTheTerminal() async throws {
    let cases: [(BackendError, says: String?)] = [
      (BackendError(.unauthenticated, "expired"), "sign-in has expired"), (.deviceNotApproved, "Approve this Mac"),
      (BackendError(.offline, "unreachable"), nil),
    ]
    for (error, says) in cases {
      let connects = Mutex(0)
      let channel = AttachTerminalChannel(
        backoff: { _ in .zero },
        seal: { nonce in
          SealedAttach(
            daemonID: "third", chatID: "chat-1", viewerDeviceID: "dev", viewerKey: .init(),
            daemonIdentity: Curve25519.Signing.PrivateKey().publicKey, nonce: nonce)
        },
        connect: { _ in
          connects.withLock { $0 += 1 }
          throw error
        })
      var events: [TerminalEvent] = []
      for await event in await channel.events() {
        events.append(event)
        if events.count == 3 { break }
      }
      await channel.close()
      if let says {
        guard case .ended(let why)? = events.first, events.count == 1 else {
          Issue.record("\(error): \(events)")
          continue
        }
        #expect(why.contains(says), "\(why)")
        #expect(connects.withLock { $0 } == 1)
      } else {
        #expect(events == [.reconnecting, .reconnecting, .reconnecting])
      }
    }
  }

  /// Coming back to the app reads the roster for the enrolment and for the terminal at once.
  @Test func aReaderOvertakenByAnotherReadsAgain() async throws {
    let account = try Account()
    let directory = FileManager.default.temporaryDirectory.appendingPathComponent("overtaken-\(UUID().uuidString)", isDirectory: true)
    defer { try? FileManager.default.removeItem(at: directory) }
    let records = account.records
    let head = account.roster.head
    let old = Array(records.prefix(4))
    let oldHead = try RosterVerifier.verify(userScope: account.roster.userScope, records: old).head
    _ = try RosterStore(directory: directory, environment: .production).accept(userSubject: "user_1", records: old)

    let reads = Mutex(0)
    let reader = RosterReader(store: RosterStore(directory: directory, environment: .production)) { since in
      let isFirst = reads.withLock { count in
        count += 1
        return count == 1
      }
      guard isFirst else { return RosterPage(entries: Array(records.dropFirst(Int(since))), head: head) }
      // A newer entry lands, and the other reader keeps it, while this answer is on its way.
      _ = try RosterStore(directory: directory, environment: .production).accept(userSubject: "user_1", records: records)
      return RosterPage(entries: [], head: oldHead)
    }
    #expect(try await reader.refresh(userSubject: "user_1") == .verified(account.roster))
    #expect(reads.withLock { $0 } == 2)

    // Nobody else moved the file, so an older roster is a rollback and stays one.
    let rolledBack = RosterReader(store: RosterStore(directory: directory, environment: .production)) { _ in RosterPage(entries: [], head: oldHead) }
    await #expect(throws: RosterError.self) { try await rolledBack.refresh(userSubject: "user_1") }
  }
}

/// Answers each upload with the next of `answers`.
private actor ScriptedUploads: ChatUploadChannel {
  private var answers: [UploadResult]
  init(_ answers: [UploadResult]) { self.answers = answers }
  func upload(_ file: URL, progress: @escaping @Sendable (Double) -> Void) async -> UploadResult { answers.removeFirst() }
  func close() async {}
}

@MainActor
@Test func aFileThatFailedGoesUpOnASecondTry() async throws {
  let files = ReplyFiles(route: .uploads(ScriptedUploads([.failed("Try again."), .uploaded(id: "u-1")])))
  files.add([URL(filePath: "/tmp/shot.png")])
  let id = try #require(files.items.first?.id)
  await files.transfers[id]?.value
  #expect(files.items.map(\.phase) == [.failed("Try again.")])

  files.retry(id)
  await files.transfers[id]?.value
  #expect(files.items.map(\.phase) == [.ready("u-1")])
}
