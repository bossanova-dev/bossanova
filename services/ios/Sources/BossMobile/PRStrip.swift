import BossApp
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// Over a chat: the pull requests it opened, how each stands and its action, once the chat has
/// finished (PrStrip.tsx).
struct PRStrip: View {
  let chatID: String
  let model: AppModel
  @SharedReader(.sessions) private var list
  @Dependency(\.date.now) private var now
  /// More than one would push the chat down, so the rest unfold.
  @State private var showsAll = false

  var body: some View {
    let built = list.sessions.built(in: chatID, opened: model.openedPullRequestID)
    if !built.isEmpty {
      Group {
        if showsAll, built.count > 3 {
          ScrollView { CardRows { ForEach(built) { row($0) } } }.frame(height: 240)
        } else {
          CardRows {
            ForEach(showsAll ? built : Array(built.prefix(1))) { row($0) }
            if built.count > 1, !showsAll {
              Button("Show \(built.count - 1) more") { showsAll = true }
                .buttonStyle(.plain)
                .font(Face.mini)
                .foregroundStyle(Palette.secondary)
                .padding(.horizontal, Scale.sp16)
                .frame(maxWidth: .infinity, minHeight: Phone.target, alignment: .leading)
            }
          }
        }
      }
        .padding(.horizontal, Phone.gutter)
        .padding(.bottom, Scale.sp8)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Pull requests this chat opened")
    }
  }

  func row(_ s: Session) -> some View {
    let ask = s.isBeingBuilt ? nil : s.ask
    return HStack(spacing: Scale.sp10) {
      StatusGlyph(kind: s.isBeingBuilt ? .working : ask.map { StatusGlyph.Kind($0.kind) } ?? .idle)
      Button { model.open(sessionID: s.id) } label: {
        VStack(alignment: .leading, spacing: Scale.sp2) {
          Text(verbatim: "#\(s.prNumber ?? 0) \(s.displayTitle)").font(Face.smallMedium).foregroundStyle(Palette.title).lineLimit(1)
          Text(line(s)).font(Face.mini).foregroundStyle(Palette.secondary).lineLimit(2)
        }
        .multilineTextAlignment(.leading)
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
      }
      .buttonStyle(.plain)
      if let ask {
        AskButtons(session: s, ask: ask, model: model)
      } else if let url = s.page(for: .github) {
        Button("GitHub") { model.openExternal(url) }.buttonStyle(.pill).fixedSize()
      }
    }
    .padding(.leading, Scale.sp16)
    .padding(.trailing, Scale.sp10)
    .padding(.vertical, Scale.sp8)
  }

  func line(_ s: Session) -> String {
    if s.isBeingBuilt { return "\(s.buildProgress) · You can merge it here once this chat has finished" }
    let need = s.needLine(now: now, short: true)
    return need.isEmpty ? s.buildProgress : need
  }
}
