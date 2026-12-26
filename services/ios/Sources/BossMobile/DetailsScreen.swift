import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// The session's properties in titled cards, then its schedule, services, labels and why it is
/// here. The rows and their order are BossCore's `SessionDetails`, as the web's are.
struct DetailsScreen: View {
  let session: Session
  let model: AppModel
  let chats: ChatList
  @Dependency(\.date.now) var now

  /// The chats working now, and the first one's last line as the activity.
  var details: SessionDetails {
    let working = chats.chats.filter { $0.status == .working }
    return SessionDetails(session, running: working.count, activity: working.first?.preview ?? "")
  }

  var body: some View {
    let details = details
    ScrollView {
      VStack(alignment: .leading, spacing: Scale.sp20) {
        ForEach(details.groups, id: \.title) { group in
          DetailsCard(title: group.title) {
            ForEach(group.rows, id: \.key) { row in
              DetailsRow(label: row.label) { DetailsValue(value: row.value, session: session, now: now, model: model) }
            }
          }
        }
        if session.isOrchestrator, model.capabilities.contains(.machineContent) {
          SessionSchedule(session: session, model: model, chats: chats)
        }
        if model.applies(.serve, to: session) || !session.safeServiceLinks.isEmpty { services }
        if !session.labels.isEmpty || model.applies(.labels, to: session) { labels }
        if !details.why.isEmpty {
          DetailsCard(title: "Why it’s here") {
            VStack(alignment: .leading, spacing: Scale.sp6) { ForEach(details.why, id: \.self) { Text($0).font(Face.body) } }
              .foregroundStyle(Palette.body)
              .padding(Scale.sp16)
              .frame(maxWidth: .infinity, alignment: .leading)
          }
        }
      }
      .padding(.horizontal, Phone.gutter)
      .padding(.top, Scale.sp8)
      .padding(.bottom, Scale.sp32)
    }
    .accessibilityLabel("Details")
  }

  var services: some View {
    DetailsCard(title: "Services") {
      ForEach(session.safeServiceLinks, id: \.url) { link in
        DetailsRow(label: link.label) { LinkValue(text: link.url.host() ?? link.url.absoluteString, url: link.url) }
      }
      if model.applies(.serve, to: session) {
        ActionRow(title: session.isServeRunning ? "Stop serving" : "Start serving", icon: session.isServeRunning ? .stop : .play) {
          model.setServing(session, !session.isServeRunning)
        }
      }
    }
  }

  var labels: some View {
    DetailsCard(title: "Labels") {
      if !session.labels.isEmpty {
        Flow(spacing: Scale.sp6) { ForEach(session.labels) { LabelChip(label: $0) } }
          .padding(Scale.sp16)
          .frame(maxWidth: .infinity, alignment: .leading)
      }
      if model.applies(.labels, to: session) {
        ActionRow(title: session.labels.isEmpty ? "Add label" : "Change labels", icon: session.labels.isEmpty ? .tag : .plus) {
          model.labelSession = session
        }
      }
    }
  }
}

/// A quiet title over a card whose rows are split by hairlines.
struct DetailsCard<Content: View>: View {
  let title: String
  @ViewBuilder let content: Content

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp8) {
      Text(title).font(Face.smallMedium).foregroundStyle(Palette.secondary).padding(.leading, Scale.sp16)
        .accessibilityAddTraits(.isHeader)
      CardRows { content }
    }
  }
}

/// Rows on one card, each after the first under a hairline.
struct CardRows<Content: View>: View {
  @ViewBuilder let content: Content

  var body: some View {
    VStack(spacing: 0) {
      Group(subviews: content) { rows in
        ForEach(rows) { row in
          row.overlay(alignment: .top) {
            if row.id != rows.first?.id { Rectangle().fill(Palette.hairline).frame(height: 1).padding(.leading, Scale.sp16) }
          }
        }
      }
    }
    .frame(maxWidth: .infinity, alignment: .leading)
    .card()
  }
}

struct DetailsRow<Value: View>: View {
  let label: String
  @ViewBuilder let value: Value

  var body: some View {
    HStack(spacing: Scale.sp12) {
      Text(label).foregroundStyle(Palette.secondary).layoutPriority(1)
      Spacer(minLength: Scale.sp12)
      HStack(spacing: Scale.sp6) { value }.foregroundStyle(Palette.title).lineLimit(1)
    }
    .font(Face.body)
    .padding(.horizontal, Scale.sp16)
    .frame(minHeight: Phone.target)
    .accessibilityElement(children: .combine)
  }
}

struct ActionRow: View {
  let title: String
  let icon: WebIconName
  var isDanger = false
  let action: () -> Void

  var body: some View {
    Button(action: action) {
      HStack(spacing: Scale.sp10) {
        Image(web: icon, size: Scale.iconXl)
        Text(title)
        Spacer()
      }
      .font(Face.bodyMedium)
      .foregroundStyle(isDanger ? Token.red : Token.link)
      .padding(.horizontal, Scale.sp16)
      .frame(minHeight: 48)
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
  }
}

private struct DetailsValue: View {
  let value: SessionDetails.Value
  let session: Session
  let now: Date
  let model: AppModel

  var body: some View {
    switch value {
    case .text(let text, let copy):
      if let copy { CopyValue(text: text, value: copy, model: model) } else { Text(text) }
    case .link(let text, let url, let icon, let copy):
      LinkValue(text: text, url: url, icon: icon)
        .contextMenu { if let copy { Button("Copy") { model.copy(copy) } } }
    case .size(let added, let deleted, let files):
      Text(verbatim: "+\(added.formatted())").font(Face.mono).foregroundStyle(Token.green)
      Text(verbatim: "−\(deleted.formatted())").font(Face.mono).foregroundStyle(Token.red)
      Text(verbatim: files == 1 ? "1 file" : "\(files) files").foregroundStyle(Palette.secondary)
    case .status:
      // A finished session has no status word.
      if session.status.text.isEmpty { Text("None").foregroundStyle(Palette.secondary) } else { StatusPill(session.status) }
    case .time(let at): Text(RelativeTime.since(at, now: now) + " ago")
    }
  }
}

/// A value a person copies: a tap copies it, and the check says so.
struct CopyValue: View {
  let text: String
  let value: String
  let model: AppModel
  @State private var isCopied = false

  var body: some View {
    Button {
      model.copy(value)
      isCopied = true
      Task {
        try? await Task.sleep(for: .seconds(1.5))
        isCopied = false
      }
    } label: {
      HStack(spacing: Scale.sp6) {
        Text(text).truncationMode(.middle)
        Image(web: isCopied ? .check : .copy, size: Scale.iconMd).foregroundStyle(isCopied ? Token.green : Palette.secondary)
      }
      .frame(minHeight: 32)
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .sensoryFeedback(.success, trigger: isCopied) { _, new in new }
    .accessibilityHint("Copies it")
  }
}

struct LinkValue: View {
  let text: String
  let url: URL
  var icon: SessionDetails.Icon?

  var body: some View {
    Button { Platform.open(url) } label: {
      HStack(spacing: Scale.sp6) {
        if let icon { Image(web: icon == .pr ? .pr : .branch, size: Scale.iconLg).foregroundStyle(Palette.secondary) }
        Text(text).truncationMode(.middle)
        Image(web: .outward, size: Scale.iconSm).foregroundStyle(Palette.secondary)
      }
      .frame(minHeight: 32)
      .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .accessibilityAddTraits(.isLink)
  }
}

/// The schedules that wake one of the orchestrator's chats, with Run now and Pause or Resume.
private struct SessionSchedule: View {
  let session: Session
  let model: AppModel
  let chats: ChatList
  @SharedReader(.scheduledJobs) var jobs
  @State private var editing: ScheduledJob?

  var body: some View {
    let found = WakeableChat.list(chats.chats, in: session)
    let waking = jobs.filter { WakeableChat.isWoken(found, of: session, by: $0) }
    let offered = waking.isEmpty && !$jobs.isLoading && $jobs.loadError == nil ? WakeableChat.preferred(found) : nil
    Group {
      if !waking.isEmpty || offered != nil {
        DetailsCard(title: "Schedule") {
          ForEach(waking) { row($0) }
          if let offered {
            ActionRow(title: "New schedule", icon: .plus) {
              editing = ScheduledJob(
                id: "", machineID: session.daemonID, repoID: session.repoID, name: "", schedule: "0 9 * * 1-5", targetChatID: offered.id)
            }
          }
        }
      }
    }
    .phoneSheet(item: $editing, detents: [.large]) { job in JobSheet(model: model, job: job) { Task { try? await $jobs.load() } } }
  }

  func row(_ job: ScheduledJob) -> some View {
    let when = ScheduleDescription.describe(job.schedule, timezone: job.timezone)
    return HStack(spacing: Scale.sp10) {
      Button { editing = job } label: {
        HStack(spacing: Scale.sp10) {
          Image(web: .clock, size: Scale.iconXl).foregroundStyle(Palette.secondary)
          Text(ScheduleWords.startingWords(job.isEnabled ? when : "Paused, \(when)")).font(Face.body).foregroundStyle(Palette.title).multilineTextAlignment(.leading)
          Spacer()
        }
        .contentShape(Rectangle())
      }
      .buttonStyle(.plain)
      Menu {
        Button("Run now") { act { await model.runScheduleNow(job) } }
        Button(job.isEnabled ? "Pause" : "Resume") { act { await model.setScheduleEnabled(job, !job.isEnabled) } }
      } label: { Image(web: .more, size: Scale.iconXl).foregroundStyle(Palette.secondary).frame(width: Phone.target, height: Phone.target) }
        .accessibilityLabel("Actions for \(job.name)")
    }
    .padding(.leading, Scale.sp16)
    .padding(.trailing, Scale.sp4)
    .frame(minHeight: 52)
  }

  func act(_ write: @escaping @MainActor () async -> Void) {
    Task {
      await write()
      try? await $jobs.load()
    }
  }
}
