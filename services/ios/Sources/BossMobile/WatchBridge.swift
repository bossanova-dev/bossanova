import BossApp
import BossClient
import BossCore
import Foundation
import Sharing
import UIKit

/// The Apple Watch app's way to everything: it reads what the watch shows, and does what the person
/// answers there. Only the iPhone is signed in and holds keys. iOS may have started the app just
/// for this, with nothing on screen.
@MainActor
public final class WatchBridge {
  /// Sends the watch what it should show. `isUrgent` also redraws its watch face.
  @MainActor
  protocol Watch: AnyObject {
    var hasApp: Bool { get }
    func show(_ state: WatchState, isUrgent: Bool)
  }

  private let model: AppModel
  private let watch: any Watch
  private let ears: any Ears
  private let isSignedIn: @MainActor () -> Bool
  /// Tells the person an answer given out of reach did not go.
  private let warn: @MainActor (_ title: String, _ body: String, _ sessionID: String, _ chatID: String) -> Void
  private var shown: WatchState?
  private var pushing: Task<Void, Never>?
  /// The chats read for the last state, kept while their sessions stay the same.
  private var known: [String: (session: Session, items: [WatchItem])] = [:]
  /// Requests by id, so one that arrives twice is done once.
  private var requests: [UUID: Task<WatchReply, Never>] = [:]
  private var order: [UUID] = []

  init(
    model: AppModel, watch: any Watch, ears: any Ears = WatchEars(), isSignedIn: @escaping @MainActor () -> Bool,
    warn: @escaping @MainActor (String, String, String, String) -> Void = PushRegistration.System.live.warn
  ) {
    (self.model, self.watch, self.ears, self.isSignedIn, self.warn) = (model, watch, ears, isSignedIn, warn)
  }

  /// Starts talking to the watch. Called as the app launches, before iOS hands over what is waiting.
  public static func live(model: AppModel, isSignedIn: @escaping @MainActor () -> Bool) -> WatchBridge {
    let radio = WatchRadio()
    let bridge = WatchBridge(model: model, watch: radio, isSignedIn: isSignedIn)
    radio.start(bridge)
    return bridge
  }

  // MARK: What the watch shows

  /// The app's own list changed, or the account did.
  func changed(_ sessions: [Session]) {
    guard watch.hasApp else { return }
    pushing?.cancel()
    pushing = Task {
      // Changes come in bursts.
      try? await Task.sleep(for: .milliseconds(400))
      if !Task.isCancelled { push(await state(of: sessions)) }
    }
  }

  /// The person signed out, so nothing of theirs stays on the watch.
  func signedOut() {
    pushing?.cancel()
    known = [:]
    push(WatchState(isSignedIn: false, asOf: Date()))
  }

  /// The watch app was installed, or its watch paired, after the last state was made.
  func watchChanged() {
    shown = nil
    Task { _ = await refresh() }
  }

  private func push(_ state: WatchState) {
    guard watch.hasApp, !state.says(sameAs: shown) else { return }
    let isUrgent = state.needsCount != shown?.needsCount || state.needs.first?.mark != shown?.needs.first?.mark
    shown = state
    watch.show(state, isUrgent: isUrgent)
  }

  /// Reads everything again.
  private func refresh() async -> WatchReply {
    guard isSignedIn() else {
      let state = WatchState(isSignedIn: false, asOf: Date())
      push(state)
      return WatchReply(state: state)
    }
    do {
      let backend = model.router.current
      async let list = backend.sessions()
      async let machines = backend.machines()
      let own = try await Set(machines.map(\.id))
      // A question can change while its session looks the same.
      known = known.filter { !$1.items.contains { [.question, .permission].contains($0.kind) && $0.taskID.isEmpty } }
      let state = await state(of: try await list.sessions.filter { own.contains($0.daemonID) })
      push(state)
      return WatchReply(state: state)
    } catch {
      return WatchReply(.failed(Self.plain(error)))
    }
  }

  func state(of sessions: [Session]) async -> WatchState {
    let (needs, working) = WatchState.sorted(sessions)
    let wanted = needs.prefix(WatchState.needsLimit) + working.prefix(WatchState.workingLimit)
    let backend = model.router.current
    let canAnswer = backend.capabilities.isSuperset(of: [.machineContent, .answerQuestions])
    let read = await withTaskGroup(of: (Session, [WatchItem]).self) { group in
      for s in wanted {
        if let k = known[s.id], k.session == s { continue }
        group.addTask { (s, await Self.items(s, backend: backend, canAnswer: canAnswer)) }
      }
      var read: [String: (session: Session, items: [WatchItem])] = [:]
      for await (s, items) in group { read[s.id] = (s, items) }
      return read
    }
    known = known.filter { id, k in wanted.contains { $0.id == id } }.merging(read) { $1 }
    func items(_ sessions: [Session]) -> [WatchItem] { sessions.flatMap { known[$0.id]?.items ?? [] } }
    let state = WatchState(
      needs: items(Array(needs.prefix(WatchState.needsLimit))), working: items(Array(working.prefix(WatchState.workingLimit))),
      needsCount: needs.count, workingCount: working.count, hears: await ears.isReady(), asOf: Date())
    // The list can say there is a question just before its chat does, so that one is read again.
    for (id, k) in known where WatchItem.lacksQuestion(k.items, of: k.session) { known[id] = nil }
    return state
  }

  private nonisolated static func items(_ s: Session, backend: any BossBackend, canAnswer: Bool) async -> [WatchItem] {
    let chats = await chats(of: s, backend: backend)
    let chat = asking(s, chats)
    // Tasks say everything themselves.
    let isRead = s.ask == nil || (s.ask?.kind == .question && s.needs.contains { $0.task == nil })
    let transcript = isRead ? await transcript(s, chat?.id ?? s.attention.targetChatID, backend: backend) : nil
    var items = WatchItem.all(s, chat: chat, chats: chats, transcript: transcript)
    if !canAnswer { for i in items.indices where items[i].phoneOnly.isEmpty { items[i].phoneOnly = "This iPhone can’t answer yet" } }
    return items
  }

  private nonisolated static func transcript(_ s: Session, _ chatID: String, backend: any BossBackend) async -> Transcript? {
    guard !chatID.isEmpty else { return nil }
    return try? await backend.transcript(sessionID: s.id, chatID: chatID, limit: 30)
  }

  /// The chat the session asks in, or the one last worked in.
  private nonisolated static func asking(_ s: Session, _ chats: [Chat]) -> Chat? {
    if !s.attention.targetChatID.isEmpty { return chats.first { $0.id == s.attention.targetChatID } }
    return chats.max { ($0.updatedAt ?? .distantPast) < ($1.updatedAt ?? .distantPast) }
  }

  private nonisolated static func chats(of s: Session, backend: any BossBackend) async -> [Chat] {
    let read = Task { () -> [Chat] in
      for try await list in backend.chats(sessionID: s.id) { return list.chats }
      return []
    }
    let limit = Task {
      try await Task.sleep(for: .seconds(4))
      read.cancel()
    }
    defer { limit.cancel() }
    return (try? await read.value) ?? []
  }

  // MARK: What the watch asks for

  /// Does it once, however often it arrives: a request the watch heard nothing back about is sent
  /// again by a slower way.
  func handle(_ request: WatchRequest) async -> WatchReply {
    if let same = requests[request.id] { return await same.value }
    let work = Task { await act(request.act) }
    requests[request.id] = work
    order.append(request.id)
    if order.count > 200 { requests[order.removeFirst()] = nil }
    return await work.value
  }

  /// One that waited for the iPhone, whose answer nobody is watching for.
  func handleLate(_ request: WatchRequest) async {
    let wasDone = requests[request.id] != nil
    let reply = await handle(request)
    guard !wasDone, case .answer(let item, _) = request.act, reply.result != .done else { return }
    let why = reply.result == .movedOn ? "It was no longer asking, so the answer from your watch wasn’t sent." : "The answer from your watch didn’t go through. Tap to answer here."
    warn(item.session, why, item.sessionID, item.chatID)
  }

  private func act(_ act: WatchRequest.Act) async -> WatchReply {
    switch act {
    case .refresh: return await refresh()
    case .hear(let chunk):
      do { return WatchReply(words: try await ears.hear(chunk)) } catch { return WatchReply(.failed(error.words)) }
    case .answer(let item, let answer):
      guard isSignedIn() else { return WatchReply(.failed("Sign in on your iPhone first.")) }
      defer { Task { await answered() } }
      return WatchReply(await give(answer, to: item))
    }
  }

  private func answered() async {
    try? await SharedReader(.sessions).load()
    _ = await refresh()
  }

  private func give(_ answer: WatchAnswer, to item: WatchItem) async -> WatchReply.Result {
    let backend = model.router.current
    do {
      if !item.taskID.isEmpty { return try await close(item, answer, backend) }
      switch answer {
      case .dismiss: return .movedOn
      case .merge: return try await merge(item, backend)
      case .words(let words) where item.questionID.isEmpty: return try await say(words, item, backend)
      case .words(let words): return try await pick(item.takesSeveral ? .choices([], text: words) : .text(words), item, backend)
      case .choice(let i): return try await pick(.option(i), item, backend)
      case .choices(let chosen): return try await pick(.choices(chosen, text: ""), item, backend)
      }
    } catch let error as BackendError where error == .questionMovedOn || error.isQuestionGone {
      return .movedOn
    } catch {
      return .failed(Self.plain(error))
    }
  }

  /// Answers only the very question the watch showed.
  private func pick(_ answer: QuestionAnswer, _ item: WatchItem, _ backend: any BossBackend) async throws -> WatchReply.Result {
    let transcript = try await backend.transcript(sessionID: item.sessionID, chatID: item.chatID, limit: 30)
    guard let open = transcript.openQuestion,
      WatchItem(open, sessionID: item.sessionID, chatID: item.chatID, session: item.session, agent: item.agent).mark == item.mark
    else { return .movedOn }
    try await backend.answer(open, answer, sessionID: item.sessionID, chatID: item.chatID)
    return .done
  }

  /// Answers a task still open and still the reader's, or dismisses it. This reaches nothing else.
  private func close(_ item: WatchItem, _ answer: WatchAnswer, _ backend: any BossBackend) async throws -> WatchReply.Result {
    let session = try await backend.session(id: item.sessionID)
    guard let task = session.humanTasks.first(where: { $0.id == item.taskID }), session.isForReader(task),
      WatchItem(task, sessionID: item.sessionID, session: item.session, agent: item.agent).mark == item.mark
    else { return .movedOn }
    let words: String?
    switch answer {
    case .dismiss: words = nil
    case .words(let said): words = String(said.prefix(HumanTask.maxAnswer))
    case .choice(let i) where task.options.indices.contains(i): words = task.options[i]
    default: return .movedOn
    }
    return try await backend.closeTask(task, sessionID: item.sessionID, answer: words) ? .done : .movedOn
  }

  private func say(_ words: String, _ item: WatchItem, _ backend: any BossBackend) async throws -> WatchReply.Result {
    var chatID = item.chatID
    if chatID.isEmpty { 
      let session = try await backend.session(id: item.sessionID)
      chatID = await Self.asking(session, Self.chats(of: session, backend: backend))?.id ?? ""
    }
    guard !chatID.isEmpty else { return .failed("This session has no chat to reply to.") }
    let outcome = try await backend.sendMessage(sessionID: item.sessionID, chatID: chatID, text: words, uploadIDs: [])
    if outcome == .unconfirmed { return .failed("It may not have arrived. Check on your iPhone before sending it again.") }
    return .done
  }

  /// Merges only what the watch showed: the same commit, still ready.
  private func merge(_ item: WatchItem, _ backend: any BossBackend) async throws -> WatchReply.Result {
    let session = try await backend.session(id: item.sessionID)
    guard let ready = WatchItem(session), ready.kind == .merge, ready.head == item.head, ready.phoneOnly.isEmpty else { return .movedOn }
    let outcome = try await backend.merge(MergeRequest(session))
    return outcome.isMerged ? .done : .failed(outcome.text)
  }

  private static func plain(_ error: any Error) -> String { UndeliveredReason.text(error.localizedDescription) }
}
