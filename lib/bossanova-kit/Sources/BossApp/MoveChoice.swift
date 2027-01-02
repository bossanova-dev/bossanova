import BossClient
import BossCore
import Foundation
import Observation

/// Which computer a session is to go on at, and whether that one can take it.
@MainActor @Observable public final class MoveChoice {
  public static let title = "Move to another computer"

  /// A session without a branch works in the project's own folder, whose files don't go along.
  public var explanation: String {
    session.branchName.isEmpty
      ? "Its agents stop for a moment and go on there, with their chats. What they changed in the project’s folder and did not push stays here. Programs they started stop."
      : "Its agents stop for a moment and go on there, with their chats and uncommitted changes. Programs they started stop."
  }

  private enum Answer: Equatable { case canMove, refused(String) }

  @ObservationIgnored private let session: Session
  @ObservationIgnored private let model: AppModel
  private var chosen = ""
  private var answers: [String: Answer] = [:]
  private var failure = ""
  public private(set) var isStarting = false

  public init(_ session: Session, model: AppModel) { (self.session, self.model) = (session, model) }

  /// Every other computer of the person's, the ones that are online first.
  public func computers(_ connected: [Machine], offline: [Machine]) -> [Machine] {
    let on = connected.filter { $0.isOnline && $0.id != session.daemonID }
    let known = Set(on.map(\.id) + [session.daemonID])
    let off = (connected.filter { !$0.isOnline } + offline).filter { !known.contains($0.id) }
    return on + off.reduce(into: []) { all, m in if !all.contains(where: { $0.id == m.id }) { all.append(m) } }
  }

  public static func name(_ m: Machine) -> String { m.isOnline ? m.hostname : "\(m.hostname), offline" }

  public func target(among computers: [Machine]) -> Machine? {
    let online = computers.filter(\.isOnline)
    return online.first { $0.id == chosen } ?? online.first
  }

  public func choose(_ id: String) { (chosen, failure) = (id, "") }

  /// What stands in the way, or that the computer is still being asked; nil once it can take it.
  public func note(to target: Machine?) -> String? {
    guard let target else { return "None of your other computers is online." }
    if !failure.isEmpty { return failure }
    switch answers[target.id] {
    case nil: return "Asking \(target.hostname)…"
    case .refused(let why): return why
    case .canMove: return nil
    }
  }

  public func canStart(to target: Machine?) -> Bool { !isStarting && note(to: target) == nil }

  public func check(_ target: Machine?) async {
    guard let target else { return }
    answers[target.id] = nil
    do {
      let refusal = try await model.router.current.moveRefusal(session, to: target.id)
      answers[target.id] = refusal.map(Answer.refused) ?? .canMove
    } catch where !Task.isCancelled {
      answers[target.id] = .refused(error.localizedDescription)
    } catch {}
  }

  /// Whether the move started.
  public func start(to target: Machine?) async -> Bool {
    guard let target, canStart(to: target) else { return false }
    isStarting = true
    defer { isStarting = false }
    do {
      try await model.move(session, to: target)
      return true
    } catch {
      failure = error.localizedDescription
      return false
    }
  }
}
