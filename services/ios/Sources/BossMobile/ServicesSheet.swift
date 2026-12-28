import BossApp
import BossCore
import SwiftUI

/// What the session's serve command runs, as the web's bottom sheet has it: how it is doing, its
/// links to open or copy, what went wrong, and Start or Stop. It follows the live session.
struct ServicesSheet: View {
  let session: Session
  let model: AppModel

  var body: some View {
    let status = model.serveStatus(session)
    SheetFrame(title: "Services", subtitle: session.title) {
      ScrollView {
        VStack(alignment: .leading, spacing: Scale.sp16) {
          CardRows {
            DetailsRow(label: "Status") { StatusPill(status) }
            ForEach(session.safeServiceLinks, id: \.url) { ServiceRow(name: $0.label, url: $0.url, model: model) }
            if status.awaitsLinks, session.safeServiceLinks.isEmpty {
              HStack(spacing: Scale.sp10) {
                Spinner(size: Scale.iconLg, color: Palette.secondary)
                Text("Waiting for its links…").font(Face.body).foregroundStyle(Palette.secondary)
              }
              .padding(.horizontal, Scale.sp16)
              .frame(maxWidth: .infinity, minHeight: Phone.target, alignment: .leading)
              .accessibilityElement(children: .combine)
            }
          }
          if !session.serveError.isEmpty { ErrorNote(session.serveError).textSelection(.enabled).padding(.horizontal, Scale.sp4) }
          if session.archivedAt != nil { FootNote("Restore this session to run its services.").padding(.horizontal, Scale.sp4) }
        }
        .padding(.horizontal, Phone.gutter)
        .padding(.vertical, Scale.sp8)
        .moves(value: status)
      }
      .safeAreaInset(edge: .bottom) {
        ServeButton(session: session, model: model, status: status)
          .padding(.horizontal, Phone.gutter)
          .padding(.vertical, Scale.sp8)
      }
    }
    .sensoryFeedback(trigger: status) { _, now in
      switch now {
      case .running: .success
      case .failed: .error
      default: nil
      }
    }
    .onChange(of: status) { AccessibilityNotification.Announcement("Services: \(status.label)").post() }
  }
}

/// Start, Stop or Try again, which turns while it is under way.
private struct ServeButton: View {
  let session: Session
  let model: AppModel
  let status: ServeStatus

  var isBusy: Bool { status == .starting || status == .stopping }
  var title: String {
    switch status {
    case .running, .stopping: "Stop"
    case .failed: "Try again"
    case .stopped, .starting: "Start"
    }
  }

  var body: some View {
    Button { model.setServing(session, status != .running) } label: {
      Text(title).opacity(isBusy ? 0 : 1).overlay { if isBusy { Spinner(size: Scale.fs18, color: Palette.secondary) } }
    }
    .buttonStyle(PillButton(kind: status == .running || isBusy ? .plain : .filled, isWide: true))
    .disabled(model.serveBlock(session) != nil)
    .accessibilityLabel(isBusy ? status.label : title)
  }
}

/// One service: a tap opens it in the browser, and the button at its end copies its address.
private struct ServiceRow: View {
  let name: String
  let url: URL
  let model: AppModel

  var body: some View {
    HStack(spacing: 0) {
      Button { Platform.open(url) } label: {
        HStack(spacing: Scale.sp10) {
          Image(web: .globe, size: Scale.iconXl).foregroundStyle(Palette.secondary)
          VStack(alignment: .leading, spacing: Scale.sp2) {
            HStack(spacing: Scale.sp6) {
              Text(name).font(Face.bodyMedium).foregroundStyle(Palette.title)
              Image(web: .outward, size: Scale.iconSm).foregroundStyle(Palette.secondary)
            }
            Text(url.shortAddress).font(Face.small).foregroundStyle(Palette.secondary).truncationMode(.middle)
          }
          .lineLimit(1)
          Spacer(minLength: 0)
        }
        .padding(.leading, Scale.sp16)
        .padding(.vertical, Scale.sp10)
        .frame(minHeight: 52)
        .contentShape(Rectangle())
      }
      .buttonStyle(.row)
      .accessibilityLabel("Open \(name)")
      .accessibilityAddTraits(.isLink)
      CopyButton { model.copy(url.absoluteString) } label: { isCopied in
        CopyIcon(isCopied: isCopied).frame(width: 52, height: 52).contentShape(Rectangle())
      }
      .buttonStyle(.plain)
      .accessibilityLabel("Copy \(name)’s link")
    }
  }
}

extension URL {
  /// The address without its scheme, as the web shows a service's: two on one computer differ only by
  /// port or path.
  var shortAddress: String {
    let bare = absoluteString.replacing(/^https:\/\//.ignoresCase(), with: "")
    return bare.hasSuffix("/") ? String(bare.dropLast()) : bare
  }
}

extension ServeStatus {
  /// The mark on the session's Services button.
  var dot: Color? {
    switch self {
    case .running: Token.green
    case .starting, .stopping: Token.orange
    case .failed: Token.red
    case .stopped: nil
    }
  }
}

extension StatusPill {
  init(_ status: ServeStatus) {
    self.init(text: status.label, intent: status.intent, spinner: status == .starting || status == .stopping)
  }
}
