import BossClient
import BossCore
import BossCrypto
import BossProto
import Connect
import Foundation
import SwiftProtobuf
import Testing

@testable import BossDaemon

@Suite struct LocalDaemonDeviceJoinTests {
  private func encodedPayload(
    requestID: String,
    deviceKind: RosterDeviceKind = .browser,
    label: String = "Payload Device"
  ) throws -> String {
    try DeviceRoster.encodeJoinPayload(
      DeviceJoinPayload(
        requestID: requestID,
        deviceKind: deviceKind,
        signingPub: Data(repeating: 0x11, count: 32),
        sealingPub: Data(repeating: 0x22, count: 32),
        label: label
      )
    )
  }

  @Test func mapsFullPendingRequestWithPayloadAndLocation() throws {
    var proto = Bossanova_V1_LocalDeviceJoinRequest()
    proto.id = "join-1"
    proto.state = "pending"
    proto.requesterDisplayName = "Ada Lovelace"
    proto.requesterEmail = "ada@acme.dev"
    proto.requesterDeviceLabel = "Safari on MacBook"
    proto.requesterPayload = try encodedPayload(
      requestID: "join-1",
      deviceKind: .browser,
      label: "Fallback Label"
    )
    proto.isOtherUser = true
    proto.organizationName = "Acme"
    var loc = Bossanova_V1_ApproximateLocation()
    loc.city = "London"
    loc.region = "England"
    loc.countryCode = "GB"
    loc.latitudeDegrees = 51.5
    loc.longitudeDegrees = -0.1
    loc.networkPrefix = "198.51.100.0/24"
    proto.requesterLocation = loc
    let expiry = Date(timeIntervalSince1970: 1_800_000_000)
    proto.expiresAt = Google_Protobuf_Timestamp(date: expiry)

    let mapped = try #require(LocalDaemonBackend.mapDeviceJoin(proto))
    #expect(mapped.id == "join-1")
    #expect(mapped.requesterName == "Ada Lovelace")
    #expect(mapped.requesterEmail == "ada@acme.dev")
    #expect(mapped.deviceLabel == "Safari on MacBook")
    #expect(mapped.deviceKind == "browser")
    #expect(mapped.isOtherUser == true)
    #expect(mapped.organizationName == "Acme")
    #expect(mapped.expiresAt == expiry)
    #expect(
      mapped.location
        == ApproximateLocation(
          city: "London",
          region: "England",
          countryCode: "GB",
          latitude: 51.5,
          longitude: -0.1,
          networkPrefix: "198.51.100.0/24"
        )
    )
  }

  @Test func fallsBackToPayloadLabelAndToleratesInvalidOrEmptyPayload() throws {
    var fallbackProto = Bossanova_V1_LocalDeviceJoinRequest()
    fallbackProto.id = "join-fallback"
    fallbackProto.state = "pending"
    fallbackProto.requesterDeviceLabel = ""
    fallbackProto.requesterPayload = try encodedPayload(
      requestID: "join-fallback",
      deviceKind: .mac,
      label: "Studio Mac"
    )
    let fallback = try #require(LocalDaemonBackend.mapDeviceJoin(fallbackProto))
    #expect(fallback.deviceLabel == "Studio Mac")
    #expect(fallback.deviceKind == "mac")

    var invalidProto = Bossanova_V1_LocalDeviceJoinRequest()
    invalidProto.id = "join-invalid"
    invalidProto.state = "pending"
    invalidProto.requesterDeviceLabel = "Explicit Label"
    invalidProto.requesterPayload = "not!valid!base64url!!!"
    let invalid = try #require(LocalDaemonBackend.mapDeviceJoin(invalidProto))
    #expect(invalid.deviceLabel == "Explicit Label")
    #expect(invalid.deviceKind == "")

    var emptyProto = Bossanova_V1_LocalDeviceJoinRequest()
    emptyProto.id = "join-empty"
    emptyProto.state = "pending"
    let empty = try #require(LocalDaemonBackend.mapDeviceJoin(emptyProto))
    #expect(empty.deviceLabel == "")
    #expect(empty.deviceKind == "")
    #expect(empty.expiresAt == nil)
  }

  @Test func absentOrEmptyLocationMapsToNil() throws {
    var noLocation = Bossanova_V1_LocalDeviceJoinRequest()
    noLocation.id = "join-no-loc"
    noLocation.state = "pending"
    #expect(try #require(LocalDaemonBackend.mapDeviceJoin(noLocation)).location == nil)

    var emptyLocation = Bossanova_V1_LocalDeviceJoinRequest()
    emptyLocation.id = "join-empty-loc"
    emptyLocation.state = "pending"
    emptyLocation.requesterLocation = Bossanova_V1_ApproximateLocation()
    #expect(try #require(LocalDaemonBackend.mapDeviceJoin(emptyLocation)).location == nil)

    var prefixOnly = Bossanova_V1_LocalDeviceJoinRequest()
    prefixOnly.id = "join-prefix-loc"
    prefixOnly.state = "pending"
    var loc = Bossanova_V1_ApproximateLocation()
    loc.networkPrefix = "203.0.113.0/24"
    prefixOnly.requesterLocation = loc
    let mappedPrefix = try #require(LocalDaemonBackend.mapDeviceJoin(prefixOnly))
    #expect(mappedPrefix.location == ApproximateLocation(networkPrefix: "203.0.113.0/24"))
  }

  @Test func dropsNonLiveStates() {
    let states = [
      ("req-pending", "pending"),
      ("req-upper", "PENDING"),
      ("req-committed", "committed"),
      ("req-revealed", "revealed"),
      ("req-completed", "completed"),
      ("req-expired", "expired"),
      ("req-canceled", "canceled"),
      ("req-empty", ""),
      ("req-unknown", "mystery"),
    ]
    let protos = states.map { id, state -> Bossanova_V1_LocalDeviceJoinRequest in
      var req = Bossanova_V1_LocalDeviceJoinRequest()
      req.id = id
      req.state = state
      return req
    }

    let mapped = LocalDaemonBackend.mapDeviceJoins(protos)
    #expect(mapped.map(\.id) == ["req-pending", "req-upper", "req-committed", "req-revealed"])
    let live: Set<String> = ["pending", "committed", "revealed"]
    for proto in protos where !live.contains(proto.state.lowercased()) {
      #expect(LocalDaemonBackend.mapDeviceJoin(proto) == nil)
    }
  }

  @Test func localDaemonBackendConformsToThisMachine() {
    let backend = LocalDaemonBackend(endpoint: DaemonEndpoint(socketPath: "/tmp/bossd-test-unused.sock"))
    let machine: any ThisMachine = backend
    #expect(machine is LocalDaemonBackend)
  }

  @Test func mapsClaimConflictAndNotBegunConnectErrors() {
    let alreadyExists = LocalDaemonBackend.mapDeviceJoinError(
      ConnectError(code: .alreadyExists, message: "already claimed")
    )
    #expect(alreadyExists as? DeviceJoinApprovalError == .handledByAnotherDevice)

    let outOfOrder = LocalDaemonBackend.mapDeviceJoinError(
      ConnectError(code: .failedPrecondition, message: "device join request step is out of order")
    )
    #expect(outOfOrder as? DeviceJoinApprovalError == .handledByAnotherDevice)

    let alreadyClaimed = LocalDaemonBackend.mapDeviceJoinError(
      ConnectError(code: .failedPrecondition, message: "join request already committed by another device")
    )
    #expect(alreadyClaimed as? DeviceJoinApprovalError == .handledByAnotherDevice)

    let notBegun = LocalDaemonBackend.mapDeviceJoinError(
      ConnectError(code: .failedPrecondition, message: "device join verification failed: compare codes before confirming")
    )
    #expect(notBegun as? DeviceJoinApprovalError == .notBegun)

    let notMember = LocalDaemonBackend.mapDeviceJoinError(
      ConnectError(code: .failedPrecondition, message: "daemon is not an active roster member")
    )
    #expect(notMember as? DeviceJoinApprovalError == nil)
    #expect((notMember as? BackendError)?.kind == .failed)

    let offline = LocalDaemonBackend.mapDeviceJoinError(
      ConnectError(code: .unavailable, message: "socket unavailable")
    )
    #expect((offline as? BackendError)?.kind == .offline)

    let notFound = LocalDaemonBackend.mapDeviceJoinError(
      ConnectError(code: .notFound, message: "device roster resource not found")
    )
    #expect((notFound as? BackendError)?.kind == .notFound)

    let beginTimeout = LocalDaemonBackend.mapDeviceJoinError(
      ConnectError(code: .deadlineExceeded, message: "context deadline exceeded"),
      duringBegin: true
    )
    let beginTimeoutError = beginTimeout as? BackendError
    #expect(beginTimeoutError?.kind == .failed)
    #expect(beginTimeoutError?.message.contains("did not respond in time") == true)

    let beginOffline = LocalDaemonBackend.mapDeviceJoinError(
      ConnectError(code: .unavailable, message: "socket unavailable"),
      duringBegin: true
    )
    #expect((beginOffline as? BackendError)?.kind == .offline)
  }

  @Test func mapsUnknownRosterEntryKindToUpgradeMessage() throws {
    let deviceCases: [ConnectError] = [
      ConnectError(
        code: .failedPrecondition,
        message: "deviceroster: this machine's boss is older than the device roster and must be upgraded: unknown kind \"set_sealing\""
      ),
      ConnectError(
        code: .failedPrecondition,
        message: "deviceroster: invalid entry: unknown kind \"set_sealing\""
      ),
      ConnectError(
        code: .failedPrecondition,
        message: "orgroster: user device roster unavailable (seq 1: user \"alice\" roster lookup failed): verify member \"alice\": deviceroster: this machine's boss is older than the device roster and must be upgraded: unknown kind \"future_device\""
      ),
    ]
    for connectError in deviceCases {
      let mapped = try #require(LocalDaemonBackend.mapDeviceJoinError(connectError) as? BackendError)
      #expect(mapped.kind == .failed)
      #expect(mapped.message.contains("Upgrade Bossanova on this machine: your device roster uses a newer format"))
      #expect(mapped.message.contains("restart the daemon"))
      #expect(!mapped.message.localizedCaseInsensitiveContains("unknown kind"))

      let mappedDirect = LocalDaemonBackend.map(connectError)
      #expect(mappedDirect == mapped)
    }

    let orgCases: [ConnectError] = [
      ConnectError(
        code: .failedPrecondition,
        message: "orgroster: this machine's boss is older than the organization roster and must be upgraded: unknown kind \"future_org_op\""
      ),
      ConnectError(
        code: .failedPrecondition,
        message: "orgroster: this machine's boss is older than the organization roster and must be upgraded (seq 2: unknown kind \"future_org_op\")"
      ),
      ConnectError(
        code: .unknown,
        message: "orgroster: invalid entry: unknown kind \"future_org_op\""
      ),
      ConnectError(
        code: .failedPrecondition,
        message: "organization roster not verified: orgroster: invalid entry (seq 3: unknown kind \"future_org_op\")"
      ),
    ]
    for connectError in orgCases {
      let mapped = try #require(LocalDaemonBackend.mapDeviceJoinError(connectError) as? BackendError)
      #expect(mapped.kind == .failed)
      #expect(mapped.message.contains("Upgrade Bossanova on this machine: your organization roster uses a newer format"))
      #expect(mapped.message.contains("restart the daemon"))
      #expect(!mapped.message.localizedCaseInsensitiveContains("unknown kind"))
    }
  }

  @Test func rejectsForgedOrUnverifiedRosterErrorsWithoutUpgradePrompt() {
    let spoofedMessages = [
      "deviceroster: bad signature: deviceroster: this machine's boss is older than the device roster and must be upgraded signature invalid at seq 1",
      "deviceroster: bad signature: orgroster: this machine's boss is older than the organization roster and must be upgraded signature invalid at seq 1",
      "deviceroster: invalid genesis entry: first entry kind \"deviceroster: this machine's boss is older than the device roster and must be upgraded\", want genesis",
      "deviceroster: unauthorized signer: cannot classify unknown kind \"deviceroster: this machine's boss is older than the device roster and must be upgraded\" under untrusted pending reset",
      "deviceroster: wrong user scope: seq 1 has scope \"deviceroster: this machine's boss is older than the device roster and must be upgraded\", want \"user_1\"",
      "deviceroster: unauthorized signer: unknown signer \"deviceroster: this machine's boss is older than the device roster and must be upgraded\"",
      "deviceroster: signer is revoked: \"orgroster: this machine's boss is older than the organization roster and must be upgraded\"",
      "orgroster: invalid entry (seq 2: unverified unknown kind \"future_kind\")",
      "orgroster: invalid entry (seq 2: unverified unknown kind \": unknown kind \\\"spoof\\\"\")",
      "deviceroster: invalid entry: bad field referencing unknown kind",
    ]
    for raw in spoofedMessages {
      #expect(LocalDaemonBackend.rosterUpgradeMessage(for: raw) == nil, "spoofed message matched: \(raw)")
      let connectError = ConnectError(code: .failedPrecondition, message: raw)
      let mapped = LocalDaemonBackend.map(connectError)
      #expect(mapped == BackendError(.failed, raw))
      let joinMapped = LocalDaemonBackend.mapDeviceJoinError(connectError) as? BackendError
      #expect(joinMapped == BackendError(.failed, raw))
    }
  }
}

@Suite struct LocalDaemonRecoveryPhraseTests {
  @Test func asksOnlyAMemberWithoutARecoveryKey() {
    var roster = Bossanova_V1_ListRosterDevicesResponse()
    roster.membershipStatus = "member"
    #expect(LocalDaemonBackend.recoveryPhraseNeeded(roster))
    roster.hasRecoveryKey_p = true
    #expect(!LocalDaemonBackend.recoveryPhraseNeeded(roster))
    roster.hasRecoveryKey_p = false
    roster.membershipStatus = "not-member"
    #expect(!LocalDaemonBackend.recoveryPhraseNeeded(roster))
  }
}
