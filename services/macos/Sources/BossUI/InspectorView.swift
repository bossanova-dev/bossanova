import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// The Details panel (features/sessions/components/SessionDetails.tsx): the session's properties
/// in titled groups, each a name over a 92pt column and its value, then services, labels and why
/// the session is here. The rows and their order are BossCore's `SessionDetails`, as the web's are
/// its sessionDetails.ts.
struct InspectorView: View {
  let session: Session
  let model: AppModel

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      InspectorWithChatsView(session: session, model: model)
    } else {
      InspectorContent(session: session, model: model, details: SessionDetails(session, running: 0, activity: ""))
    }
  }
}

private struct InspectorWithChatsView: View {
  let session: Session
  let model: AppModel
  @SharedReader var chats: ChatList

  init(session: Session, model: AppModel) {
    self.session = session
    self.model = model
    _chats = SharedReader(.chats(session.id))
  }

  /// The web counts the chats working now, and takes the first one's last line as the activity.
  var details: SessionDetails {
    let working = chats.chats.filter { $0.status == .working }
    return SessionDetails(session, running: working.count, activity: working.first?.preview ?? "")
  }

  var body: some View {
    InspectorContent(session: session, model: model, details: details)
  }
}

private struct InspectorContent: View {
  let session: Session
  let model: AppModel
  let details: SessionDetails
  @Dependency(\.date.now) var now
  @State var isLabelPickerShown = false

  /// The values that are encrypted, each with its usual length.
  static let loadingWidths: [SessionDetails.Key: CGFloat] = [.repository: 84, .model: 64]

  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: 0) {
        ForEach(details.groups, id: \.title) { group in
          DetailsGroup(title: group.title) {
            ForEach(group.rows, id: \.key) { row in
              DetailsRow(label: row.label) {
                if session.isNameLoading, let width = Self.loadingWidths[row.key] {
                  LoadingName(width: width)
                } else {
                  DetailsValue(value: row.value, session: session, now: now)
                }
              }
              // Only a session whose names can be read has a row for its branch.
              if session.isNameLoading, row.key == .repository { DetailsRow(label: "Branch") { LoadingName(width: 110) } }
            }
          }
          if group.rows.contains(where: { $0.key == .pr }) { StackGroup(session: session, model: model) }
        }
        if session.isOrchestrator && model.capabilities.contains(.machineContent) {
          InspectorSchedule(session: session, model: model)
        }
        if model.applies(.serve, to: session) { services }
        if !session.labels.isEmpty || model.applies(.labels, to: session) {
          DetailsGroup(title: "Labels") { labels }
        }
        if !details.why.isEmpty {
          DetailsGroup(title: "Why it's here") {
            ForEach(details.why, id: \.self) { line in
              Text(line).foregroundStyle(Palette.body).fixedSize(horizontal: false, vertical: true).padding(.bottom, Scale.sp6)
            }
          }
        }
      }
      .frame(maxWidth: .infinity, alignment: .leading)
      // The first title's 6pt margin, which collapses into the gap between later groups.
      .padding(.top, Scale.sp16 + Scale.sp6)
      .padding(.leading, Scale.sp24)
      .padding(.trailing, Scale.sp18)
      .padding(.bottom, Scale.sp16)
    }
    .font(.system(size: Scale.fsSmall))
    .accessibilityElement(children: .contain)
    .accessibilityLabel("Details")
  }

  /// Services: how they stand and each published link, then Start or Stop as an action row.
  @ViewBuilder var services: some View {
    let status = model.serveStatus(session)
    DetailsGroup(title: "Services") {
      if status != .stopped { DetailsRow(label: "Status") { ServeStatusPill(status: status) } }
      if !session.serveError.isEmpty { ServeError(words: session.serveError).padding(.bottom, Scale.sp6) }
      ForEach(session.safeServiceLinks, id: \.url) { link in
        DetailsRow(label: link.label) { DetailsLink(text: link.url.host() ?? link.url.absoluteString, url: link.url) }
      }
      if status.awaitsLinks, session.safeServiceLinks.isEmpty { ServeWaiting().frame(minHeight: Scale.hCtl) }
      Button { model.setServing(session, !status.isOn) } label: {
        HStack(spacing: Scale.sp10) {
          Image(web: status.isOn ? .stop : .play, size: Scale.iconMd)
          Text(status.isOn ? "Stop serving" : status == .failed ? "Try again" : "Start serving")
        }
        .foregroundStyle(Palette.secondary)
        .frame(maxWidth: .infinity, minHeight: Scale.hCtl, alignment: .leading)
        .contentShape(Rectangle())
      }
      .buttonStyle(.plain)
      .disabled(model.serveBlock(session) != nil)
      .help(model.serveBlock(session) ?? "")
    }
  }

  /// The session's labels as outlined pills, then the dashed "Add label", or a + once it has some.
  var labels: some View {
    FlowLayout(spacing: Scale.sp6) {
      ForEach(session.labels) { l in
        HStack(spacing: Scale.sp6) {
          Circle().fill(Color(hex: l.color) ?? Palette.secondary).frame(width: Scale.iconXs / 2, height: Scale.iconXs / 2)
          Text(l.name).lineLimit(1)
        }
        .font(.system(size: Scale.fsMini))
        .foregroundStyle(Palette.body)
        .padding(.horizontal, Scale.sp8)
        .frame(height: Scale.hCtlSm)
        .overlay(Capsule().strokeBorder(Token.chipBorder))
      }
      if model.applies(.labels, to: session) {
        Button { isLabelPickerShown = true } label: {
          HStack(spacing: Scale.sp4) {
            Image(web: session.labels.isEmpty ? .tag : .plus, size: Scale.iconSm)
            if session.labels.isEmpty { Text("Add label") }
          }
          .font(.system(size: Scale.fsMini))
          .foregroundStyle(Palette.secondary)
          .padding(.horizontal, session.labels.isEmpty ? Scale.sp8 : 0)
          .frame(minWidth: Scale.hCtlSm, minHeight: Scale.hCtlSm)
          .overlay {
            if session.labels.isEmpty { Capsule().strokeBorder(Token.border, style: StrokeStyle(lineWidth: 1, dash: [3, 2])) }
          }
          .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(session.labels.isEmpty ? "Add label" : "Change labels")
        .menuPanel(isPresented: $isLabelPickerShown) { LabelPickerView(session: session, model: model) }
      }
    }
  }
}

/// `.session-props-grp`: a quiet 13pt title over its rows, 18pt above the next group, the web's
/// margins collapsed: a row's 4pt and the title's 6pt fall inside the group's 18pt.
struct DetailsGroup<Content: View>: View {
  let title: String
  @ViewBuilder let content: Content

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      Text(title)
        .font(.system(size: Scale.fsSmall, weight: .medium))
        .foregroundStyle(Palette.secondary)
        .padding(.bottom, Scale.sp10)
        .accessibilityAddTraits(.isHeader)
      content
    }
    .padding(.bottom, Scale.sp18 - Scale.sp4)
  }
}

/// `.session-prop`: the name in a 92pt column, then its value, on a pill that fills under the pointer.
struct DetailsRow<Value: View>: View {
  let label: String
  @ViewBuilder let value: Value
  @State var isHovered = false

  var body: some View {
    HStack(spacing: Scale.sp10) {
      Text(label).foregroundStyle(Palette.secondary).lineLimit(1).frame(width: 92, alignment: .leading)
      HStack(spacing: Scale.sp6) { value }
        .fontWeight(.medium)
        .foregroundStyle(Palette.body)
        .lineLimit(1)
      Spacer(minLength: 0)
    }
    .padding(.horizontal, Scale.sp8)
    .frame(height: Scale.hCtl)
    .background(Capsule().fill(isHovered ? Token.hover : .clear))
    .padding(.horizontal, -Scale.sp8)
    .padding(.bottom, Scale.sp4)
    .onHover { isHovered = $0 }
  }
}

/// A property's value as the web's `Value` draws it.
struct DetailsValue: View {
  let value: SessionDetails.Value
  let session: Session
  let now: Date

  var body: some View {
    switch value {
    case .text(let text, let copy):
      if let copy { IDValue(value: copy, display: text) } else { Text(text) }
    case .link(let text, let url, let icon, let copy):
      DetailsLink(text: text, url: url, icon: icon, copy: copy)
    case .size(let added, let deleted, let files):
      HStack(spacing: Scale.sp4) {
        Text(verbatim: "+\(added.formatted())").foregroundStyle(Token.green)
        Text(verbatim: "−\(deleted.formatted())").foregroundStyle(Token.red)
      }
      .font(.system(size: Scale.fsMini, design: .monospaced))
      .fontWeight(.regular)
      Text(verbatim: "· \(files == 1 ? "1 file" : "\(files) files")").padding(.leading, -Scale.sp2)
    case .status:
      StatusPill(status: session.status)
    case .time(let at):
      Text(RelativeTime.since(at, now: now) + " ago").help(at.formatted(date: .complete, time: .shortened))
    }
  }
}

/// `.session-plink`: an address that reads as plain text until the pointer is over it, then shows
/// ↗; its icon leads it, and a value a person copies keeps its copy button.
struct DetailsLink: View {
  let text: String
  let url: URL
  var icon: SessionDetails.Icon?
  var copy: String?
  @State var isHovered = false

  var body: some View {
    HStack(spacing: Scale.sp6) {
      if let icon { Image(web: icon == .pr ? .pr : .branch, size: Scale.iconLg) }
      if let copy {
        IDValue(value: copy, display: text, opens: url)
      } else {
        Button { NSWorkspace.shared.open(url) } label: { Text(text) }.buttonStyle(.plain).linkCursor().help(url.absoluteString)
      }
      Image(web: .outward, size: Scale.iconSm).foregroundStyle(Palette.secondary).opacity(isHovered ? 1 : 0).accessibilityHidden(true)
    }
    .onHover { isHovered = $0 }
  }
}
