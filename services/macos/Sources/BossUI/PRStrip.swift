import BossApp
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// Over a chat's conversation: the pull requests it opened, how each stands and its action, once the
/// chat has finished (PrStrip.tsx).
struct PRStrip: View {
  let chatID: String
  let model: AppModel
  @SharedReader(.sessions) var list
  /// More than one would push the conversation down, so the rest unfold.
  @State var showsAll = false

  var body: some View {
    let built = list.sessions.built(in: chatID, opened: model.openedPullRequestID)
    if !built.isEmpty {
      VStack(alignment: .leading, spacing: 0) {
        if showsAll, built.count > 1 {
          ScrollView { VStack(spacing: 0) { ForEach(built) { PRStripRow(session: $0, model: model) } } }
            .frame(maxHeight: 240)
            .fixedSize(horizontal: false, vertical: built.count < 5)
        } else {
          PRStripRow(session: built[0], model: model)
          if built.count > 1 {
            Button("Show \(built.count - 1) more") { showsAll = true }
              .buttonStyle(.plain)
              .font(.system(size: Scale.fsMini))
              .foregroundStyle(Palette.secondary)
              .padding(.horizontal, Scale.sp18)
              .padding(.bottom, Scale.sp8)
          }
        }
      }
        .background(Palette.card)
        .overlay(alignment: .bottom) { Rectangle().fill(Token.borderPanel).frame(height: 1) }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Pull requests this chat opened")
    }
  }
}

struct PRStripRow: View {
  let session: Session
  let model: AppModel
  @Dependency(\.date.now) var now

  var body: some View {
    let ask = session.isBeingBuilt ? nil : session.ask
    HStack(spacing: Scale.sp12) {
      StatusGlyph(kind: session.isBeingBuilt ? .working : ask.map { StatusGlyph.Kind($0.kind) } ?? .idle)
      VStack(alignment: .leading, spacing: 0) {
        Button { model.open(sessionID: session.id) } label: {
          HStack(spacing: Scale.sp6) {
            Text(verbatim: "#\(session.prNumber ?? 0)").monospacedDigit()
            if session.isNameLoading { LoadingName(seed: session.id) } else { Text(session.displayTitle).lineLimit(1).truncationMode(.tail) }
          }
          .font(.system(size: Scale.fsSmall, weight: .medium))
          .foregroundStyle(Token.text)
          .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .linkCursor()
        Text(line).font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.tail).help(line)
      }
      Spacer(minLength: 0)
      if let url = session.page(for: .github) {
        Button("GitHub") { NSWorkspace.shared.open(url) }.pillButton(small: true).fixedSize()
      }
      if let ask { AskActions(session: session, ask: ask, model: model).fixedSize() }
    }
    .padding(.horizontal, Scale.sp18)
    .padding(.vertical, Scale.sp8)
  }

  var line: String {
    if session.isBeingBuilt { return "\(session.buildProgress) · You can merge it here once this chat has finished" }
    let need = session.needLine(now: now)
    return need.isEmpty ? session.buildProgress : need
  }
}

/// The chats of a session that has none, as a chat of another session builds its pull request.
struct BuiltElsewhere: View {
  let session: Session
  let builder: PRBuilder
  let model: AppModel

  var body: some View {
    EmptyState(title: "Another chat builds this", message: builder.name) {
      Button("Open that chat") { model.openBuilder(builder, of: session) }.pillButton(small: true)
    }
  }
}
