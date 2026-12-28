import BossCore
import Sharing

extension AppModel {
  /// How the session's services stand, with a start or stop asked for here ahead of the session.
  public func serveStatus(_ s: Session) -> ServeStatus {
    if let on = serving[s.id] { return on ? .starting : .stopping }
    if s.isServeRunning { return .running }
    return s.serveError.isEmpty ? .stopped : .failed
  }

  /// Why the services can't be started or stopped now; their links still open.
  public func serveBlock(_ s: Session) -> String? {
    if s.archivedAt != nil { return "This session is archived" }
    return serving[s.id] == nil ? nil : serveStatus(s).label
  }

  /// Starts or stops the session's services. It counts as under way until the session list says so,
  /// as a cloud list follows its computer by a moment.
  public func setServing(_ s: Session, _ on: Bool) {
    guard serving[s.id] == nil else { return }
    let backend = router.current
    serving[s.id] = on
    Task {
      do {
        try await backend.setServing(sessionID: s.id, on: on)
        for _ in 0..<10 {
          await refreshSessions()
          let now = SharedReader(.sessions).wrappedValue.sessions.first { $0.id == s.id }
          guard let now, now.isServeRunning != on, !on || now.serveError.isEmpty else { break }
          try? await Task.sleep(for: .milliseconds(500))
        }
      } catch {
        banner = Banner(text: error.localizedDescription, isError: true)
      }
      serving[s.id] = nil
    }
  }
}
