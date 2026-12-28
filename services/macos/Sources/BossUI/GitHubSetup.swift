import BossApp
import BossCore
import Foundation
import SwiftUI

extension AgentShelf {
  /// GitHub's own program, which agents open pull requests with. It is set up as an agent is.
  nonisolated static let github = Agent(
    id: "github", label: "GitHub", maker: "GitHub", program: "gh", installer: "https://api.github.com/repos/cli/cli/releases/latest",
    site: "https://cli.github.com", needs: "It’s free")

  var isGitHubReady: Bool { states?[Self.github.id] == .ready }

  func lookForGitHub() async {
    var state = State.missing
    if let gh = find(Self.github.program) {
      state = (try? await tools.run(gh, ["auth", "status", "--hostname", "github.com"])) == nil ? .signedOut : .ready
    }
    set(state, for: Self.github)
  }

  private struct Release: Decodable {
    struct Asset: Decodable {
      let name: String
      let browser_download_url: URL
    }
    let assets: [Asset]
  }

  /// Puts GitHub's signed program in the app's own folder, last on bossd's PATH, so that one the
  /// person installs later is the one that runs.
  nonisolated static func installGitHub(_ tools: MacTools) async throws {
    let offline = MacTools.Failure(words: "GitHub didn’t answer. Check your connection and try again.")
    #if arch(arm64)
      let suffix = "_macOS_arm64.zip"
    #else
      let suffix = "_macOS_amd64.zip"
    #endif
    guard let latest = URL(string: github.installer), let (data, _) = try? await URLSession.shared.data(from: latest),
      let release = try? JSONDecoder().decode(Release.self, from: data), let asset = release.assets.first(where: { $0.name.hasSuffix(suffix) }),
      let (zip, _) = try? await URLSession.shared.download(from: asset.browser_download_url)
    else { throw offline }
    let files = FileManager.default
    let work = files.temporaryDirectory.appending(path: "bossanova-gh-\(UUID().uuidString)")
    defer {
      try? files.removeItem(at: work)
      try? files.removeItem(at: zip)
    }
    try files.createDirectory(at: work, withIntermediateDirectories: true)
    try await tools.run("/usr/bin/ditto", ["-xk", zip.path, work.path])
    let program = work.appending(path: asset.name.replacing(/\.zip$/, with: "")).appending(path: "bin/gh")
    let signedByGitHub = "=anchor apple generic and certificate leaf[subject.OU] = \"VEKTX9H2N7\""
    guard (try? await tools.run("/usr/bin/codesign", ["--verify", "--strict", "-R", signedByGitHub, program.path])) != nil else {
      throw MacTools.Failure(words: "What GitHub sent isn’t signed by GitHub, so it wasn’t installed. Try again.")
    }
    try files.createDirectory(atPath: tools.appFolder, withIntermediateDirectories: true)
    let place = URL(fileURLWithPath: tools.appFolder).appending(path: "gh")
    try? files.removeItem(at: place)
    try files.moveItem(at: program, to: place)
  }
}

/// Connecting GitHub, which waits until there is something to open a pull request from: a card at
/// the foot of the sidebar after the first session, gone once connected or dismissed.
struct ConnectGitHubRow: View {
  let model: AppModel
  let hasSessions: Bool
  @AppStorage("connectGitHub.dismissed") var isDismissed = false
  @State var shelf: AgentShelf
  @State var isOpen = false

  init(model: AppModel, hasSessions: Bool, shelf: AgentShelf? = nil) {
    (self.model, self.hasSessions) = (model, hasSessions)
    _shelf = State(initialValue: shelf ?? AgentShelf { model.thisMacBackend })
  }

  /// Only the app that runs this Mac's service can look at this Mac's programs.
  var isAsked: Bool { model.runBoss != nil && hasSessions && !isDismissed }

  var body: some View {
    Group {
      if !isDismissed, hasSessions || isOpen, let state = shelf.states?[AgentShelf.github.id], state != .ready || isOpen {
        let shape = RoundedRectangle(cornerRadius: Scale.rGroup)
        HStack(alignment: .top, spacing: Scale.sp8) {
          Image(web: .github, size: Scale.iconMd).foregroundStyle(Palette.title).padding(.top, Scale.sp1)
          VStack(alignment: .leading, spacing: Scale.sp8) {
            Text("Connect GitHub so your agents can open pull requests")
              .font(.system(size: Scale.fsSmall))
              .foregroundStyle(Palette.title)
              .fixedSize(horizontal: false, vertical: true)
            Button("Connect") { isOpen = true }.pillButton(.accent, small: true)
          }
          Spacer(minLength: 0)
          Button { isDismissed = true } label: { Image(web: .x, size: Scale.iconSm).foregroundStyle(Palette.secondary) }
            .buttonStyle(.plain)
            .help("Not now. It stays in Settings, under Computers.")
            .accessibilityLabel("Dismiss")
        }
        .padding(Scale.sp12)
        .background(shape.fill(Palette.card).shadow(color: Palette.cardShadow, radius: 1, y: 0.5))
        .overlay(shape.strokeBorder(Token.ring, lineWidth: Scale.strokeHair))
        .padding(.horizontal, Scale.sp10)
        .padding(.vertical, Scale.sp10)
        .background(Palette.sidebar)
      }
    }
    .task(id: isAsked) { if isAsked { await shelf.lookForGitHub() } }
    .tokenSheet(isPresented: $isOpen) { ConnectGitHubSheet(shelf: shelf) }
  }
}

/// The same in Settings, where it always is.
struct GitHubSettingsRow: View {
  let model: AppModel
  @State var shelf: AgentShelf
  @State var isOpen = false

  init(model: AppModel) {
    self.model = model
    _shelf = State(initialValue: AgentShelf { model.thisMacBackend })
  }

  var body: some View {
    SettingsRow("GitHub", description: "Lets the agents on this Mac open pull requests") {
      switch shelf.states?[AgentShelf.github.id] {
      case nil: ProgressView().controlSize(.small)
      case .ready: StatusDot(text: "Connected", intent: .success)
      default: Button("Connect") { isOpen = true }.pillButton(.accent, small: true)
      }
    }
    .task { await shelf.lookForGitHub() }
    .tokenSheet(isPresented: $isOpen) { ConnectGitHubSheet(shelf: shelf) }
  }
}

struct ConnectGitHubSheet: View {
  let shelf: AgentShelf
  /// The person has just pressed Connect, so nothing more is asked before it starts.
  var startsNow = true
  @Environment(\.dismiss) var dismiss

  var body: some View {
    VStack(spacing: Scale.sp20) {
      FirstRunHeading(
        title: shelf.isGitHubReady ? "GitHub is connected" : "Connect GitHub",
        detail: shelf.isGitHubReady ? "Your agents can open pull requests as you." : "Your agents open pull requests as you. You sign in on GitHub’s own page.")
      AgentCard(agent: AgentShelf.github, shelf: shelf)
      Button(shelf.isGitHubReady ? "Done" : "Not Now") { dismiss() }
        .pillButton(shelf.isGitHubReady ? .accent : .plain)
        .keyboardShortcut(shelf.isGitHubReady ? .defaultAction : .cancelAction)
    }
    .padding(Scale.sp32)
    // The sheet grows with its steps; without this they are squeezed into its first height.
    .fixedSize(horizontal: false, vertical: true)
    .frame(width: 520)
    .onAppear {
      let state = shelf.states?[AgentShelf.github.id]
      if startsNow, state == .missing || state == .signedOut { shelf.setUp(AgentShelf.github) }
    }
    .onDisappear { shelf.stopSigningIn() }
  }
}
