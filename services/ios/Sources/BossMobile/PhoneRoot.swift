import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI

/// The app: sign-in until there is an account, then the sessions with the sidebar as a drawer over
/// them, and an open session on top, as the web lays itself out on a phone.
public struct PhoneRoot: View {
  @Bindable var model: AppModel
  /// False for the preview world, which has no account to sign in to.
  let needsSignIn: Bool

  public init(model: AppModel, needsSignIn: Bool) {
    self.model = model
    self.needsSignIn = needsSignIn
  }

  var isSignedOut: Bool { needsSignIn && model.account?.isSignedIn != true }

  public var body: some View {
    Group {
      if isSignedOut, let account = model.account {
        SignInScreen(account: account)
      } else {
        SignedInRoot(model: model)
      }
    }
    .animation(.smooth, value: isSignedOut)
    .tint(Token.accent)
    .foregroundStyle(Palette.body)
    .background(Palette.content.ignoresSafeArea())
    .preferredColorScheme(model.theme.colorScheme)
  }
}

extension AppTheme {
  var colorScheme: ColorScheme? {
    switch self {
    case .system: nil
    case .light: .light
    case .dark: .dark
    }
  }
}

struct SignedInRoot: View {
  @Bindable var model: AppModel
  @SharedReader(.sessions) var list
  @State private var isSettingsShown = false

  /// The open session as the navigation stack's one step, so its back swipe closes it.
  var path: Binding<[String]> {
    Binding(get: { model.selectedSessionID.map { [$0] } ?? [] }, set: { model.selectedSessionID = $0.last })
  }

  var body: some View {
    NavigationStack(path: path) {
      Group {
        if model.isTrashShown { TrashScreen(model: model) } else { SessionsScreen(model: model) }
      }
      .navigationDestination(for: String.self) { SessionScreen(sessionID: $0, model: model) }
    }
    .overlay { Drawer(model: model, isSettingsShown: $isSettingsShown) }
    .overlay(alignment: .top) { BannerHost(model: model) }
    // Outside the sheets, so every sheet's frame can show the toast over itself.
    .modifier(SessionSheets(model: model, isSettingsShown: $isSettingsShown))
    .environment(model)
    .onChange(of: model.selectedSessionID) {
      model.sessionSelected(list.sessions.first { $0.id == model.selectedSessionID })
    }
    // Enrolment that needs another device opens Settings on Security & access by itself.
    .onChange(of: model.settingsOpenRequest) { isSettingsShown = true }
    .onChange(of: model.requestedSettingsPage) { if model.requestedSettingsPage != nil { isSettingsShown = true } }
    .onChange(of: list) { if !list.isAwaitingAnswer { SnapshotWriter.save(list, model: model) } }
  }
}

/// Keeps the last list for the next launch. Only a signed-in list is kept, and signing out clears it.
@MainActor
enum SnapshotWriter {
  static func save(_ list: SessionList, model: AppModel) {
    guard model.account?.isSignedIn == true else { return }
    Task.detached(priority: .utility) { SessionSnapshot.save(list) }
  }
}

/// The sheets, confirmations and dialogs any screen can ask the model for.
struct SessionSheets: ViewModifier {
  @Bindable var model: AppModel
  @Binding var isSettingsShown: Bool
  @SharedReader(.sessions) var list

  struct SessionID: Identifiable { let id: String }

  /// More's Labels… names the session by id, a row's menu by value; both open the one picker.
  var labelled: Binding<Session?> {
    Binding(
      get: { model.labelSession ?? model.labelPickerSessionID.flatMap { id in list.sessions.first { $0.id == id } } },
      set: { if $0 == nil { (model.labelSession, model.labelPickerSessionID) = (nil, nil) } })
  }

  var newChat: Binding<Session?> {
    Binding(
      get: { model.newChatSessionID.flatMap { id in list.sessions.first { $0.id == id } } },
      set: { if $0 == nil { model.newChatSessionID = nil } })
  }

  func body(content: Content) -> some View {
    content
      .phoneSheet(isPresented: $model.isNewSessionShown, detents: [.large]) { NewSessionSheet(model: model) }
      .phoneSheet(item: newChat) { NewChatSheet(session: $0, model: model) }
      .phoneSheet(item: $model.sendBackSession, detents: [.medium]) { SendBackSheet(session: $0, model: model) }
      .phoneSheet(item: $model.historySession) { HistorySheet(session: $0, model: model) }
      .phoneSheet(item: $model.chatTrashSession) { ChatTrashSheet(session: $0, model: model) }
      .phoneSheet(item: labelled) { LabelSheet(session: $0, model: model) }
      .phoneSheet(isPresented: $model.isNamingView, detents: [.medium]) { NewViewSheet(model: model) }
      .phoneSheet(isPresented: $isSettingsShown, detents: [.large]) { SettingsScreen(model: model) }
      .alert(
        model.confirm?.title ?? "",
        isPresented: Binding(get: { model.confirm != nil }, set: { if !$0 { model.confirm = nil } }), presenting: model.confirm
      ) { c in
        Button(c.actionTitle, role: c.isDestructive ? .destructive : nil) { Task { await c.action() } }
        Button(c.cancelTitle, role: .cancel) {}
      } message: { Text($0.message) }
  }
}

/// The web's toast as a glass capsule under the status bar, with Undo while it is up.
struct BannerHost: View {
  let model: AppModel
  /// A sheet draws its own over the one beneath it, which alone speaks, taps and times the toast.
  var isRoot = true
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    VStack {
      if let b = model.banner {
        HStack(spacing: Scale.sp10) {
          Image(web: b.isError ? .info : .check, size: Scale.fs18).foregroundStyle(b.isError ? Token.red : Token.green)
          Text(b.text).font(Face.smallMedium).foregroundStyle(Palette.title).lineLimit(4).frame(maxWidth: .infinity, alignment: .leading)
          if let undo = b.undo {
            Button("Undo") {
              undo()
              close(b)
            }
            .font(Face.smallMedium.weight(.semibold))
            .foregroundStyle(Token.link)
            .frame(minHeight: Phone.target)
          }
        }
        .padding(.horizontal, Scale.sp16)
        .padding(.vertical, b.undo == nil ? Scale.sp14 : Scale.sp4)
        .glassEffect(.regular.tint(Palette.content.opacity(0.92)).interactive(), in: .rect(cornerRadius: 24))
        .padding(.horizontal, Phone.gutter)
        .onTapGesture { close(b) }
        .transition(reduceMotion ? .opacity : .move(edge: .top).combined(with: .opacity))
        .accessibilityElement(children: .contain)
        .task(id: b.id) {
          guard isRoot else { return }
          AccessibilityNotification.Announcement(b.text).post()
          do { try await Task.sleep(for: .seconds(b.isError || b.undo != nil ? 6 : 3)) } catch { return }
          close(b)
        }
      }
    }
    .animation(.snappy(duration: 0.3), value: model.banner)
    .sensoryFeedback(trigger: model.banner?.id) { _, new in
      guard isRoot, new != nil, let b = model.banner else { return nil }
      return b.isError ? .error : .success
    }
  }

  func close(_ b: AppModel.Banner) {
    if model.banner?.id == b.id { model.banner = nil }
  }
}

/// Where a screenshot run opens the preview world, from `BOSS_DEMO`: a view, a session's screen or
/// a sheet.
public struct DemoRoute: Sendable {
  let parts: [String]

  public static var current: DemoRoute? {
    ProcessInfo.processInfo.environment["BOSS_DEMO"].map { DemoRoute(parts: $0.split(separator: "/").map(String.init)) }
  }

  @MainActor public func apply(to model: AppModel) {
    switch parts.first {
    case "needs": model.show(.view(.needs))
    case "trash": model.sidebarSelection = .trash
    case "drawer": model.isSidebarPopoverShown = true
    case "filter": model.isFilterMenuShown = true
    case "reconnecting":
      Task {
        // Once the rows have been answered, every read starts failing.
        try? await Task.sleep(for: .seconds(1))
        (model.router.current as? FakeBackend)?.fail(with: BackendError(.offline, "Bossanova Cloud is unreachable"))
        model.router.readAgain()
      }
    case "offline-machine", "offline-line":
      // A registered machine that went offline four minutes ago, with no session left or beside them.
      (model.router.current as? FakeBackend)?.update { world in
        if parts.first == "offline-machine" { world.sessions = [] }
        world.offlineMachines = [
          Machine(id: "studio", hostname: "studio", isOnline: false, lastConnectedAt: FakeBackend.previewNow.addingTimeInterval(-240))
        ]
      }
    case "new": model.isNewSessionShown = true
    case "settings":
      switch parts.count {
      case 1: model.settingsOpenRequest += 1
      case 2: model.requestedSettingsPage = SettingsPages.named(parts[1])
      default: model.requestedSettingsPage = .org(parts[1], parts[2])
      }
    case "session":
      guard parts.count > 1 else { return }
      let id = parts[1]
      model.open(sessionID: id, tab: parts.count > 2 && parts[2] == "proof" ? .proof : parts.count > 2 && parts[2] == "terminal" ? .terminal : .chats)
      guard parts.count > 2 else { return }
      Task {
        // After the stack has opened the session, whose opening defaults would replace the place.
        try? await Task.sleep(for: .milliseconds(600))
        switch parts[2] {
        case "details": model.go(.details)
        case "chats": model.go(.chatList)
        case "chat" where parts.count > 3: model.go(.chat(parts[3]))
        case "newchat": model.newChatSessionID = id
        default: break
        }
      }
    default: break
    }
  }
}
