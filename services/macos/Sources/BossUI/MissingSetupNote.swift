import BossApp
import BossCore
import Sharing
import SwiftUI

/// What a new session or schedule still needs before it can be made: a repository, or a computer
/// that is on.
enum MissingSetup: Equatable {
  case repository
  case computer(String)

  /// Nil until the lists are read, so that nothing is called missing too soon.
  static func session(repositories: [Repository], repository: Repository?, machines: [Machine], isRead: Bool) -> MissingSetup? {
    guard isRead else { return nil }
    guard let repository else { return repositories.isEmpty ? .repository : nil }
    let has = machines.filter { repository.machineRepoIDs[$0.id] != nil }
    if has.contains(where: \.isOnline) || repository.machineRepoIDs.isEmpty && machines.contains(where: \.isOnline) { return nil }
    let names = has.map(\.hostname).sorted().joined(separator: " or ")
    return .computer("No computer with \(repository.displayName) is online. Open Bossanova on \(names.isEmpty ? "one of them" : names), then come back.")
  }

  /// A schedule picks its computer first, and `machine` is the one picked.
  static func schedule(repositories: [Repository], machine: String, machines: [Machine], isRead: Bool) -> MissingSetup? {
    guard isRead else { return nil }
    if repositories.isEmpty { return .repository }
    if !machines.contains(where: \.isOnline) { return .computer("No computer is online. Open Bossanova on the one that should run this, then come back.") }
    guard let picked = machines.first(where: { $0.id == machine }), !repositories.contains(where: { $0.machineRepoIDs[machine] != nil }) else { return nil }
    return .computer("\(picked.hostname) has no repository yet. Add one there, or pick another computer.")
  }
}

/// Says what is missing, with the button that adds a repository to this Mac.
struct MissingSetupNote: View {
  let missing: MissingSetup
  /// What needs the repository: "A session" or "A schedule".
  let subject: String
  let model: AppModel
  @SharedReader(.repositories) var repositories
  @State var isAdding = false

  var words: String {
    switch missing {
    case .repository where model.isCloudOnly:
      "\(subject) works on a repository. Add one in Bossanova on the computer that runs your agents."
    case .repository: "\(subject) works on a repository, so add one first."
    case .computer(let words): words
    }
  }

  var body: some View {
    HStack(spacing: Scale.sp12) {
      Text(words)
        .font(.system(size: Scale.fsSmall))
        .foregroundStyle(Palette.secondary)
        .fixedSize(horizontal: false, vertical: true)
      if missing == .repository, !model.isCloudOnly {
        Button("Add repository") { isAdding = true }.pillButton(.accent, small: true)
      }
    }
    .tokenSheet(isPresented: $isAdding) {
      AddRepositorySheet(mac: model.thisMacBackend, known: repositories) { try? await $repositories.load() }
    }
  }
}
