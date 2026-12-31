import AppKit
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// One button of a card, with the key that runs it.
struct CardAction: Identifiable {
  let title: String
  let key: String
  var isEnabled = true
  let run: () -> Void
  var id: String { key }
  var cap: String { key == CardKeys.enter ? "↩" : key == CardKeys.escape ? "Esc" : key }
}

/// One need of the pass: what is asked, and a key for each thing to do about it.
struct CatchUpCard: View {
  let session: Session
  let need: Need
  let model: AppModel
  let keys: CardKeys
  /// The only one, so there is none to skip to.
  var isAlone = false
  @State var confirming: AskAction?
  @Dependency(\.date.now) var now

  var chatID: String { session.attention.targetChatID }
  /// A question is answered in the card where this Mac can read the chat that asked it.
  var isAnswerable: Bool { session.ask.map { $0.primary } == .answer && !chatID.isEmpty && model.capabilities.contains(.machineContent) }
  /// The question is what is read, and the session only says where it comes from.
  var isQuestion: Bool { need.task != nil || isAnswerable }

  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: Scale.sp10) {
        heading
        if let task = need.task {
          CardTask(
            task: task, session: session, model: model, keys: keys,
            actions: [CardAction(title: "Open chat", key: "o") { model.open(sessionID: session.id, tab: .chats, chatID: task.chatID) }] + always,
            isAlone: isAlone)
        } else if isAnswerable {
          CardQuestion(session: session, chatID: chatID, model: model, keys: keys, actions: [open("Open chat", key: "o")] + always, isAlone: isAlone)
        } else {
          facts
          if let confirming { confirm(confirming) } else { CardActions(needID: need.id, actions: own + always, stage: model.merges[session.id], keys: keys) }
        }
      }
      .padding(Scale.sp20)
      .frame(maxWidth: .infinity, minHeight: isAlone ? nil : CatchUpPanel.cardHeight, alignment: .topLeading)
      .environment(\.isAnswerBoxed, false)
    }
    .scrollBounceBehavior(.basedOnSize)
    .fixedSize(horizontal: false, vertical: true)
    .background(Palette.card)
    // Agent text is untrusted: its links open only when they are http, https or mailto.
    .environment(\.openURL, OpenURLAction { url in isSafeProseLink(url) ? .systemAction : .discarded })
    .accessibilityElement(children: .contain)
    .accessibilityLabel(session.displayTitle)
  }

  @ViewBuilder var heading: some View {
    HStack(spacing: Scale.sp8) {
      if let ask = session.ask { AskTag(kind: need.task == nil ? ask.kind : .question) }
      SessionReference(session: session).lineLimit(1).truncationMode(.tail)
      Spacer(minLength: 0)
      Text(RelativeTime.rowAge(need.task?.createdAt ?? session.updatedAt, now: now)).monospacedDigit()
    }
    .font(.system(size: Scale.fsMini))
    .foregroundStyle(Palette.secondary)
    if session.isNameLoading {
      LoadingName(seed: session.id, height: Scale.sp14).padding(.vertical, Scale.sp4)
    } else { title }
  }

  var title: some View {
    Text(session.displayTitle)
      .font(isQuestion ? .system(size: Scale.fs14, weight: .medium) : .system(size: Scale.fs18, weight: .semibold))
      .foregroundStyle(isQuestion ? Palette.body : Palette.title)
      .fixedSize(horizontal: false, vertical: true)
      .padding(.top, isQuestion ? -Scale.sp4 : 0)
  }

  /// A merge that is ready says no more than its checks and confidence do.
  var saysNoMore: Bool {
    session.ask?.kind == .merge && !session.attention.isUnverified && session.checks == .passed && session.confidence.mark != nil
  }

  @ViewBuilder var facts: some View {
    if let ask = session.ask, !ask.reason.isEmpty, !saysNoMore {
      Text(ask.reason).font(.system(size: Scale.fs14)).foregroundStyle(Palette.body).fixedSize(horizontal: false, vertical: true)
    }
    if session.prNumber != nil {
      VStack(alignment: .leading, spacing: Scale.sp8) {
        switch session.checks {
        case .passed: fact("Checks pass", .check, Token.green)
        case .failed: fact("Checks fail", .x, Token.red)
        case .pending: fact("Checks are running", .clock, Palette.secondary)
        case .unknown: EmptyView()
        }
        if let mark = session.confidence.mark {
          HStack(spacing: Scale.sp8) {
            ConfidenceIcon(glyph: mark.glyph).frame(width: Scale.iconLg)
            Text(mark.label)
          }
        }
        if session.prAddedLines + session.prDeletedLines > 0 {
          fact("+\(session.prAddedLines) −\(session.prDeletedLines) lines", .pr, Palette.secondary)
        }
      }
      .font(.system(size: Scale.fs14))
      .foregroundStyle(Palette.body)
      .padding(.top, Scale.sp4)
    }
  }

  func fact(_ text: String, _ icon: WebIconName, _ color: Color) -> some View {
    HStack(spacing: Scale.sp8) {
      Image(web: icon, size: Scale.iconLg).foregroundStyle(color)
      Text(text)
    }
  }

  /// What the ask offers, its own action first. One action has each key, so of several pages to
  /// open only the first shows, and every card ends on a reply, which opens the chat.
  var own: [CardAction] {
    guard let ask = session.ask else { return [open("Open", key: "o")] }
    var seen = Set<String>()
    return ([ask.primary] + ask.secondary.filter { $0 != .github } + [.reply]).map(action).filter { seen.insert($0.key).inserted }
  }

  func action(_ ask: AskAction) -> CardAction {
    let can = model.canPerform(ask, on: session)
    switch ask {
    case .merge: return CardAction(title: "Merge", key: SessionAction.merge.key, isEnabled: can) { confirming = .merge }
    case .resume: return CardAction(title: "Resume", key: SessionAction.resume.key, isEnabled: can) { confirming = .resume }
    case .sendToRepair:
      return CardAction(title: AskAction.sendToRepair.label, key: SessionAction.sendback.key, isEnabled: can) { model.sendBack(session, note: "") }
    case .reply, .openChat: return open("Reply", key: CardKeys.enter)
    case .openProof: return CardAction(title: ask.label, key: "o", isEnabled: can) { model.perform(ask, on: session) }
    default:
      return CardAction(title: ask.label, key: "o", isEnabled: can) {
        if let url = session.page(for: ask) { model.openExternal(url) } else { model.perform(ask, on: session) }
      }
    }
  }

  func open(_ title: String, key: String) -> CardAction {
    CardAction(title: title, key: key) { model.perform(.openChat, on: session) }
  }

  var always: [CardAction] {
    isAlone ? [] : [
      CardAction(title: "Not now", key: SessionAction.snooze.key, isEnabled: model.applies(.snooze, to: session)) { model.snooze(session) },
      CardAction(title: "Skip", key: "j") { model.catchUp?.finish(need.id, .skipped) },
    ]
  }

  /// Asked in the card rather than over it: Return does it, Esc does not.
  @ViewBuilder func confirm(_ action: AskAction) -> some View {
    let isMerge = action == .merge
    Text(verbatim: isMerge ? session.prNumber.map { "Merge PR #\($0)?" } ?? "Merge?" : "Resume the run?")
      .font(.system(size: Scale.fs14, weight: .medium))
      .foregroundStyle(Palette.title)
    CardActions(
      needID: need.id,
      actions: [
        CardAction(title: isMerge ? "Merge" : "Resume", key: CardKeys.enter) {
          confirming = nil
          if isMerge { model.merge(MergeRequest(session)) } else { model.resume(session) }
        },
        CardAction(title: "Cancel", key: CardKeys.escape) { confirming = nil },
      ], keys: keys)
  }
}

/// The question a session waits on, answered by a click or its number.
private struct CardQuestion: View {
  let session: Session
  let chatID: String
  let model: AppModel
  let keys: CardKeys
  let actions: [CardAction]
  let isAlone: Bool
  @SharedReader var transcript: Transcript
  @SharedReader var chats: ChatList
  @State var isAnswering = false
  @FocusState var isFocused: Bool

  init(session: Session, chatID: String, model: AppModel, keys: CardKeys, actions: [CardAction], isAlone: Bool) {
    self.session = session
    self.chatID = chatID
    self.model = model
    self.keys = keys
    self.actions = actions
    self.isAlone = isAlone
    _transcript = SharedReader(.transcript(session.id, chatID))
    _chats = SharedReader(.chats(session.id))
  }

  /// The words with their bold, italics and code drawn, a few lines of them being all there is room for.
  static func styled(_ words: String) -> AttributedString {
    (try? AttributedString(markdown: words, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(words)
  }

  var question: ChatQuestion? { transcript.lastQuestion }
  var canAnswer: Bool { model.capabilities.contains(.answerQuestions) }
  /// One asked only in words, which a message answers.
  var prose: (question: String, rest: String)? { question == nil ? transcript.askedInWords : nil }

  var body: some View {
    if question != nil { said(transcript.lastSaid) }
    if let question {
      QuestionDock(
        question: question, agent: AgentChoice.agentLabel(chats.chats.first { $0.id == chatID }?.agentName ?? ""), canAnswer: canAnswer,
        openTerminal: { model.open(sessionID: session.id, tab: .terminal, chatID: chatID) }, answer: answer)
        .id(question.asked)
        .disabled(isAnswering)
    } else {
      Text(Self.styled(prose?.question ?? session.attention.sentence.unquoted))
        .font(.system(size: Scale.fs18, weight: .semibold))
        .foregroundStyle(Palette.title)
        .fixedSize(horizontal: false, vertical: true)
      if let prose { said(prose.rest) }
      if prose != nil, canAnswer {
        OwnAnswer(prompt: "Write an answer", words: model.draft(.reply(chatID: chatID)), isFocused: $isFocused, takesFocus: isAlone, send: reply)
          .disabled(isAnswering)
      }
    }
    CardActions(needID: session.id, actions: actions, hasPrimary: false, keys: keys, digits: digits)
  }

  @ViewBuilder func said(_ words: String) -> some View {
    if !words.isEmpty { Text(Self.styled(words)).font(.system(size: Scale.fs14)).foregroundStyle(Palette.body).lineLimit(4) }
  }

  func reply(_ words: String) {
    guard !isAnswering else { return }
    isAnswering = true
    Task {
      if await model.reply(words, session: session, chatID: chatID) { model[draft: .reply(chatID: chatID)] = "" }
      isAnswering = false
    }
  }

  var digits: [CardAction] {
    if prose != nil, canAnswer { return [CardAction(title: "Write an answer", key: CardKeys.enter) { isFocused = true }] }
    guard let question, canAnswer, question.isAnswerable, !question.isMultiSelect, !isAnswering else { return [] }
    return question.options.indices.prefix(ChatQuestion.maxDigit).map { i in
      CardAction(title: question.options[i], key: "\(i + 1)") { answer(.option(i)) }
    }
  }

  func answer(_ answer: QuestionAnswer) {
    guard let question, !isAnswering else { return }
    isAnswering = true
    Task {
      await model.submit(answer, to: question, session: session, chatID: chatID)
      isAnswering = false
    }
  }
}

/// A card's buttons, the first filled, each with its key. A merge under way stands in Merge's place.
struct CardActions: View {
  let needID: String
  let actions: [CardAction]
  var stage: MergeStage?
  var hasPrimary = true
  let keys: CardKeys
  /// Keys whose buttons are elsewhere on the card.
  var digits: [CardAction] = []

  /// Once merged there is nothing left to do but see it.
  var live: [CardAction] {
    stage == nil ? (actions + digits).filter(\.isEnabled) : stage == .merged ? [] : actions.filter { $0.isEnabled && $0.key != SessionAction.merge.key }
  }

  var body: some View {
    let _ = keys.set(Dictionary(live.map { ($0.key, $0.run) }, uniquingKeysWith: { a, _ in a }), for: needID)
    FlowLayout(spacing: Scale.sp6) {
      if let stage { mark(stage) }
      ForEach(actions.filter { stage == nil || $0.key != SessionAction.merge.key }) { action in
        if hasPrimary, stage == nil, action.id == actions.first?.id {
          button(action).primaryButton(.large)
        } else {
          button(action).secondaryButton(.large)
        }
      }
    }
    .padding(.top, Scale.sp10)
    .disabled(stage == .merged)
  }

  func button(_ action: CardAction) -> some View {
    Button(action: action.run) {
      Text(action.title)
      Text(verbatim: action.cap).font(.system(size: Scale.fsMicro)).opacity(0.7)
    }
    .disabled(!action.isEnabled)
    .accessibilityLabel(action.title)
  }

  @ViewBuilder func mark(_ stage: MergeStage) -> some View {
    if stage == .merged {
      MergedMark()
    } else {
      HStack(spacing: Scale.sp6) {
        SpinningIcon(name: .spin, size: Scale.iconMd, color: Palette.secondary)
        Text("Merging")
      }
      .font(.system(size: Scale.fsSmall, weight: .medium))
      .foregroundStyle(Palette.secondary)
      .padding(.horizontal, Scale.sp12)
      .frame(height: Scale.hCtlLg)
    }
  }
}

/// The end: what came of it all, and whatever has come in since it began.
struct CaughtUp: View {
  let pass: CatchUp
  let fresh: [String]
  let model: AppModel
  let keys: CardKeys

  var body: some View {
    let isClear = fresh.isEmpty && pass.count(.skipped) == 0
    let next = { if fresh.isEmpty { model.catchUp = nil } else { model.beginCatchUp(fresh) } }
    let _ = keys.set([CardKeys.enter: next], for: nil)
    VStack(spacing: Scale.sp6) {
      Image(web: .check, size: Scale.iconXl)
        .foregroundStyle(Token.green)
        .frame(width: Scale.sp48, height: Scale.sp48)
        .background(Circle().fill(Token.green.opacity(0.14)))
      Text(isClear ? "Nothing needs you" : "You’re all caught up")
        .font(.system(size: Scale.fs18, weight: .semibold))
        .foregroundStyle(Palette.title)
        .padding(.top, Scale.sp8)
      if !pass.summary.isEmpty { Text(pass.summary) }
      if !fresh.isEmpty { Text("\(fresh.count) more \(fresh.count == 1 ? "needs" : "need") you since you began.") }
      Button(fresh.isEmpty ? "Done" : "Keep going", action: next)
        .primaryButton(.large)
        .padding(.top, Scale.sp16)
    }
    .font(.system(size: Scale.fs14))
    .foregroundStyle(Palette.secondary)
    .multilineTextAlignment(.center)
    .padding(.vertical, Scale.sp32)
    .padding(.horizontal, Scale.sp24)
    .frame(maxWidth: .infinity)
  }
}
