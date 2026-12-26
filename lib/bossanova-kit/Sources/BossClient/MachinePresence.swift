import BossCore
import Foundation
import Synchronization

/// What the cloud's session and machine reads have answered, kept to tell an offline machine from
/// one that has not been heard about yet. It reads only the registered machines itself, once, and
/// again only when the connected machines change.
final class MachinePresence: Sendable {
  struct Connected: Sendable, Equatable {
    /// Every listed machine, and those of them still connecting.
    var ids: Set<String>
    var connecting: Set<String>
    var at: Date
  }

  enum Answer: Sendable, Equatable {
    case unanswered
    /// The read failed, or left an organization out, whose machines would read as missing.
    case unreadable
    case answered(Connected)
  }

  private struct Registered {
    /// The connected machines it was read beside; nil when they could not be read.
    var readBeside: Set<String>?
    /// Nil when the read failed.
    var machines: [Machine]?
  }

  private struct State {
    var connected = Answer.unanswered
    var serving: Set<String> = []
    var hasSessions = false
    /// When the sessions last went from some to none: a machine's sessions can go before the
    /// machine list drops it, so nothing is settled until that list has answered since.
    var emptiedAt: Date?
    var absences = AbsenceHistory()
    var registered: Registered?
  }

  private let state = Mutex(State())

  func heard(sessions daemonIDs: [String], at: Date) {
    state.withLock { s in
      if daemonIDs.isEmpty, s.hasSessions { s.emptiedAt = at }
      if !daemonIDs.isEmpty { s.emptiedAt = nil }
      s.hasSessions = !daemonIDs.isEmpty
      s.serving = Set(daemonIDs)
    }
  }

  func heard(machines answer: Answer) {
    state.withLock { $0.connected = answer }
  }

  /// Reads the registered machines again at the next telling.
  func forgetRegistered() {
    state.withLock { $0.registered = nil }
  }

  /// `registered` reads the caller's registered machines that are not parked.
  func tell(isListFailing: Bool, registered read: () async throws -> [Machine]) async -> OfflineMachines {
    let (answer, cached) = state.withLock { (isListFailing ? .unreadable : $0.connected, $0.registered) }
    guard answer != .unanswered else { return OfflineMachines() }
    let ids: Set<String>? = if case .answered(let connected) = answer { connected.ids } else { nil }
    var registered = cached
    if registered == nil || (ids != nil && registered?.readBeside != ids) {
      registered = Registered(readBeside: ids, machines: try? await read())
      state.withLock { $0.registered = registered }
    }
    return state.withLock { s in
      let machines = registered?.machines ?? []
      var told = OfflineMachines(facts: .known, hasListedSessions: s.hasSessions)
      guard case .answered(let connected) = answer else {
        _ = s.absences.confirmed([], answeredAt: .distantPast)
        if !machines.isEmpty { told.facts = .unknown }
        return told
      }
      told.isAnyConnected = !connected.ids.isEmpty
      let missing = machines.filter { !connected.ids.contains($0.id) && !s.serving.contains($0.id) }
      let confirmed = s.absences.confirmed(missing.map(\.id), answeredAt: connected.at)
      told.machines = OfflineMachines(machines: missing.filter { confirmed.contains($0.id) }).machines
      let isBehind = s.emptiedAt.map { connected.at <= $0 } ?? false
      let isConnecting = machines.contains { connected.connecting.contains($0.id) }
      if !machines.isEmpty, isBehind || isConnecting || confirmed.count < missing.count { told.facts = .unknown }
      return told
    }
  }
}
