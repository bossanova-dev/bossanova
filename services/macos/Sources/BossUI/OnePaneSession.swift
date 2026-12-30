import BossClient
import BossCore
import Sharing
import SwiftUI

/// A session in a one-pane window, as the web's phone lays it out (SessionPhone.tsx): the back
/// arrow, the screen's name over the session's, and More; under them the round Review page, Chats
/// and Details buttons with Merge at the right; then one screen at a time, full width. Back goes up
/// one level, from a chat to the chat list and from there to the sessions. BossCore's
/// `OnePaneScreen` decides which screen shows and where each button goes.
struct OnePaneSession: View {
  let session: Session
  @Bindable var model: AppModel
  var hasMerged = false

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      OnePaneSessionWithChats(session: session, model: model, hasMerged: hasMerged)
    } else {
      OnePaneSessionKeyless(session: session, model: model)
    }
  }
}

private struct OnePaneSessionWithChats: View {
  let session: Session
  @Bindable var model: AppModel
  let hasMerged: Bool
  @SharedReader var stored: ChatList

  init(session: Session, model: AppModel, hasMerged: Bool) {
    self.session = session
    self.model = model
    self.hasMerged = hasMerged
    _stored = SharedReader(.chats(session.id))
  }

  var screen: OnePaneScreen { model.onePaneScreen(session, chats: list.chats) }
  /// The chats, but for one deleted that Undo can still bring back.
  var list: ChatList { model.staying(stored) }
  var labels: [String: String] { list.labels(sessionTitle: session.title) }
  var noChat: NoChat { NoChat(list, isLoading: $stored.isLoading, error: $stored.loadError) }

  var body: some View {
    let screen = screen
    VStack(spacing: 0) {
      OnePaneHeader(session: session, model: model, screen: screen, list: list, labels: labels)
      OnePaneButtons(session: session, model: model, screen: screen, chatCount: list.chats.count)
      OnePaneBody(session: session, model: model, screen: screen, list: list, noChat: noChat, labels: labels)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .modifier(MergeFinish(model: model, hasMerged: hasMerged))
    }
    .background(Palette.content)
    .modifier(NoticesSwap(model: model, picked: [session.id, "\(model.sessionPlace)", model.coordinatorSessionID], chatID: chatID(on: screen)))
  }

  func chatID(on screen: OnePaneScreen) -> String? {
    if case .chat(let id) = screen { id } else { nil }
  }
}

private struct OnePaneSessionKeyless: View {
  let session: Session
  @Bindable var model: AppModel

  var isDetails: Bool { model.onePanePage == .details }

  var body: some View {
    VStack(spacing: 0) {
      HStack(spacing: Scale.sp4) {
        Button {
          if isDetails { model.go(.chats) } else { model.go(nil) }
        } label: { Label("Back", web: .left) }
          .roundItem()
          .help("Back")
        VStack(alignment: .leading, spacing: 0) {
          if model.applies(.rename, to: session), model.renamingSessionID == session.id {
            RenameField(initial: session.title) { title in
              model.rename(session, to: title)
              model.renamingSessionID = nil
            }
            .font(.system(size: Scale.fsRegular, weight: .medium))
          } else if session.isNameLoading {
            LoadingName(seed: session.id)
          } else {
            Text(session.displayTitle).font(.system(size: Scale.fsRegular, weight: .medium)).foregroundStyle(Palette.title)
          }
          SessionReference(session: session).font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary)
        }
        .lineLimit(1)
        .truncationMode(.tail)
        .frame(maxWidth: .infinity, alignment: .leading)
        SessionMoreButton(session: session, model: model)
      }
      .padding(.leading, Metrics.trafficLightsWidth)
      .padding(.trailing, Scale.sp6)
      .frame(height: Scale.hBar)
      .overlay(alignment: .bottom) { Rectangle().fill(Token.borderPanel).frame(height: 1) }

      HStack(spacing: Scale.sp6) {
        OnePaneButton(icon: .info, label: "Details", isOn: isDetails) {
          if isDetails { model.go(.chats) } else { model.go(.details) }
        }
        Spacer(minLength: 0)
        if model.applies(.merge, to: session) {
          OnePaneButton(icon: .merge, label: session.isMerging ? "Merging" : "Merge", isAccent: true) { model.askMerge(session) }
            .disabled(session.isMerging)
        }
      }
      .padding(.vertical, Scale.sp6)
      .padding(.horizontal, Scale.sp10)
      .overlay(alignment: .bottom) { Rectangle().fill(Token.border).frame(height: 1) }

      Group {
        if isDetails {
          InspectorView(session: session, model: model)
        } else {
          DeviceNotVerifiedNotice(model: model, session: session)
        }
      }
      .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
    .background(Palette.content)
  }
}

/// The header (`.session-phone-hd`): back, the screen's name over the session or repository it
/// belongs to, which renames in place, and More. Clear of the window's close, minimise and zoom
/// buttons.
struct OnePaneHeader: View {
  let session: Session
  @Bindable var model: AppModel
  let screen: OnePaneScreen
  let list: ChatList
  let labels: [String: String]

  var shownChat: Chat? {
    if case .chat(let id?) = screen { return list.chats.first { $0.id == id } }
    return nil
  }

  /// The two lines: the chat list's name or the chat's over the session's, else the session's
  /// over its reference.
  var titles: (title: String, sub: String) {
    switch screen {
    case .chatList: ("Chats", session.displayTitle)
    case .chat(let id): (id.flatMap { labels[$0] } ?? shownChat?.title ?? "Chat", session.displayTitle)
    default: (session.displayTitle, session.reference)
    }
  }

  var body: some View {
    HStack(spacing: Scale.sp4) {
      Button { model.go(screen.back(chatCount: list.chats.count)) } label: { Label("Back", web: .left) }
        .roundItem()
        .help("Back")
      VStack(alignment: .leading, spacing: 0) {
        name
        if session.isNameLoading {
          LoadingName(width: 88, height: Scale.sp10).padding(.top, Scale.sp2)
        } else {
          Text(titles.sub).font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary)
        }
      }
      .lineLimit(1)
      .truncationMode(.tail)
      .frame(maxWidth: .infinity, alignment: .leading)
      SessionMoreButton(session: session, model: model)
    }
    .padding(.leading, Metrics.trafficLightsWidth)
    .padding(.trailing, Scale.sp6)
    .frame(height: Scale.hBar)
    .overlay(alignment: .bottom) { Rectangle().fill(Token.borderPanel).frame(height: 1) }
  }

  @ViewBuilder var name: some View {
    if model.renamingSessionID == session.id {
      RenameField(initial: session.title) { title in
        model.rename(session, to: title)
        model.renamingSessionID = nil
      }
      .font(.system(size: Scale.fsRegular, weight: .medium))
    } else if let chat = shownChat, model.renamingChatID == chat.id {
      RenameField(initial: chat.title, placeholder: "Chat title") { title in
        let name = title.trimmingCharacters(in: .whitespacesAndNewlines)
        if !name.isEmpty, name != chat.title { model.renameChat(session, chat, to: name) }
        model.renamingChatID = nil
      }
      .font(.system(size: Scale.fsRegular, weight: .medium))
    } else if session.isNameLoading, screen != .chatList {
      LoadingName(seed: session.id)
    } else {
      Text(titles.title).font(.system(size: Scale.fsRegular, weight: .medium)).foregroundStyle(Palette.title)
    }
  }
}

/// The row of round buttons (`.session-phone-row`): Review page where it applies, Chats with how
/// many, Details as ⓘ, Serve where the session has a command, and the review page in the browser
/// where it has one; Merge on the right where it applies.
struct OnePaneButtons: View {
  let session: Session
  @Bindable var model: AppModel
  let screen: OnePaneScreen
  let chatCount: Int
  /// The review page's link is being minted, on the way to the browser.
  @State var isOpeningReviewPage = false

  var isMerging: Bool { session.isMerging || model.merges[session.id] == .merging }

  var body: some View {
    let tab = screen.tab
    HStack(spacing: Scale.sp6) {
      if model.applies(.proof, to: session) {
        OnePaneButton(icon: .proof, label: "Review page", isOn: tab == .proof, dot: session.lacksProofPage) {
          model.go(.proof)
        }
      }
      OnePaneButton(icon: .chat, label: "Chats", isOn: tab == .chats, badge: chatCount > 1 ? chatCount : nil) {
        model.go(screen.chatsButton)
      }
      OnePaneButton(icon: .info, label: "Details", isOn: tab == .details) { model.go(.details) }
      if model.applies(.serve, to: session) {
        OnePaneButton(icon: .play, label: "Services", isOn: model.servicesSessionID == session.id) { model.perform(.serve, on: session) }
          .overlay(alignment: .topTrailing) { ServeDot(status: model.serveStatus(session)) }
          .accessibilityValue(model.serveStatus(session).label)
          .servicesMenu(for: session, model: model)
      }
      // The web's OpenProofLink: where the session names a review page.
      if model.applies(.proof, to: session), ProofLink.href(session) != nil {
        OnePaneButton(icon: .ext, label: "Open the review page in your browser") {
          isOpeningReviewPage = true
          Task {
            await model.openReviewPage(session)
            isOpeningReviewPage = false
          }
        }
        .disabled(isOpeningReviewPage)
      }
      Spacer(minLength: 0)
      if model.applies(.merge, to: session) {
        OnePaneButton(icon: .merge, label: isMerging ? "Merging" : "Merge", isAccent: true) { model.askMerge(session) }
          .disabled(isMerging)
      }
    }
    .padding(.vertical, Scale.sp6)
    .padding(.horizontal, Scale.sp10)
    .overlay(alignment: .bottom) { Rectangle().fill(Token.border).frame(height: 1) }
  }
}

/// A 36pt round button of the row (`.ui-round.is-fill.session-phone-icon`): raised on `--btn`,
/// faded while its screen shows, with an orange dot or a count over its corner; Merge is filled
/// with the accent.
struct OnePaneButton: View {
  let icon: WebIconName
  let label: String
  var isOn = false
  var dot = false
  var badge: Int?
  var isAccent = false
  let action: () -> Void
  @State var isHovered = false
  @Environment(\.isEnabled) var isEnabled

  var ground: Color {
    if isAccent { return isHovered && isEnabled ? Token.accentHover : Token.accent }
    return isOn ? Token.btnOpen : isHovered ? Token.btnHover : Token.btn
  }

  var body: some View {
    Button(action: action) {
      Image(web: icon, size: Scale.iconLg)
        .foregroundStyle(isAccent ? Token.onAccent : isOn || isHovered ? Token.text : Palette.secondary)
        .frame(width: Scale.hCtlXl, height: Scale.hCtlXl)
        .background(
          Circle().fill(ground)
            .shadow(color: isAccent ? .clear : Palette.cardShadow, radius: 1.5, y: 0.5)
            .overlay { if !isAccent { Circle().strokeBorder(Token.ring, lineWidth: 0.5) } })
        .contentShape(Circle())
    }
    .buttonStyle(.plain)
    .opacity(isEnabled ? 1 : 0.55)
    .overlay(alignment: .topTrailing) { corner }
    .onHover { isHovered = $0 }
    .help(label)
    .accessibilityLabel(label)
    .accessibilityAddTraits(isOn ? .isSelected : [])
  }

  @ViewBuilder var corner: some View {
    if let badge {
      Text("\(badge)")
        .font(.system(size: Scale.fsTiny, weight: .semibold))
        .foregroundStyle(Palette.body)
        .padding(.horizontal, Scale.sp4)
        .frame(minWidth: 15, minHeight: 15)
        .background(RoundedRectangle(cornerRadius: Scale.rMd).fill(Token.btnHover))
        .offset(x: Scale.sp4, y: -Scale.sp2)
        .accessibilityHidden(true)
    } else if dot {
      Circle().fill(Token.orange).frame(width: 7, height: 7)
    }
  }
}

/// One screen at a time, under the row: the review page, Details, the chat list, a terminal or a
/// chat.
struct OnePaneBody: View {
  let session: Session
  let model: AppModel
  let screen: OnePaneScreen
  let list: ChatList
  let noChat: NoChat
  let labels: [String: String]
  @Environment(\.openWindow) var openWindow

  var body: some View {
    switch screen {
    case .proof: ProofPane(session: session, model: model)
    case .details: InspectorView(session: session, model: model)
    case .chatList: chatList
    case .terminal: TerminalPane(session: session, model: model)
    case .chat(let id):
      if let chat = list.chats.first(where: { $0.id == id }) {
        VStack(spacing: 0) {
          PRStrip(chatID: chat.id, model: model).id(chat.id)
          TranscriptView(session: session, chat: chat, model: model, isFirstChat: list.firstChat?.id == chat.id).id(chat.id)
        }
      } else {
        NoChatState(why: noChat, model: model)
      }
    }
  }

  /// The chat list (`.session-phone-chats`): every chat as a full-width row, then New chat.
  var chatList: some View {
    ScrollView {
      VStack(spacing: 0) {
        if list.isDaemonOffline {
          note("The computer is offline. Waiting for it to come back.")
        }
        switch noChat {
        case .loading: note(noChat.line)
        case .unread(let reason): note("\(noChat.line). \(reason)")
        default: EmptyView()
        }
        if noChat == .none, let builder = session.prBuilder {
          BuiltElsewhere(session: session, builder: builder, model: model).padding(.vertical, Scale.sp32)
        }
        ListedTask(session: session, model: model, labels: labels)
        ForEach(list.newestFirst) { chat in
          Button { model.go(.chat(chat.id)) } label: {
            ChatListRow(chat: chat, title: labels[chat.id] ?? chat.title, isAsking: session.isAsking(chat), asks: session.question(of: chat), inset: Scale.sp12, minHeight: 56)
          }
          .buttonStyle(.plain)
        }
        Button { openWindow(id: NewChatWindow.id, value: session.id) } label: { newChatRow }
          .buttonStyle(.plain)
      }
      .padding(.horizontal, Scale.sp8)
      .padding(.top, Scale.sp6)
    }
  }

  var newChatRow: some View {
    HStack(spacing: Scale.sp8) {
      Image(web: .plus, size: Scale.iconLg)
      Text("New chat").fontWeight(.medium)
    }
    .font(Typography.row)
    .foregroundStyle(Palette.secondary)
    .padding(Scale.sp12)
    .frame(maxWidth: .infinity, minHeight: 56, alignment: .leading)
    .contentShape(Rectangle())
  }

  func note(_ text: String) -> some View {
    Text(text)
      .font(Typography.rowSecondary)
      .foregroundStyle(Palette.secondary)
      .padding(Scale.sp12)
      .frame(maxWidth: .infinity, alignment: .leading)
  }
}
