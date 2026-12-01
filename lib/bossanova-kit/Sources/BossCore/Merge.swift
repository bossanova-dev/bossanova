import Foundation

/// The operator merge for a session waiting on review or merge, pinned to the head the person saw.
/// A REVIEW park is approved first, waiving its park codes. Mirrors the web's
/// `operatorMergeRequest`.
public struct MergeRequest: Sendable, Equatable {
  public var sessionID: String
  public var pr: Int?
  public var expectedHeadSHA: String
  public var shouldApprove: Bool
  public var waives: [String]

  public init(sessionID: String, pr: Int?, expectedHeadSHA: String, shouldApprove: Bool, waives: [String]) {
    self.sessionID = sessionID
    self.pr = pr
    self.expectedHeadSHA = expectedHeadSHA
    self.shouldApprove = shouldApprove
    self.waives = waives
  }

  public init(_ s: Session) {
    // A session from a server that predates verify_park carries the park in its attention.
    let review = (s.verifyParkKind == .unspecified ? s.attention.kind : s.verifyParkKind) == .review
    self.init(
      sessionID: s.id, pr: s.prNumber, expectedHeadSHA: s.prHeadSHA, shouldApprove: review,
      waives: review ? s.verifyParkCodes : [])
  }
}

/// What an answered merge says: merged (and what became of its ticket), or the approval it
/// refused. Mirrors the web's `mergeAnswer`.
public struct MergeOutcome: Sendable, Equatable {
  public var isMerged: Bool
  public var text: String

  public init(
    pr: Int?, isMerged: Bool, refusal: String = "", refusalDetail: String = "", trackerWrites: String = "",
    trackerTicket: String = ""
  ) {
    self.isMerged = isMerged
    let name = pr.map { "PR #\($0)" } ?? "the PR"
    guard isMerged else {
      if refusal == "head-moved" {
        text = "\(name.prefix(1).uppercased() + name.dropFirst()) changed since you opened it, so nothing was merged"
        return
      }
      let why = Self.refusals[refusal] ?? "nothing was merged"
      let read = refusalDetail.isEmpty ? "" : " (\(refusalDetail))"
      text = "Couldn't merge \(name): \(why)\(read)"
      return
    }
    let merged = "Merged \(name)"
    switch trackerWrites {
    case "ok", "none": text = merged
    case "pending": text = "\(merged); the ticket update is running"
    case "retrying": text = "\(merged); the ticket update will be retried"
    case "permanent":
      text = trackerTicket.isEmpty
        ? "\(merged), but its ticket could not be moved"
        : "\(merged), but its ticket \(trackerTicket) could not be moved"
    default: text = "\(merged); its ticket was not updated"
    }
  }

  static let refusals: [String: String] = [
    "no-standing-park": "nothing on the PR's latest commit is waiting for a person",
    "head-moved": "the PR changed since you opened it, so nothing was merged",
    "park-changed": "what needs your sign-off changed since you opened it, so nothing was merged",
    "approval-record-failed": "your approval could not be recorded on the PR, so nothing was merged",
    "approval-superseded": "a later decision on this commit replaced your approval, so nothing was merged",
    "approval-unconfirmed": "whether your approval was recorded could not be confirmed, so nothing was merged",
    "approver-not-writer":
      "the GitHub account boss uses cannot write to the repository, so its approval would not count",
    "approver-unreadable": "whether the GitHub account boss uses can write to the repository could not be read",
    "comments-unreadable": "the PR's comments could not be read, so an earlier decision cannot be ruled out",
    "park-codes-unknown": "the PR is waiting on an issue this version of boss does not recognise",
    "trial-park":
      "the PR is parked by a trial-policy verify run, which nothing approves; once its trial session is archived, verify judges it under base policy",
    "approval-required":
      "the repository requires an approving review on GitHub, which a boss approval cannot stand in for, so nothing was merged",
    "pr-not-open": "the PR is not open",
    "pr-unreadable": "the PR could not be read",
    "status-unreadable": "the PR's verify status could not be read",
    "head-unreadable": "the PR's latest commit could not be read",
    "pr-comment-failed": "the PR comment could not be posted",
  ]
}
