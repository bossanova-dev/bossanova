import BossCrypto
import BossProto
import Connect
import SwiftProtobuf
import Testing

@testable import BossClient

@Suite struct ArchiveRefusalTests {
  @Test func onlyTheRefusalDetailMakesARefusalSessionsAC309006() throws {
    var refusal = Bossanova_V1_ArchiveRefusal()
    refusal.hold = .localFiles
    let detail = ConnectError.Detail(
      type: Bossanova_V1_ArchiveRefusal.protoMessageName, payload: try refusal.serializedData())
    let refused = ConnectError(code: .failedPrecondition, message: "would delete notes.txt", details: [detail])

    #expect(BackendError.archiveRefusal(refused) == BackendError(.losesFiles, "would delete notes.txt"))
    #expect(BackendError.archiveRefusal(ConnectError(code: .failedPrecondition, message: "busy")) == nil)
  }

  /// The relay's sentence names no file; the daemon's, sealed for this Mac, does.
  @Test(arguments: [true, false])
  func cloudShowsTheSealedFileNameOnlyWithItsKeySessionsAC309008(hasKey: Bool) async throws {
    var refusal = Bossanova_V1_ArchiveRefusal()
    refusal.hold = .localFiles
    var sentence = Bossanova_V1_SealedCommandError()
    sentence.commandID = "cmd-1"
    sentence.error = "would delete notes.txt"
    let sealed = try sentence.sealed(key: FakeContentKeys.organizationKey, ref: FakeContentKeys.organizationRef)
    #expect(sealed.error.isEmpty)
    let keys = FakeContentKeys()
    keys.hasKeys = hasKey
    let mac = try SignedMac(
      session: SignedMac.session(id: "s1", daemonID: "d1", organizationID: "org-1"),
      daemons: [SignedMac.daemon("d1", organizationID: "org-1")],
      failures: [
        "ProxyArchiveSession": ConnectError(
          code: .failedPrecondition, message: "would delete files",
          details: [
            .init(type: Bossanova_V1_ArchiveRefusal.protoMessageName, payload: try refusal.serializedData()),
            .init(type: Bossanova_V1_SealedCommandError.protoMessageName, payload: try sealed.serializedData()),
          ])
      ],
      contentKeys: keys)

    let error = await #expect(throws: BackendError.self) {
      try await mac.backend.archiveSession(id: "s1", discardFiles: false)
    }

    #expect(error == BackendError(.losesFiles, hasKey ? "would delete notes.txt" : "would delete files"))
  }
}
