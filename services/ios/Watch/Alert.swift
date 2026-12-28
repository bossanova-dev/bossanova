import BossCore
import SwiftUI
import UserNotifications
import WatchKit

/// The alerts this app draws itself. watchOS shows an alert it has no name for as plain text over
/// Dismiss, so every name the iPhone uses must be here.
struct AlertScenes: Scene {
  var body: some Scene {
    WKNotificationScene(controller: AlertController.self, category: NoticeSlots.need)
    WKNotificationScene(controller: AlertController.self, category: "question:00")
    WKNotificationScene(controller: AlertController.self, category: "question:01")
    WKNotificationScene(controller: AlertController.self, category: "question:02")
    WKNotificationScene(controller: AlertController.self, category: "question:03")
    WKNotificationScene(controller: AlertController.self, category: "question:04")
    WKNotificationScene(controller: AlertController.self, category: "question:05")
    WKNotificationScene(controller: AlertController.self, category: "question:06")
    WKNotificationScene(controller: AlertController.self, category: "question:07")
    WKNotificationScene(controller: AlertController.self, category: "question:08")
    WKNotificationScene(controller: AlertController.self, category: "question:09")
    WKNotificationScene(controller: AlertController.self, category: "question:10")
    WKNotificationScene(controller: AlertController.self, category: "question:11")
    WKNotificationScene(controller: AlertController.self, category: "question:12")
    WKNotificationScene(controller: AlertController.self, category: "question:13")
    WKNotificationScene(controller: AlertController.self, category: "question:14")
    WKNotificationScene(controller: AlertController.self, category: "question:15")
    WKNotificationScene(controller: AlertController.self, category: "question:16")
    WKNotificationScene(controller: AlertController.self, category: "question:17")
    WKNotificationScene(controller: AlertController.self, category: "question:18")
    WKNotificationScene(controller: AlertController.self, category: "question:19")
  }
}

/// Shows an alert as the app shows the same thing: the question, large, over ways to answer it.
final class AlertController: WKUserNotificationHostingController<AlertView> {
  private let alert = AlertModel()

  override class var isInteractive: Bool { true }

  override var body: AlertView {
    AlertView(alert: alert) { [weak self] in self?.performNotificationDefaultAction() } dismiss: { [weak self] in self?.performDismissAction() }
  }

  override func didReceive(_ notification: UNNotification) {
    let content = notification.request.content
    alert.show(WatchItem(notice: content.userInfo), title: content.title, body: content.body)
    // Its own buttons take the place of the iPhone's.
    notificationActions = []
  }
}

@MainActor
@Observable
final class AlertModel {
  private(set) var item: WatchItem?
  private(set) var title = ""
  private(set) var body = ""
  var exchange: Exchange?

  func show(_ item: WatchItem?, title: String, body: String) {
    (self.item, self.title, self.body, exchange) = (item, title, body, nil)
    guard let item else { return }
    WatchModel.shared.heard(of: item)
    // One that says only "Has a question for you", or part of a task, is filled in once the iPhone answers.
    Task {
      await WatchModel.shared.refresh()
      let state = WatchModel.shared.state
      let more = item.chatID.isEmpty ? state?.newest(in: item.sessionID) : item.taskID.isEmpty ? nil : state?.needs.first { $0.id == item.id }
      if exchange == nil, let more { self.item = more }
    }
  }
}

struct AlertView: View {
  let alert: AlertModel
  let open: () -> Void
  let dismiss: () -> Void
  @State private var ticked: Set<Int> = []

  var body: some View {
    VStack(alignment: .leading, spacing: 7) {
      if let item = alert.item {
        if let exchange = alert.exchange { result(exchange) } else { ask(item) }
      } else {
        Text(alert.title).font(.headline)
        Text(alert.body)
        Button("Open", action: open).buttonStyle(.pill)
      }
    }
    .frame(maxWidth: .infinity, alignment: .leading)
    .animation(.snappy(duration: 0.25), value: alert.exchange?.phase)
    .tint(Ink.accent)
  }

  @ViewBuilder private func ask(_ item: WatchItem) -> some View {
    Byline(item: item)
    Asked(item: item, isAlert: true)
    if MainAction.isShown(for: item, ticked: ticked) {
      MainAction(item: item, ticked: ticked, send: send, reply: reply, merge: merge).padding(.vertical, 2)
    } else {
      Button("Open", action: open).buttonStyle(.pill)
    }
    OtherActions(item: item, ticked: $ticked, isAlert: true, send: send, reply: reply)
  }

  @ViewBuilder private func result(_ exchange: Exchange) -> some View {
    VStack(spacing: 6) {
      switch exchange.phase {
      case .sent: mark("checkmark.circle.fill", Ink.green, exchange.doneTitle, exchange.doneWords)
      case .waiting: mark("iphone.slash", Ink.yellow, "Waiting for your iPhone", "It goes by itself once your iPhone is back in reach.")
      case .movedOn: mark("arrow.turn.up.right", Ink.dim, "\(exchange.item.agent) moved on", "That was answered or changed in the meantime, so nothing was sent.")
      case .failed(let why):
        mark("exclamationmark.triangle.fill", Ink.red, "Not sent", why)
        Button("Open", action: open).buttonStyle(.pill)
      default:
        ProgressView().controlSize(.large)
        Text(exchange.busyTitle).font(.headline)
      }
    }
    .multilineTextAlignment(.center)
    .frame(maxWidth: .infinity)
    .padding(.vertical, 8)
  }

  @ViewBuilder private func mark(_ symbol: String, _ color: Color, _ title: String, _ words: String) -> some View {
    Image(systemName: symbol).font(.system(size: 40)).foregroundStyle(color)
    Text(title).font(.headline)
    Text(words).font(.footnote).foregroundStyle(Ink.dim)
  }

  private func send(_ answer: WatchAnswer) {
    guard let item = alert.item else { return }
    let exchange = Exchange(item, .sending)
    alert.exchange = exchange
    WKInterfaceDevice.current().play(.click)
    Task {
      await exchange.send(answer)
      guard exchange.isOver else { return }
      WatchModel.shared.settle(item)
      WatchModel.shared.finish(item)
      try? await Task.sleep(for: .seconds(2))
      dismiss()
    }
  }

  /// Opens the app, already asking to confirm, once it knows which commit.
  private func merge() {
    if let ready = alert.item.flatMap({ WatchModel.shared.state?.item($0.sessionID) }), ready.kind == .merge, !ready.head.isEmpty, ready.phoneOnly.isEmpty {
      WatchModel.shared.open(ready.sessionID)
      WatchModel.shared.askMerge(ready)
    }
    open()
  }

  /// Opens the app, already listening.
  private func reply() {
    guard let item = alert.item else { return }
    WatchModel.shared.reply(to: item)
    open()
  }
}
