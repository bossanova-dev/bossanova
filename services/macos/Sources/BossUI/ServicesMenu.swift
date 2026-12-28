import AppKit
import BossApp
import BossCore
import SwiftUI

/// What a session is serving, as the web's (services/web/src/features/sessions/components/
/// ServeMenu.tsx): how it stands, each service to open or copy, and the way to start or stop it.
struct ServicesMenu: View {
  let session: Session
  let model: AppModel
  let close: () -> Void
  static let width: CGFloat = 288

  var body: some View {
    let status = model.serveStatus(session)
    MenuList(width: Self.width) {
      HStack(spacing: Scale.sp8) {
        Text("Services").font(.system(size: Scale.fsMini, weight: .medium)).foregroundStyle(Palette.secondary)
        Spacer(minLength: 0)
        ServeStatusPill(status: status)
      }
      .padding(.horizontal, Scale.sp14)
      .padding(.top, Scale.sp4)
      .padding(.bottom, Scale.sp6)
      if !session.serveError.isEmpty {
        // Its height comes from its width, which the menu fixes.
        ServeError(words: session.serveError).frame(width: Self.width - 2 * Scale.sp14, alignment: .leading)
          .padding(.horizontal, Scale.sp14).padding(.bottom, Scale.sp6)
      }
      if session.safeServiceLinks.isEmpty {
        if status.awaitsLinks { ServeWaiting().padding(.horizontal, Scale.sp14).padding(.vertical, Scale.sp8) }
      } else {
        ForEach(session.safeServiceLinks, id: \.url) { link in ServiceRow(link: link, close: close) }
      }
      MenuSeparator()
      MenuRow(icon: status.isOn ? .stop : .play, title: status.isOn ? "Stop serving" : status == .failed ? "Try again" : "Start serving", isDanger: status.isOn) {
        // The menu stays open, to show it start and then its links.
        model.setServing(session, !status.isOn)
      }
      .disabled(model.serveBlock(session) != nil)
      .help(model.serveBlock(session) ?? "")
    }
  }
}

struct ServeStatusPill: View {
  let status: ServeStatus

  var body: some View { StatusPill(text: status.label, intent: status.intent, spinner: status == .starting || status == .stopping) }
}

struct ServeWaiting: View {
  var body: some View {
    HStack(spacing: Scale.sp8) {
      SpinningIcon(name: .spin, size: Scale.iconMd, color: Palette.secondary)
      Text("Waiting for its links…").font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary)
    }
  }
}

struct ServeError: View {
  let words: String

  var body: some View {
    Text(words)
      .font(.system(size: Scale.fsMini))
      .foregroundStyle(Color.bossDanger)
      .textSelection(.enabled)
      .fixedSize(horizontal: false, vertical: true)
  }
}

/// One service: its name and address, which open it, then Copy.
private struct ServiceRow: View {
  let link: (label: String, url: URL)
  let close: () -> Void

  var address: String { link.url.absoluteString.replacing(/^https:\/\/|\/$/, with: "") }

  var body: some View {
    MenuItemFrame(submenu: nil, action: open) { isLit, run in
      HStack(spacing: 0) {
        Button(action: run) {
          HStack(spacing: Scale.sp8) {
            Image(web: .globe, size: Scale.iconLg).foregroundStyle(Palette.secondary)
            Text(link.label).foregroundStyle(isLit ? Token.text : Palette.body)
            Spacer(minLength: Scale.sp8)
            Text(address).font(.system(size: Scale.fsMicro, design: .monospaced)).foregroundStyle(Palette.secondary).truncationMode(.middle)
          }
          .lineLimit(1)
          .padding(.horizontal, Scale.sp8)
          .frame(maxHeight: .infinity)
          .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Open \(link.label)")
        .help(link.url.absoluteString)
        CopyAction(words: link.url.absoluteString, label: "Copy its address").padding(.trailing, Scale.sp4)
      }
    }
  }

  func open() {
    close()
    NSWorkspace.shared.open(link.url)
  }
}

/// The Services button's corner: something is running, on its way or broken.
struct ServeDot: View {
  let status: ServeStatus

  var body: some View {
    if status != .stopped {
      Circle().fill(status == .running ? Token.pOk : status == .failed ? Token.pBad : Token.pWarn).frame(width: 6, height: 6)
    }
  }
}

/// ▶ in a session's header, which opens its Services menu. It is there while pinned, and otherwise
/// while there is something to see or the menu is open.
struct ServicesButton: View {
  let session: Session
  @Bindable var model: AppModel

  static func isShown(_ session: Session, _ model: AppModel) -> Bool {
    model.applies(.serve, to: session)
      && (model.pinnedActions.contains(SessionAction.serve.id) || model.serveStatus(session) != .stopped || model.servicesSessionID == session.id)
  }

  var isOpen: Bool { model.servicesSessionID == session.id }

  var body: some View {
    let status = model.serveStatus(session)
    Button { model.servicesSessionID = isOpen ? nil : session.id } label: { Label("Services", web: .play) }
      .roundItem()
      .foregroundStyle(isOpen ? Palette.title : Palette.secondary)
      .background(RoundedRectangle(cornerRadius: Metrics.corner).fill(isOpen ? Palette.selection : .clear))
      .overlay(alignment: .topTrailing) { ServeDot(status: status).offset(x: -4, y: 4) }
      .help(model.tip(.serve, on: session))
      .accessibilityValue(status.label)
      .servicesMenu(for: session, model: model)
  }
}

extension View {
  /// Hangs the session's Services menu from this view while the model asks for it.
  func servicesMenu(for session: Session, model: AppModel) -> some View {
    let isOpen = Binding(get: { model.servicesSessionID == session.id }, set: { if !$0 { model.servicesSessionID = nil } })
    return menuPanel(isPresented: isOpen, placement: .below(.trailing)) {
      ServicesMenu(session: session, model: model) { model.servicesSessionID = nil }
    }
  }
}
