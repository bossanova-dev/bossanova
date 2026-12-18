import BossClient
import BossCore
import BossCrypto
import BossProto
import Connect
import Foundation

extension LocalDaemonBackend: LocalDeviceApprover {
  public func approveOwnDeviceJoin(id: String, requesterPayload: String) async throws {
    var req = Bossanova_V1_ApproveLocalDeviceJoinRequest()
    req.id = id
    req.requesterPayload = requesterPayload
    _ = try deviceJoinCall(await client.approveLocalDeviceJoin(request: req, headers: [:]))
  }

  public func ownRosterDeviceID() async throws -> String? {
    let roster = try call(await client.listRosterDevices(request: .init(), headers: [:]))
    return roster.ownDeviceID.isEmpty ? nil : roster.ownDeviceID
  }
}

extension LocalDaemonBackend: DeviceJoinApprovals {
  public func pendingDeviceJoins() async throws -> [PendingDeviceJoin] {
    let response = try deviceJoinCall(await client.listDeviceJoinRequests(request: .init(), headers: [:]))
    return Self.mapDeviceJoins(response.joinRequests)
  }

  public func beginDeviceJoinApproval(id: String) async throws -> String {
    var req = Bossanova_V1_BeginDeviceJoinApprovalRequest()
    req.id = id
    return try deviceJoinCall(await client.beginDeviceJoinApproval(request: req, headers: [:]), duringBegin: true).code
  }

  public func confirmDeviceJoinApproval(id: String) async throws {
    var req = Bossanova_V1_ConfirmDeviceJoinApprovalRequest()
    req.id = id
    _ = try deviceJoinCall(await client.confirmDeviceJoinApproval(request: req, headers: [:]))
  }

  public func denyDeviceJoin(id: String) async throws {
    var req = Bossanova_V1_DenyDeviceJoinRequestRequest()
    req.id = id
    _ = try deviceJoinCall(await client.denyDeviceJoinRequest(request: req, headers: [:]))
  }

  public static func mapDeviceJoins(_ requests: [Bossanova_V1_LocalDeviceJoinRequest]) -> [PendingDeviceJoin] {
    requests.compactMap(mapDeviceJoin)
  }

  private static let liveDeviceJoinStates: Set<String> = ["pending", "committed", "revealed"]

  public static func mapDeviceJoin(_ proto: Bossanova_V1_LocalDeviceJoinRequest) -> PendingDeviceJoin? {
    guard Self.liveDeviceJoinStates.contains(proto.state.lowercased()) else { return nil }

    let decoded = proto.requesterPayload.isEmpty ? nil : (try? DeviceRoster.decodeJoinPayload(proto.requesterPayload))
    let deviceLabel = proto.requesterDeviceLabel.isEmpty ? (decoded?.label ?? "") : proto.requesterDeviceLabel
    let deviceKind = decoded?.deviceKind.rawValue ?? ""

    let location: ApproximateLocation?
    if proto.hasRequesterLocation {
      let loc = proto.requesterLocation
      let mapped = ApproximateLocation(
        city: loc.city,
        region: loc.region,
        countryCode: loc.countryCode,
        latitude: loc.latitudeDegrees,
        longitude: loc.longitudeDegrees,
        networkPrefix: loc.networkPrefix
      )
      let hasNetworkPrefix = !mapped.networkPrefix.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
      location = (mapped.hasCoordinates || mapped.nearLabel != nil || hasNetworkPrefix) ? mapped : nil
    } else {
      location = nil
    }

    return PendingDeviceJoin(
      id: proto.id,
      requesterName: proto.requesterDisplayName,
      requesterEmail: proto.requesterEmail,
      deviceLabel: deviceLabel,
      deviceKind: deviceKind,
      location: location,
      isOtherUser: proto.isOtherUser,
      organizationName: proto.organizationName,
      expiresAt: proto.hasExpiresAt ? proto.expiresAt.dateValue : nil
    )
  }

  private static let deviceRosterUnknownSentinel =
    "deviceroster: this machine's boss is older than the device roster and must be upgraded"
  private static let orgRosterUnknownSentinel =
    "orgroster: this machine's boss is older than the organization roster and must be upgraded"

  /// Replaces double-quoted string literals (honoring backslash escapes) with
  /// empty quotes so untrusted values formatted with %q cannot smuggle upgrade
  /// sentinel substrings into message-based classification.
  private static func stripQuotedLiterals(_ text: String) -> String {
    guard text.contains("\"") else { return text }
    var scalars = String.UnicodeScalarView()
    scalars.reserveCapacity(text.unicodeScalars.count)
    var inQuote = false
    var escaped = false
    for scalar in text.unicodeScalars {
      if !inQuote {
        if scalar == "\"" {
          inQuote = true
          scalars.append("\"")
          scalars.append("\"")
        } else {
          scalars.append(scalar)
        }
        continue
      }
      if escaped {
        escaped = false
        continue
      }
      if scalar == "\\" {
        escaped = true
      } else if scalar == "\"" {
        inQuote = false
      } else if scalar == "\n" {
        inQuote = false
        scalars.append(scalar)
      }
    }
    return String(scalars)
  }

  private static func matchRosterMarker(
    _ line: Substring,
    marker: String,
    forbiddenPrefixes: [String]
  ) -> Substring? {
    guard let range = line.range(of: marker) else { return nil }
    let prefix = line[..<range.lowerBound]
    if !prefix.isEmpty && !prefix.hasSuffix(": ") {
      return nil
    }
    for forbidden in forbiddenPrefixes where prefix.contains(forbidden) {
      return nil
    }
    return line[range.upperBound...]
  }

  private static func isUnknownKindSuffix(
    _ rest: Substring,
    allowEmpty: Bool,
    allowOrgSeq: Bool
  ) -> Bool {
    if allowEmpty && rest.isEmpty {
      return true
    }
    if rest.hasPrefix(": unknown kind \"\"") {
      return true
    }
    return allowOrgSeq
      && rest.hasPrefix(" (seq ")
      && !rest.contains("unverified unknown kind")
      && rest.contains(": unknown kind \"\"")
  }

  private static func matchesDeviceRosterUpgrade(_ line: Substring) -> Bool {
    if let rest = matchRosterMarker(
      line,
      marker: deviceRosterUnknownSentinel,
      forbiddenPrefixes: ["deviceroster: "]
    ) {
      return isUnknownKindSuffix(rest, allowEmpty: true, allowOrgSeq: false)
    }
    if let rest = matchRosterMarker(
      line,
      marker: "deviceroster: invalid entry",
      forbiddenPrefixes: ["deviceroster: "]
    ) {
      return isUnknownKindSuffix(rest, allowEmpty: false, allowOrgSeq: false)
    }
    return false
  }

  private static func matchesOrgRosterUpgrade(_ line: Substring) -> Bool {
    if let rest = matchRosterMarker(
      line,
      marker: orgRosterUnknownSentinel,
      forbiddenPrefixes: ["orgroster: ", "deviceroster: "]
    ) {
      return isUnknownKindSuffix(rest, allowEmpty: true, allowOrgSeq: true)
    }
    if let rest = matchRosterMarker(
      line,
      marker: "orgroster: invalid entry",
      forbiddenPrefixes: ["orgroster: ", "deviceroster: "]
    ) {
      return isUnknownKindSuffix(rest, allowEmpty: false, allowOrgSeq: true)
    }
    return false
  }

  public static func rosterUpgradeMessage(for message: String) -> String? {
    guard !message.isEmpty else { return nil }
    let normalized = stripQuotedLiterals(message).replacingOccurrences(of: "\r\n", with: "\n")
    for rawLine in normalized.split(separator: "\n", omittingEmptySubsequences: false) {
      let lower = Substring(rawLine.lowercased())
      if matchesDeviceRosterUpgrade(lower) {
        return "Upgrade Bossanova on this machine: your device roster uses a newer format. Update Bossanova and restart the daemon."
      }
      if matchesOrgRosterUpgrade(lower) {
        return "Upgrade Bossanova on this machine: your organization roster uses a newer format. Update Bossanova and restart the daemon."
      }
    }
    return nil
  }

  public static func mapDeviceJoinError(_ error: ConnectError, duringBegin: Bool = false) -> Error {
    switch error.code {
    case .alreadyExists:
      return DeviceJoinApprovalError.handledByAnotherDevice
    case .deadlineExceeded where duringBegin:
      return BackendError(.failed, "The requesting device did not respond in time. Keep it open and try again.")
    case .failedPrecondition:
      let rawMessage = error.message ?? ""
      if let upgrade = Self.rosterUpgradeMessage(for: rawMessage) {
        return BackendError(.failed, upgrade)
      }
      let message = rawMessage.lowercased()
      if message.contains("compare codes before confirming") {
        return DeviceJoinApprovalError.notBegun
      }
      if message.contains("step is out of order")
        || message.contains("already committed")
        || message.contains("already claimed")
        || message.contains("already handled")
        || message.contains("another device")
      {
        return DeviceJoinApprovalError.handledByAnotherDevice
      }
      return Self.map(error)
    default:
      return Self.map(error)
    }
  }

  private func deviceJoinCall<T>(_ response: ResponseMessage<T>, duringBegin: Bool = false) throws -> T {
    switch response.result {
    case .success(let message): return message
    case .failure(let error): throw Self.mapDeviceJoinError(error, duringBegin: duringBegin)
    }
  }
}
