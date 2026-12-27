import AppKit
import BossCore
import BossUpdate
import SwiftUI

/// The row at the foot of the sidebar once an update has downloaded: its words open what is new,
/// its button puts it in place.
struct UpdateReadyRow: View {
  @Environment(AppUpdater.self) var updater: AppUpdater?
  @State var isOpen = false
  @State var isHovered = false

  var body: some View {
    if let updater, let offer = updater.ready {
      let shape = RoundedRectangle(cornerRadius: Scale.rGroup)
      HStack(spacing: Scale.sp4) {
        Button { isOpen.toggle() } label: {
          Text("Update ready")
            .font(.system(size: Scale.fsSmall, weight: .medium))
            .foregroundStyle(Palette.title)
            .lineLimit(1)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityHint("Shows what’s new")
        Button("Relaunch") { updater.relaunch() }.pillButton(.accent, small: true)
      }
      .padding(.leading, Scale.sp12)
      .padding(.trailing, Scale.sp6)
      .frame(height: 42)
      .background(shape.fill(Palette.card).shadow(color: Palette.cardShadow, radius: 1, y: 0.5))
      .overlay(shape.strokeBorder(isHovered ? Token.ringCardStrong : Token.ring, lineWidth: Scale.strokeHair))
      .onHover { isHovered = $0 }
      .menuPanel(isPresented: $isOpen) { UpdateNotes(updater: updater, offer: offer) { isOpen = false } }
      .padding(Scale.sp10)
      .background(Palette.sidebar)
    }
  }
}

/// What an update brings, and the choice to take it now.
struct UpdateNotes: View {
  let updater: AppUpdater
  let offer: UpdateOffer
  let close: () -> Void

  var body: some View {
    NotesPanel(title: "Bossanova \(offer.version)", subtitle: "You have \(updater.version)", notes: offer.notes) {
      Text("Your chats keep going while the app relaunches.").foregroundStyle(Token.menuText3)
      HStack(spacing: Scale.sp8) {
        Spacer(minLength: 0)
        Button("Later", action: close).pillButton(small: true)
        Button("Relaunch") {
          close()
          updater.relaunch()
        }
        .pillButton(.accent, small: true)
      }
      .padding(.top, Scale.sp4)
    }
  }
}

/// A version's name over its few plain lines, in the menu panel.
struct NotesPanel<Foot: View>: View {
  let title: String
  var subtitle: String?
  let notes: [String]
  @ViewBuilder let foot: Foot

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp10) {
      VStack(alignment: .leading, spacing: Scale.sp2) {
        Text(title).font(.system(size: Scale.fsRegular, weight: .semibold)).foregroundStyle(Palette.title).accessibilityAddTraits(.isHeader)
        if let subtitle { Text(subtitle).foregroundStyle(Token.menuText3) }
      }
      ForEach(notes, id: \.self) { note in
        HStack(alignment: .firstTextBaseline, spacing: Scale.sp8) {
          Text("•").foregroundStyle(Token.menuText3).accessibilityHidden(true)
          Text(note).foregroundStyle(Palette.body)
        }
      }
      foot
    }
    .font(.system(size: Scale.fsSmall))
    .fixedSize(horizontal: false, vertical: true)
    .padding(Scale.sp16)
    .frame(width: 330, alignment: .leading)
  }
}

/// The same, on the menu bar panel's top line.
struct UpdateReadyLine: View {
  @Environment(AppUpdater.self) var updater: AppUpdater?

  var body: some View {
    if let updater, updater.ready != nil {
      Text("Update ready").font(.system(size: Scale.fsSmall)).foregroundStyle(Palette.secondary)
      Button("Relaunch") { updater.relaunch() }.pillButton(small: true)
    }
  }
}

/// Bossanova › Check for Updates…, which shows the answer on the Updates page.
struct CheckForUpdatesCommand: View {
  let model: AppModel
  let updater: AppUpdater
  @Environment(\.openSettings) var openSettings

  var body: some View {
    Button("Check for Updates…") {
      updater.check()
      model.requestedSettingsPage = .updates
      openSettings()
      NSApp.activate()
    }
  }
}

/// Says once that the app is on a new version, and shows what it brought when asked.
struct UpdateAnnouncement: ViewModifier {
  let model: AppModel
  @Environment(AppUpdater.self) var updater: AppUpdater?

  func body(content: Content) -> some View {
    content
      .overlay(alignment: .bottomTrailing) {
        if let updater {
          @Bindable var updater = updater
          // Where the banner that opens it sat.
          Color.clear.frame(width: 1, height: 1)
            .menuPanel(isPresented: $updater.isWhatsNewShown, placement: .below(.trailing)) {
              NotesPanel(title: "New in \(updater.version)", notes: updater.notes) {}
            }
            .padding(Scale.sp24)
        }
      }
      .onChange(of: updater?.justUpdatedTo, initial: true) {
        guard let updater, let version = updater.justUpdatedTo else { return }
        updater.announced()
        var banner = AppModel.Banner(text: "Updated to \(version)", isError: false)
        if !updater.notes.isEmpty { banner.link = .init("What’s new") { updater.isWhatsNewShown = true } }
        model.banner = banner
      }
  }
}

/// Settings › This Mac › Updates: the version, how an update goes in, and the agents that follow.
struct UpdatesPage: View {
  @Environment(AppUpdater.self) var updater: AppUpdater?
  @State var isNotesOpen = false

  var body: some View {
    SettingsPage("Updates") {
      if let updater {
        SettingsSection("Updates") {
          status(updater)
          if updater.isRelease, updater.home == .updatable {
            SettingsRow("Install updates", description: updater.timing.note) {
              SettingsSelect(
                label: "Install updates", selection: Binding(get: { updater.timing }, set: { updater.timing = $0 }),
                options: AppUpdater.Timing.allCases.map { ($0, $0.label) })
            }
          }
          if updater.isRelease { agents(updater) }
        }
      }
    }
  }

  @ViewBuilder func status(_ u: AppUpdater) -> some View {
    let current = "Bossanova \(u.version)"
    if !u.isRelease {
      SettingsRow(current, description: "A development build, which doesn’t update itself.")
    } else if case .movable = u.home {
      SettingsRow(current, description: "It can’t update itself from where it is now.") {
        Button("Move to Applications") { AppMover.move() }.pillButton(.accent, small: true)
      }
    } else {
      switch u.phase {
      case .idle:
        TimelineView(.everyMinute) { t in
          SettingsRow(current, description: Self.checked(u.checkedAt, now: t.date)) {
            Button("Check now") { u.check() }.pillButton(small: true)
          }
        }
      case .checking: SettingsRow(current, description: "Checking for updates…")
      case .downloading(let offer, let received):
        SettingsRow(current, description: Self.progress(offer, received)) {
          ProgressView(value: Double(received), total: Double(offer.size))
            .progressViewStyle(.linear)
            .tint(Token.accent)
            .frame(width: 160)
            .accessibilityLabel("Downloading \(offer.version)")
        }
      case .ready(let offer):
        SettingsRow("Bossanova \(offer.version) is ready", description: "You have \(u.version).") {
          if !offer.notes.isEmpty {
            Button("What’s new") { isNotesOpen.toggle() }
              .pillButton(small: true)
              .menuPanel(isPresented: $isNotesOpen, placement: .below(.trailing)) { NotesPanel(title: "New in \(offer.version)", notes: offer.notes) {} }
          }
          Button("Relaunch") { u.relaunch() }.pillButton(.accent, small: true)
        }
      case .failed(let problem):
        SettingsRow(current, description: problem.message) {
          switch problem {
          case .locked: Button("Download") { NSWorkspace.shared.open(UpdateOffer.download) }.pillButton(small: true)
          case .needsSystem: EmptyView()
          default: Button("Try again") { u.check() }.pillButton(small: true)
          }
        }
      }
    }
  }

  @ViewBuilder func agents(_ u: AppUpdater) -> some View {
    let title = "Agents on this Mac"
    switch u.agents {
    case .current: SettingsRow(title, description: "Update along with the app") { StatusDot(text: "Up to date", intent: .success) }
    case .waiting(let runs):
      SettingsRow(title, description: runs == 1 ? "1 background run finishes first" : "\(runs) background runs finish first") {
        StatusDot(text: "Waiting", intent: .warning)
      }
    case .updating: SettingsRow(title, description: "Update along with the app") { StatusDot(text: "Updating…", intent: .info) }
    case .failed:
      SettingsRow(title, description: "The update didn’t finish. Your agents keep running on the version before.") {
        Button("Try again") { u.retryAgents() }.pillButton(small: true)
      }
    }
  }

  static func checked(_ at: Date?, now: Date) -> String {
    guard let at else { return "Not checked yet." }
    let minutes = Int(now.timeIntervalSince(at) / 60)
    let ago =
      switch minutes {
      case ..<1: "just now"
      case 1: "1 minute ago"
      case ..<60: "\(minutes) minutes ago"
      case ..<120: "1 hour ago"
      case ..<1440: "\(minutes / 60) hours ago"
      default: "on \(SettingsDate.monthDay(at, now: now))"
      }
    return "Up to date. Checked \(ago)."
  }

  static func progress(_ offer: UpdateOffer, _ received: Int64) -> String {
    received >= offer.size
      ? "Checking \(offer.version)…" : "Downloading \(offer.version), \(received / 1_000_000) of \(offer.size / 1_000_000) MB"
  }
}

/// Where another of the person's devices is on a newer Bossanova than this Mac can read, with the
/// button that brings this one up to it.
struct UpdateNeededRow<Other: View>: View {
  @ViewBuilder let other: Other
  init(@ViewBuilder other: () -> Other = { EmptyView() }) { self.other = other() }

  var body: some View {
    SettingsRow("Update to keep reading your sessions", description: "Another of your devices is on a newer version.") {
      other
      UpdateButton()
    }
  }
}

/// Puts a downloaded update in place, or looks for one and shows how it goes on the Updates page.
struct UpdateButton: View {
  /// Opens the settings window, from a view that is not in it.
  var model: AppModel?
  @Environment(AppUpdater.self) var updater: AppUpdater?
  @Environment(\.openSettingsPage) var openPage
  @Environment(\.openSettings) var openSettings

  var body: some View {
    if let updater {
      Button("Update") {
        if updater.ready != nil { return updater.relaunch() }
        updater.check()
        guard let model else { return openPage(.updates) }
        model.requestedSettingsPage = .updates
        openSettings()
      }
      .pillButton(.accent, small: true)
    }
  }
}
