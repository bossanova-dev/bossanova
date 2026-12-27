import Foundation

/// What deleting the signed-in account would do, and what stands in its way, as the cloud answers it.
public struct AccountDeletion: Sendable, Equatable {
  public struct Team: Sendable, Equatable, Identifiable {
    public let id: String
    public let name: String

    public init(id: String, name: String) {
      self.id = id
      self.name = name
    }
  }

  public struct Effect: Sendable, Equatable, Identifiable {
    public let title: String
    public let detail: String
    public var id: String { title }
  }

  public let email: String
  /// Teams with other members and no other owner, which have to get one first.
  public let needingOwner: [Team]
  public let leaving: [Team]
  public let deleting: [Team]
  public let hasPlan: Bool
  /// Teams the person leaves whose plan ends, because they pay for it.
  public let losingPlan: [Team]

  public init(email: String, needingOwner: [Team] = [], leaving: [Team] = [], deleting: [Team] = [], hasPlan: Bool = false, losingPlan: [Team] = []) {
    self.email = email
    self.needingOwner = needingOwner
    self.leaving = leaving
    self.deleting = deleting
    self.hasPlan = hasPlan
    self.losingPlan = losingPlan
  }

  /// What happens, in the order it matters to the person.
  public var effects: [Effect] {
    var all = [Effect(title: "Your profile, views and devices are deleted", detail: "Along with your schedules, review pages and everything else held under \(email).")]
    if hasPlan { all.append(Effect(title: "Your plan ends now", detail: "It isn’t charged again. The time left isn’t refunded.")) }
    if !deleting.isEmpty { all.append(Effect(title: "\(names(deleting)) \(deleting.count == 1 ? "is" : "are") deleted", detail: "Nobody else is in \(deleting.count == 1 ? "it" : "them").")) }
    if !leaving.isEmpty { all.append(Effect(title: "You leave \(names(leaving))", detail: "\(leaving.count == 1 ? "It carries" : "They carry") on without you. Triggers and webhooks you made there stop.")) }
    if !losingPlan.isEmpty { all.append(Effect(title: "The plan you pay for in \(names(losingPlan)) ends", detail: "Another owner can start a new one.")) }
    all.append(Effect(title: "Your computers are signed out", detail: "Your sessions, agents and code stay on them."))
    return all
  }

  private func names(_ teams: [Team]) -> String { teams.map(\.name).formatted(.list(type: .and).locale(Locale(identifier: "en"))) }
}
