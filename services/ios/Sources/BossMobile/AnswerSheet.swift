import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// A session's question over the list: what the agent just said, then the chat's own question
/// card, so answering never means leaving the list. It closes once answered.
struct AnswerSheet: View {
  let session: Session
  let model: AppModel
  @SharedReader var chats: ChatList
  @Environment(\.dismiss) private var dismiss

  init(session: Session, model: AppModel) {
    self.session = session
    self.model = model
    _chats = SharedReader(.chats(session.id))
  }

  var chat: Chat? { chats.chats.first { $0.id == session.attention.targetChatID } }

  var body: some View {
    SheetFrame(title: "Answer", subtitle: [session.displayTitle, chat?.title ?? ""].filter { !$0.isEmpty }.joined(separator: " · ")) {
      ScrollView {
        QuestionPane(session: session, chat: chat, model: model) { dismiss() }.padding(Phone.gutter)
      }
      .scrollBounceBehavior(.basedOnSize)
      .scrollDismissesKeyboard(.interactively)
      .closesKeyboard()
    }
  }
}

/// What the agent said, what it asks, and the way into the conversation. The answer sheet and
/// Catch up both show it.
struct QuestionPane: View {
  let session: Session
  /// Nil until the session's chats are read.
  let chat: Chat?
  let model: AppModel
  /// Runs once the agent has the answer, and as the chat opens.
  let close: () -> Void
  @SharedReader var transcript: Transcript
  @State private var isSending = false
  @FocusState private var isFocused: Bool

  init(session: Session, chat: Chat?, model: AppModel, close: @escaping () -> Void) {
    self.session = session
    self.chat = chat
    self.model = model
    self.close = close
    _transcript = SharedReader(.transcript(session.id, session.attention.targetChatID))
  }

  var chatID: String { session.attention.targetChatID }
  var agent: String { AgentChoice.agentLabel(chat?.agentName ?? session.agentName) }
  /// The chat's own status says when a question is over; until it is read, the session asks.
  var question: ChatQuestion? { chat.map { $0.status == .question } ?? true ? transcript.lastQuestion : nil }

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp14) {
      if transcript.isAwaitingAnswer, $transcript.loadError == nil {
        LoadingNote("Loading the question…").padding(.vertical, Scale.sp32)
      } else {
        if question != nil, !transcript.lastSaid.isEmpty { AgentSaid(agent: agent, text: transcript.lastSaid) }
        if let error = $transcript.loadError { ErrorNote(error.localizedDescription) }
        if let q = question {
          QuestionCard(question: q, agent: agent, canAnswer: model.capabilities.contains(.answerQuestions),
            words: model.draft(.answer(chatID: chatID, questionID: q.id)), isFloating: false) {
            close()
            model.open(sessionID: session.id, tab: .terminal, chatID: chatID)
          } answer: { a in
            Keyboard.close()
            guard await model.submit(a, to: q, session: session, chatID: chatID) else { return false }
            close()
            return true
          }
          .id(q.asked)
        } else {
          reply
        }
      }
      OpenChatLink {
        close()
        model.open(sessionID: session.id, tab: .chats, chatID: chatID)
      }
    }
    .safeProseLinks()
  }

  /// A question asked only in words takes words back.
  var reply: some View {
    VStack(alignment: .leading, spacing: Scale.sp12) {
      let asked = transcript.askedInWords
      Text(LocalizedStringKey(asked?.question ?? session.attention.sentence.unquoted))
        .font(.title2.weight(.semibold)).foregroundStyle(Palette.title).fixedSize(horizontal: false, vertical: true)
      let said = asked?.rest ?? transcript.lastSaid
      if !said.isEmpty { AgentSaid(agent: agent, text: said) }
      OwnAnswer(prompt: "Write an answer", words: model.draft(.reply(chatID: chatID)), isFocused: $isFocused) { text in
        send {
          guard await model.reply(text, session: session, chatID: chatID) else { return false }
          model[draft: .reply(chatID: chatID)] = ""
          return true
        }
      }
      .disabled(isSending)
    }
  }

  func send(_ body: @escaping () async -> Bool) {
    guard !isSending else { return }
    Keyboard.close()
    isSending = true
    Task {
      if await body() { close() }
      isSending = false
    }
  }
}

/// The agent's last words, for context. A long message scrolls in place, so the answers stay near.
struct AgentSaid: View {
  let agent: String
  let text: String

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp6) {
      Text("\(agent) said").font(Face.miniMedium).foregroundStyle(Palette.secondary)
      ScrollView { Markdown(text: text).frame(maxWidth: .infinity, alignment: .leading) }
        .scrollBounceBehavior(.basedOnSize)
        .frame(maxHeight: 200)
        .fixedSize(horizontal: false, vertical: true)
    }
    .padding(Scale.sp16)
    .frame(maxWidth: .infinity, alignment: .leading)
    .card()
  }
}

extension View {
  /// Agent text is untrusted: its links open only when they are http, https or mailto.
  func safeProseLinks() -> some View {
    environment(\.openURL, OpenURLAction { isSafeProseLink($0) ? .systemAction : .discarded })
  }
}
