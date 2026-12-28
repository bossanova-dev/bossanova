import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// The projects already on this Mac, the most used first, each one click from its first task.
struct FirstRunProject: View {
  let run: FirstRun
  @SharedReader(.repositories) var repositories
  @Dependency(\.date) var date
  @State var showsAll = false
  @State var isNaming = false
  @State var name = ""
  @FocusState var isTyping: Bool

  static let few = 5

  struct Row: Identifiable {
    let source: FirstRun.Source
    let name: String
    let detail: String
    var agent: String?
    var id: String { source.id }
  }

  /// What was found, then what only the person's other computers have.
  var rows: [Row] {
    let found = run.found ?? []
    let names = Set(found.map(\.name))
    let known = run.known.filter { !names.contains($0.displayName) }
    let here = Set(run.known.map(\.id))
    return found.map { p in Row(source: .folder(p.path), name: p.name, detail: Self.detail(p, home: run.tools.home, now: date.now), agent: p.agents.first) }
      + known.map { Row(source: .known($0), name: $0.displayName, detail: "Already in Bossanova") }
      + (run.model.account?.isSignedIn == true
        ? repositories.filter { !here.contains($0.id) && !names.contains($0.displayName) }
          .map { Row(source: .remote($0), name: $0.displayName, detail: "On your other computer. Downloads to this Mac.") } : [])
  }

  static func detail(_ project: FoundProject, home: String, now: Date) -> String {
    let folder = (project.path as NSString).deletingLastPathComponent.replacing(home, with: "~", maxReplacements: 1)
    guard let used = project.lastUsed else { return folder }
    let format = RelativeDateTimeFormatter()
    format.dateTimeStyle = .named
    let day = format.localizedString(for: min(used, now), relativeTo: now)
    guard let agent = project.agents.first, let label = AgentShelf.agents.first(where: { $0.id == agent })?.label else { return "\(folder), changed \(day)" }
    return "\(label) worked here \(day)"
  }

  var body: some View {
    let rows = rows
    VStack(spacing: Scale.sp24) {
      FirstRunHeading(
        title: rows.isEmpty && run.found != nil ? "What will you work on?" : "Pick a project",
        detail: rows.isEmpty ? "Start something new, or open a folder you already have." : "These are on your Mac already. You can add more later.")
      VStack(spacing: Scale.sp8) {
        if run.found == nil {
          ProgressView().controlSize(.small).frame(height: 120)
        } else {
          let few = showsAll ? rows : Array(rows.prefix(Self.few))
          VStack(spacing: 0) {
            ForEach(few) { row in
              ProjectRow(row: row, isBusy: run.readying == row.source) { Task { await run.choose(row.source) } }
              if run.projectError?.source == row.source { trouble }
              if case .folder(let path) = row.source, run.unversioned == path { start(path) }
            }
            if rows.count > few.count {
              Button("Show \(rows.count - few.count) more") { showsAll = true }.quietLink().padding(.vertical, Scale.sp8)
            }
          }
          .padding(few.isEmpty ? 0 : Scale.sp6)
          .background { if !few.isEmpty { RoundedRectangle(cornerRadius: Scale.r2xl).fill(Token.card) } }
          .overlay { if !few.isEmpty { RoundedRectangle(cornerRadius: Scale.r2xl).strokeBorder(Token.cardRing, lineWidth: 1) } }
        }
        HStack(spacing: Scale.sp8) {
          WayIn(icon: .sparkle, title: "Start something new", detail: "A website, a game, anything", isLit: isNaming) {
            isNaming.toggle()
            isTyping = isNaming
          }
          WayIn(icon: .repo, title: "Open a folder", detail: "Choose one from your Mac") { pick() }
        }
        .fixedSize(horizontal: false, vertical: true)
        if isNaming { naming }
        if let source = run.projectError?.source, !few(rows).contains(where: { $0.source == source }) { trouble }
        if let path = run.unversioned, !few(rows).contains(where: { $0.source == .folder(path) }) { start(path) }
      }
      .frame(maxWidth: 520)
      .disabled(run.readying != nil)
      if !run.shelf.ready.isEmpty { ready }
    }
    .animation(.smooth(duration: 0.25), value: isNaming)
    .animation(.smooth(duration: 0.25), value: showsAll)
    .animation(.smooth(duration: 0.25), value: run.unversioned)
  }

  func few(_ rows: [Row]) -> [Row] { showsAll ? rows : Array(rows.prefix(Self.few)) }

  /// Which agents will do the work, and the way to add another.
  var ready: some View {
    let agents = run.shelf.ready
    return Button {
      run.showAgents()
    } label: {
      HStack(spacing: Scale.sp6) {
        ForEach(agents) { AgentMark(agent: $0.id, size: 14) }
        Text("\(agents.map(\.label).formatted(.list(type: .and))) \(agents.count == 1 ? "is" : "are") ready")
      }
    }
    .quietLink()
    .help("Add another agent")
  }

  var naming: some View {
    let create = { let path = run.newFolder(named: name); Task { await run.choose(.new(path)) } }
    return HStack(spacing: Scale.sp8) {
      TextField("Name", text: $name, prompt: Text("Give it a name"))
        .labelsHidden()
        .settingsField(width: nil, isFocused: isTyping)
        .focused($isTyping)
        .onSubmit { _ = create() }
      Button("Create") { _ = create() }.pillButton(.accent)
      if case .new = run.readying { ProgressView().controlSize(.small) }
    }
    .transition(.opacity)
  }

  var trouble: some View {
    Text(run.projectError?.words ?? "")
      .font(.system(size: Scale.fsSmall))
      .foregroundStyle(Color.bossDanger)
      .textSelection(.enabled)
      .fixedSize(horizontal: false, vertical: true)
      .frame(maxWidth: .infinity, alignment: .leading)
      .padding(.horizontal, Scale.sp12)
      .padding(.bottom, Scale.sp8)
  }

  func start(_ path: String) -> some View {
    HStack(spacing: Scale.sp12) {
      Text("“\((path as NSString).lastPathComponent)” doesn’t keep a history of its changes yet. Bossanova can start one, so any change can be undone. Your files stay as they are.")
        .foregroundStyle(Palette.body)
        .fixedSize(horizontal: false, vertical: true)
      Spacer(minLength: 0)
      Button("Start One") { Task { await run.choose(.folder(path), starting: true) } }.pillButton(.accent)
    }
    .font(.system(size: Scale.fsSmall))
    .padding(Scale.sp12)
    .transition(.opacity)
  }

  func pick() {
    guard let url = RepoSetup.pickFolder() else { return }
    Task { await run.choose(.folder(url.path)) }
  }
}

struct ProjectRow: View {
  let row: FirstRunProject.Row
  let isBusy: Bool
  let choose: () -> Void
  @State var isHovered = false

  var body: some View {
    Button(action: choose) {
      HStack(spacing: Scale.sp12) {
        if let agent = row.agent { AgentMark(agent: agent, size: 18) } else { Image(web: .repo, size: 18).foregroundStyle(Palette.secondary) }
        VStack(alignment: .leading, spacing: Scale.sp1) {
          Text(row.name).font(.system(size: Scale.fs14, weight: .medium)).foregroundStyle(Palette.title)
          Text(row.detail).font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary)
        }
        .lineLimit(1)
        .truncationMode(.middle)
        Spacer(minLength: Scale.sp8)
        if isBusy { ProgressView().controlSize(.small) } else {
          Image(web: .right, size: Scale.iconSm).foregroundStyle(Palette.secondary).opacity(isHovered ? 1 : 0)
        }
      }
      .padding(.horizontal, Scale.sp12)
      .frame(height: 50)
      .background(RoundedRectangle(cornerRadius: Scale.rLg).fill(isHovered ? Token.cardHover : .clear))
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .onHover { isHovered = $0 }
    .accessibilityLabel("\(row.name). \(row.detail)")
  }
}

/// One of the two ways to a project that isn't listed.
struct WayIn: View {
  let icon: WebIconName
  let title: String
  let detail: String
  var isLit = false
  let run: () -> Void
  @State var isHovered = false

  var body: some View {
    Button(action: run) {
      FirstRunCard(isLit: isLit || isHovered) {
        HStack(spacing: Scale.sp12) {
          Image(web: icon, size: 18).foregroundStyle(Color.bossAccent)
          VStack(alignment: .leading, spacing: Scale.sp1) {
            Text(title).font(.system(size: Scale.fs14, weight: .medium)).foregroundStyle(Palette.title)
            Text(detail).font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary)
          }
          .lineLimit(1)
        }
      }
    }
    .buttonStyle(.plain)
    .onHover { isHovered = $0 }
  }
}
