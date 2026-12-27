/// Why a message did not reach the agent, in the web's words
/// (`services/web/src/features/chat/lib/undeliveredReason.ts`). bossd's own text ends with a dump of
/// the terminal's screen, which is for the logs.
public enum UndeliveredReason {
  private static let reasons = [
    (
      cause: "worktree directory missing",
      text:
        "This session’s worktree is gone, so its agent can’t start. Archiving a session removes its worktree. Restore the session with boss trash restore, then retry."
    ),
    (
      cause: "(delivery state: blocked by modal)",
      text: "The agent is waiting on a prompt in its terminal. Answer it there, then send again."
    ),
    (
      cause: "(delivery state: composer occupied)",
      text: "The agent’s terminal already holds text nobody has sent. Send or clear it there, then send again."
    ),
  ]

  /// Whether `error` says the agent got nothing, however the relay coded it: the machine typed
  /// nothing the agent took, or bosso had no connection to pass the message on.
  public static func isCertain(_ error: String) -> Bool {
    error.contains("DELIVERY_NOT_SUBMITTED") || isMachineNotConnected(error) || reasons.contains { error.contains($0.cause) }
  }

  /// bosso's words for a machine with no stream to it (`Registry.SendCommand` in
  /// `services/bosso/internal/stream/registry.go`).
  static func isMachineNotConnected(_ error: String) -> Bool {
    error.contains("daemon \"") && error.contains("\" not connected")
  }

  public static func text(_ error: String) -> String {
    reasons.first { error.contains($0.cause) }?.text ?? error
  }
}
