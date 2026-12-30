import Foundation

// Looking after pull requests that were opened without Bossanova. The words are the web's
// (sessions/lib/lookAfter.ts and RepoLookAfterSection.tsx).

/// How a computer looks after the open pull requests of a repository that no session made.
public struct LookAfter: Sendable, Equatable, Codable {
  public enum Choice: String, Sendable, Codable { case unanswered, none, all, chosen }

  public var choice: Choice
  public var chosenNumbers: [Int]
  /// Fix failing checks and conflicts, which pushes to the pull request's branch.
  public var shouldFix: Bool
  public var shouldReview: Bool
  public var includesDrafts: Bool
  public var reviewsTeammates: Bool
  /// How many of the person's pull requests nothing looks after yet.
  public var waitingCount: Int

  public init(
    choice: Choice = .unanswered, chosenNumbers: [Int] = [], shouldFix: Bool = true, shouldReview: Bool = true, includesDrafts: Bool = false,
    reviewsTeammates: Bool = false, waitingCount: Int = 0
  ) {
    self.choice = choice
    self.chosenNumbers = chosenNumbers
    self.shouldFix = shouldFix
    self.shouldReview = shouldReview
    self.includesDrafts = includesDrafts
    self.reviewsTeammates = reviewsTeammates
    self.waitingCount = waitingCount
  }

  public static let sectionNote =
    "After a push by you or another tool it waits 10 minutes, so two agents never work on one branch. It never merges these pull requests by itself."

  public static let draftOptions: [(value: Bool, label: String)] = [(false, "Leave alone"), (true, "Fix checks and conflicts")]

  public var isOn: Bool {
    get { choice == .all || choice == .chosen }
    set { (choice, chosenNumbers) = (newValue ? .all : .none, []) }
  }

  public var which: String {
    choice == .chosen
      ? "Only the ones you chose: \(chosenNumbers.map { "#\($0)" }.joined(separator: ", "))." : "Any you open, whichever tool made them."
  }
  public var canReviewTeammates: Bool { isOn && choice != .chosen && shouldReview }
}

/// The offer to look after the pull requests that wait in one repository. An answer on any of the
/// person's computers counts for all of them.
public struct LookAfterOffer: Sendable, Equatable, Identifiable {
  public var repository: Repository
  /// The person's computers with the repository, the one that knows of the most first.
  public var machineIDs: [String]
  public var count: Int

  public var id: String { "look-after:\(repository.id)" }
  public var title: String { "You have \(count) open pull \(count == 1 ? "request" : "requests") in \(repository.displayName)" }
  public static let words =
    "Bossanova can fix failing checks and conflicts on them, and write a review page for each. Keep using the tool you made them with."
  public static let choosingWords = "Only these, and none you open later. You can change it in the repository’s settings."

  /// What to say once it is answered.
  public static func said(_ choice: LookAfter.Choice) -> String {
    switch choice {
    case .all: "Looking after them. They appear here one by one."
    case .chosen: "Looking after the ones you chose. They appear here one by one."
    case .none, .unanswered: "You can turn it on later in the repository’s settings."
    }
  }

  /// Which computers take the answer: every one, so that whichever is awake looks after them, but
  /// chosen pull requests only one, or two would each start on the same.
  public func answering(_ choice: LookAfter.Choice) -> [String] { choice == .chosen ? Array(machineIDs.prefix(1)) : machineIDs }

  /// The offers to make, by repository name.
  public static func all(_ repositories: [Repository], on machines: [Machine]) -> [LookAfterOffer] {
    let own = Set(machines.map(\.id))
    return repositories.compactMap { repo -> LookAfterOffer? in
      let copies = repo.lookAfter.filter { own.contains($0.key) }.sorted { ($1.value.waitingCount, $0.key) < ($0.value.waitingCount, $1.key) }
      guard let most = copies.first?.value.waitingCount, most > 0, copies.allSatisfy({ $0.value.choice == .unanswered }) else { return nil }
      return LookAfterOffer(repository: repo, machineIDs: copies.map(\.key), count: most)
    }
    .sorted { $0.repository.displayName.localizedStandardCompare($1.repository.displayName) == .orderedAscending }
  }
}
