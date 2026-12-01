import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// The details panel: properties, services, labels and why the session is here.
struct InspectorView: View {
  let session: Session
  let model: AppModel
  @SharedReader(.machines) var machines
  @Dependency(\.date.now) var now

  var machine: Machine? { machines.first { $0.id == session.daemonID } ?? (machines.count == 1 ? machines.first : nil) }

  @State var isLabelPickerShown = false

  /// The web's Details groups (features/sessions/lib/sessionDetails.ts GROUPS): what the session is
  /// doing, its pull request, its git state, its agent and its times; then services, labels and why
  /// it is here.
  var body: some View {
    Form {
      Section("Status") {
        LabeledContent("Status") {
          StatusPill(status: session.status)
        }
        if session.confidence != .unspecified {
          LabeledContent("Confidence", value: confidenceText)
        }
        if session.checks != .unknown {
          LabeledContent("Checks") {
            // The same pill as Status, as the web's checks chip.
            StatusPill(text: checksText, intent: checksIntent, spinner: session.checks == .pending)
          }
        }
        if let n = session.chatCount, n > 0 { LabeledContent("Running", value: n == 1 ? "1 chat" : "\(n) chats") }
      }
      if session.prNumber != nil || session.trackerID != nil {
        Section("Pull request") {
          if let pr = session.prNumber {
            LabeledContent("Pull request") {
              if let url = session.prLink {
                Link(String("#\(pr)"), destination: url).linkCursor()
              } else {
                Text(verbatim: "#\(pr)")
              }
            }
            if !session.prAuthorLogin.isEmpty { LabeledContent("Author", value: session.prAuthorLogin) }
            LabeledContent("Size", value: "+\(session.prAddedLines) −\(session.prDeletedLines) · \(session.prChangedFiles) files")
          }
          if let t = session.trackerID {
            LabeledContent("Tracker") {
              if let url = session.trackerLink { Link(t, destination: url).linkCursor() } else { Text(t) }
            }
          }
        }
      }
      Section("Git") {
        LabeledContent("Repository", value: session.repoDisplayName)
        LabeledContent("Branch") { Text(session.branchName).font(Typography.mono).lineLimit(1).truncationMode(.middle) }
        if !session.prTargetBranch.isEmpty {
          LabeledContent("Target branch") { Text(session.prTargetBranch).font(Typography.mono).lineLimit(1) }
        }
        if !session.prHeadSHA.isEmpty {
          LabeledContent("Head") { Text(String(session.prHeadSHA.prefix(7))).font(Typography.mono) }
        }
      }
      if !session.agentName.isEmpty || machine != nil {
        Section("Agent") {
          if !session.agentName.isEmpty { LabeledContent("Agent", value: session.agentName) }
          if let m = machine {
            LabeledContent("Daemon") {
              HStack(spacing: 4) {
                Circle().fill(m.isOnline ? Color.bossSuccess : Palette.secondary).frame(width: 6, height: 6)
                Text(m.hostname)
              }
            }
          }
        }
      }
      if session.createdAt != nil || session.updatedAt != nil {
        Section("Activity") {
          if let c = session.createdAt { LabeledContent("Started", value: RelativeTime.since(c, now: now) + " ago").help(c.formatted()) }
          if let u = session.updatedAt { LabeledContent("Updated", value: RelativeTime.updated(u, now: now)).help(u.formatted()) }
        }
      }
      if session.hasServeCommand {
        Section("Services") {
          ForEach(session.safeServiceLinks, id: \.url) { link in
            Link(link.label, destination: link.url).linkCursor()
          }
          Button(session.isServeRunning ? "Stop serving" : "Start serving") {
            model.setServing(session, !session.isServeRunning)
          }
        }
      }
      Section("Labels") {
        ForEach(session.labels) { l in
          Label { Text(l.name) } icon: { Circle().fill(Color(hex: l.color) ?? Palette.secondary).frame(width: 8, height: 8) }
        }
        Button { isLabelPickerShown = true } label: { Label("Add label", web: .tag) }
          .buttonStyle(.plain)
          .foregroundStyle(Palette.secondary)
          .tokenPopover(isPresented: $isLabelPickerShown, arrowEdge: .bottom) { LabelPickerView(session: session, model: model) }
      }
      if let why = why {
        Section("Why it’s here") {
          Text(why).fixedSize(horizontal: false, vertical: true)
        }
      }
    }
    .tokenForm()
    .font(Typography.row)
  }

  var why: String? {
    if !session.attention.sentence.isEmpty { return session.attention.sentence }
    return session.attention.loweredBy.first
  }

  var confidenceText: String {
    switch session.confidence {
    case .high: "High"
    case .moderate: "Moderate"
    case .low: "Low"
    case .blocked: "Blocked"
    case .cannotAssess: "Cannot assess"
    case .unspecified: "No confidence yet"
    }
  }

  var checksText: String {
    switch session.checks {
    case .pending: "Running"
    case .passed: "✓ Passing"
    case .failed: "× Failing"
    case .unknown: ""
    }
  }

  var checksIntent: DisplayIntent {
    switch session.checks {
    case .passed: .success
    case .failed: .danger
    default: .muted
    }
  }
}
