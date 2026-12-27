import AppKit
import BossClient
import BossCore
import Foundation
import Observation

/// Which of the listed repositories the first run sets up on this Mac, and how each one went.
/// Every repository this Mac lacks starts chosen.
@MainActor
@Observable
final class RepoSetup {
  enum Progress: Equatable {
    case working, done
    case failed(String)
  }

  /// Origins this Mac's daemon already has.
  var onThisMac: Set<String> = []
  /// Origins the user unticked.
  var unchosen: Set<String> = []
  var progress: [String: Progress] = [:]
  var isRunning = false
  @ObservationIgnored let home: String

  init(home: String = FileManager.default.homeDirectoryForCurrentUser.path) {
    self.home = home
  }

  /// Asks for a folder already on this Mac; nil when the person backs out.
  static func pickFolder() -> URL? {
    let panel = NSOpenPanel()
    panel.canChooseDirectories = true
    panel.canChooseFiles = false
    panel.allowsMultipleSelection = false
    panel.prompt = "Add"
    panel.message = "Choose a project folder to run sessions in."
    return panel.runModal() == .OK ? panel.url : nil
  }

  func isChosen(_ r: Repository) -> Bool { !unchosen.contains(r.id) }

  func toggle(_ r: Repository) {
    if unchosen.contains(r.id) { unchosen.remove(r.id) } else { unchosen.insert(r.id) }
  }

  /// The chosen repositories this Mac does not have yet.
  func pending(_ repos: [Repository]) -> [Repository] {
    repos.filter { !onThisMac.contains($0.id) && !unchosen.contains($0.id) }
  }

  /// Where a repository clones to: `~/Code/<name>`, where `boss repo add` clones by default.
  func path(for r: Repository) -> String {
    let name = (r.id as NSString).lastPathComponent
    return (home as NSString).appendingPathComponent("Code/\(name.isEmpty ? r.displayName : name)")
  }

  func loadThisMac(_ mac: any BossBackend) async {
    if let repos = try? await mac.repositories() { onThisMac = Set(repos.map(\.id)) }
  }

  /// Clones and registers each pending repository in turn; returns whether every one landed.
  func run(_ repos: [Repository], on mac: any BossBackend) async -> Bool {
    isRunning = true
    defer { isRunning = false }
    var landed = true
    for r in pending(repos) {
      progress[r.id] = .working
      do {
        _ = try await mac.cloneRepository(r, to: path(for: r))
        progress[r.id] = .done
        onThisMac.insert(r.id)
      } catch {
        progress[r.id] = .failed(error.localizedDescription)
        landed = false
      }
    }
    return landed
  }
}
