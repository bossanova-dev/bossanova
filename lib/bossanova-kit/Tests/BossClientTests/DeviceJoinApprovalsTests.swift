import BossCore
import Foundation
import Testing

@testable import BossClient

@Suite struct DeviceJoinApprovalsTests {
  private static func sampleJoin(
    id: String = "join-1",
    requesterName: String = "Dana Whitlock",
    requesterEmail: String = "dana@acme.dev",
    deviceLabel: String = "Safari on iPad",
    deviceKind: String = "browser",
    isOtherUser: Bool = false,
    organizationName: String = "Acme"
  ) -> PendingDeviceJoin {
    PendingDeviceJoin(
      id: id,
      requesterName: requesterName,
      requesterEmail: requesterEmail,
      deviceLabel: deviceLabel,
      deviceKind: deviceKind,
      location: ApproximateLocation(
        city: "San Francisco",
        region: "California",
        countryCode: "US",
        latitude: 37.77,
        longitude: -122.42,
        networkPrefix: "198.51.100.0/24"
      ),
      isOtherUser: isOtherUser,
      organizationName: organizationName,
      expiresAt: FakeBackend.previewNow.addingTimeInterval(600)
    )
  }

  private func fake(
    joins: [PendingDeviceJoin] = [sampleJoin()],
    codes: [String: String] = [:]
  ) -> FakeBackend {
    var world = FakeBackend.World()
    world.pendingDeviceJoins = joins
    world.deviceJoinCodes = codes
    return FakeBackend(world)
  }

  @Test func listsPendingRequests() async throws {
    let join = Self.sampleJoin()
    let backend = fake(joins: [join])
    let listed = try await backend.pendingDeviceJoins()
    #expect(listed == [join])
  }

  @Test func beginReturnsSixDigitCodeAndIsIdempotentForSameApprover() async throws {
    let backend = fake()
    let code = try await backend.beginDeviceJoinApproval(id: "join-1")
    let isSixDigits = code.count == 6 && code.allSatisfy { $0.isASCII && $0.isNumber }
    #expect(isSixDigits)

    let again = try await backend.beginDeviceJoinApproval(id: "join-1")
    #expect(again == code)

    let preset = fake(codes: ["join-1": "482917"])
    #expect(try await preset.beginDeviceJoinApproval(id: "join-1") == "482917")
  }

  @Test func confirmRequiresBeginThenRemovesRequest() async throws {
    let backend = fake()
    await #expect(throws: DeviceJoinApprovalError.notBegun) {
      try await backend.confirmDeviceJoinApproval(id: "join-1")
    }
    #expect(try await backend.pendingDeviceJoins().count == 1)

    _ = try await backend.beginDeviceJoinApproval(id: "join-1")
    try await backend.confirmDeviceJoinApproval(id: "join-1")
    #expect(try await backend.pendingDeviceJoins().isEmpty)
    #expect(backend.calls.contains("confirmDeviceJoin join-1"))

    await #expect(throws: DeviceJoinApprovalError.handledByAnotherDevice) {
      try await backend.confirmDeviceJoinApproval(id: "join-1")
    }
  }

  @Test func denyRemovesPendingRequest() async throws {
    let backend = fake()
    try await backend.denyDeviceJoin(id: "join-1")
    #expect(try await backend.pendingDeviceJoins().isEmpty)
    #expect(backend.calls == ["denyDeviceJoin join-1"])

    await #expect(throws: DeviceJoinApprovalError.handledByAnotherDevice) {
      try await backend.beginDeviceJoinApproval(id: "join-1")
    }
    await #expect(throws: DeviceJoinApprovalError.handledByAnotherDevice) {
      try await backend.denyDeviceJoin(id: "join-1")
    }
  }

  @Test func secondApproverAfterClaimGetsHandledError() async throws {
    let backend = fake(codes: ["join-1": "482917"])
    let secondApprover = backend.deviceJoinApprover(id: "other-mac")

    let code = try await backend.beginDeviceJoinApproval(id: "join-1")
    #expect(code == "482917")

    await #expect(throws: DeviceJoinApprovalError.handledByAnotherDevice) {
      _ = try await secondApprover.beginDeviceJoinApproval(id: "join-1")
    }
    await #expect(throws: DeviceJoinApprovalError.handledByAnotherDevice) {
      try await secondApprover.confirmDeviceJoinApproval(id: "join-1")
    }
    #expect(DeviceJoinApprovalError.handledByAnotherDevice.localizedDescription == "Another device is handling this request.")

    try await backend.confirmDeviceJoinApproval(id: "join-1")
    #expect(try await backend.pendingDeviceJoins().isEmpty)
  }

  @Test func unconfiguredBackendConformsToThisMachineAndThrows() async {
    let machine: any ThisMachine = UnconfiguredBackend()
    await #expect(throws: UnconfiguredBackend.error) {
      _ = try await machine.pendingDeviceJoins()
    }
    await #expect(throws: UnconfiguredBackend.error) {
      _ = try await machine.beginDeviceJoinApproval(id: "join-1")
    }
    await #expect(throws: UnconfiguredBackend.error) {
      try await machine.confirmDeviceJoinApproval(id: "join-1")
    }
    await #expect(throws: UnconfiguredBackend.error) {
      try await machine.denyDeviceJoin(id: "join-1")
    }
  }

  @Test func previewWorldContainsOwnAndMemberFixtures() async throws {
    let backend = FakeBackend.preview()
    let pending = try await backend.pendingDeviceJoins()
    let own = try #require(pending.first { !$0.isOtherUser })
    let member = try #require(pending.first { $0.isOtherUser })

    #expect(!own.requesterName.isEmpty)
    #expect(!own.requesterEmail.isEmpty)
    #expect(!own.deviceLabel.isEmpty)
    #expect(!own.deviceKind.isEmpty)
    #expect(own.location?.hasCoordinates == true)
    #expect(own.location?.nearLabel != nil)

    #expect(member.organizationName == "Acme")
    #expect(!member.requesterName.isEmpty)
    #expect(!member.requesterEmail.isEmpty)
    #expect(!member.deviceLabel.isEmpty)
    #expect(member.location?.hasCoordinates == true)
    #expect(member.location?.nearLabel != nil)
  }

  @Test func approximateLocationFormatsNearLabelAndValidatesCoordinates() {
    let full = ApproximateLocation(
      city: "San Francisco", region: "California", countryCode: "US",
      latitude: 37.77, longitude: -122.42, networkPrefix: "198.51.100.0/24"
    )
    #expect(full.nearLabel == "Near San Francisco, California, US")
    #expect(full.hasCoordinates)

    let missingRegion = ApproximateLocation(city: "London", region: "", countryCode: "GB")
    #expect(missingRegion.nearLabel == "Near London, GB")
    #expect(!missingRegion.hasCoordinates)

    let repeatedRegion = ApproximateLocation(city: "Tokyo", region: "Tokyo", countryCode: "JP", latitude: 35.68, longitude: 139.77)
    #expect(repeatedRegion.nearLabel == "Near Tokyo, JP")
    #expect(repeatedRegion.hasCoordinates)

    let empty = ApproximateLocation()
    #expect(empty.nearLabel == nil)
    #expect(!empty.hasCoordinates)

    let outOfBounds = ApproximateLocation(city: "Nowhere", latitude: 95, longitude: 10)
    #expect(!outOfBounds.hasCoordinates)

    let nanCoords = ApproximateLocation(city: "Nowhere", latitude: .nan, longitude: 10)
    #expect(!nanCoords.hasCoordinates)
  }
}
