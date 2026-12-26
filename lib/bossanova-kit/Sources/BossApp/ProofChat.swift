import BossCore

/// The review page's chat as the replies pane shows it: its row once the chat list names it, else
/// a chat to start on the chosen agent. Recorded here bridges the first Send recording the chat and
/// the list naming it; once listed, the list decides, so a chat deleted later is recorded again.
public struct ProofChat: Equatable {
  public let chat: Chat
  public let isListed: Bool
  public let isRecorded: Bool

  public init(id: String, sessionID: String, listed: [Chat], isRecordedHere: Bool, agentName: String) {
    if let row = listed.first(where: { $0.id == id }) {
      chat = row
      isListed = true
      isRecorded = true
    } else {
      chat = Chat(id: id, sessionID: sessionID, title: "", agentName: agentName, status: .stopped)
      isListed = false
      isRecorded = isRecordedHere
    }
  }
}
