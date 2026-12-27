import BossClient
import BossCore
import Foundation

extension AppModel {
  /// Keeps a working session's last step up to date for as long as the task runs, which is while its
  /// row is on screen. A read that fails leaves the step already shown, whose age still tells.
  public func followLastStep(of sessionID: String, every interval: Duration = .seconds(20)) async {
    guard capabilities.contains(.machineContent) else { return }
    while !Task.isCancelled {
      if let step = try? await readLastStep(of: sessionID), lastSteps[sessionID] != step { lastSteps[sessionID] = step }
      try? await Task.sleep(for: interval)
    }
  }

  func readLastStep(of sessionID: String) async throws -> AgentStep? {
    let backend = router.current
    for try await list in backend.chats(sessionID: sessionID) {
      guard let chat = list.newestWorking else { return nil }
      return try await backend.transcript(sessionID: sessionID, chatID: chat.id, limit: Transcript.stepReadLimit).lastStep
    }
    return nil
  }
}
