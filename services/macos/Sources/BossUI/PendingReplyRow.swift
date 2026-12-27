import BossClient
import BossCore
import SwiftUI

/// A reply the transcript does not have yet: the person's bubble, and under a held one where it
/// stands and what can be done about it.
struct PendingReplyRow: View {
  let entry: OutboxEntry
  var files: [ShownFile] = []
  let isAnswerableHere: Bool
  let isAgentWorking: Bool
  let perform: (ReplyNote.Action) -> Void

  var body: some View {
    if let note = entry.note(isAnswerableHere: isAnswerableHere, isAgentWorking: isAgentWorking) {
      VStack(alignment: .trailing, spacing: Scale.sp6) {
        UserBubble(text: words, files: files, gap: 0)
        TrailingFraction(fraction: 0.75) { line(note) }
      }
      .padding(.bottom, Scale.sp24)
      .accessibilityElement(children: .contain)
    } else {
      UserBubble(text: words, files: files)
    }
  }

  /// The files show under the words, so the words name them no more.
  private var words: String { files.isEmpty ? entry.bubbleText : entry.original?.words ?? entry.text }

  private func line(_ note: ReplyNote) -> some View {
    HStack(alignment: .firstTextBaseline, spacing: Scale.sp10) {
      Text(note.reason.isEmpty ? note.status : "\(note.status) · \(note.reason)")
        .foregroundStyle(note.isProblem ? Token.red : Palette.secondary)
        .multilineTextAlignment(.trailing)
      ForEach(note.actions, id: \.self) { action in
        Button(action.title) { perform(action) }
          .buttonStyle(.plain)
          .foregroundStyle(Token.link)
          .linkCursor()
          .accessibilityLabel(entry.accessibilityLabel(for: action))
          .fixedSize()
      }
    }
    .font(.system(size: Scale.fsMini))
  }
}
