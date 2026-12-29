import BossClient
import BossCore
import BossProto
import Connect
import Foundation

/// When bossd's `WatchSessions` makes the app read again.
struct WatchPace: Sendable {
  /// The least time between two reads. A working agent changes its session several times a second.
  var gap: Duration = .seconds(1)
  /// The longest time between two reads, for the changes bossd does not report.
  var limit: Duration = .seconds(15)
}

extension LocalDaemonBackend {
  public func sessionChanges() -> AsyncThrowingStream<SessionList, Error>? {
    reads(onChangeOf: nil) { try await sessions() }
  }

  /// The session's chats, read again as bossd reports a change to one, or every two seconds from a
  /// bossd that cannot.
  public func chats(sessionID: String) -> AsyncThrowingStream<ChatList, Error> {
    let read: @Sendable () async throws -> ChatList = { try await chatList(sessionID: sessionID) }
    return AsyncThrowingStream { continuation in
      let task = Task {
        var last: ChatList?
        do {
          while !Task.isCancelled {
            var hasRead = false
            do {
              for try await list in reads(onChangeOf: sessionID, read) {
                hasRead = true
                if list != last { continuation.yield(list) }
                last = list
              }
            } catch let error as BackendError where error.kind == .unsupported {
              for try await list in Poll.every(.seconds(2), read) where list != last { continuation.yield(list) }
            } catch where !hasRead {
              throw error
            } catch {
              // bossd restarted; only one that stays away is a failure.
              try await Task.sleep(for: pace.gap)
            }
          }
          continuation.finish()
        } catch is CancellationError {
          continuation.finish()
        } catch {
          continuation.finish(throwing: error)
        }
      }
      continuation.onTermination = { _ in task.cancel() }
    }
  }

  private func chatList(sessionID: String) async throws -> ChatList {
    var lr = Bossanova_V1_ListChatsRequest()
    lr.sessionID = sessionID
    var sr = Bossanova_V1_GetChatStatusesRequest()
    sr.sessionID = sessionID
    async let list = client.listChats(request: lr, headers: [:])
    async let statuses = client.getChatStatuses(request: sr, headers: [:])
    let chats = try call(await list).chats.map(Chat.init)
    let byID = Dictionary(
      try call(await statuses).statuses.map { ($0.agentSessionID, $0) }, uniquingKeysWith: { a, _ in a })
    return ChatList(
      chats: chats.map { c in
        var c = c
        if let s = byID[c.id] { c.apply(s) }
        return c
      })
  }

  /// What `read` answers once the watch is open, after each change to the session, or to any where
  /// `sessionID` is nil, and when nothing has changed for a while. It fails as the watch ends.
  private func reads<Value: Sendable>(
    onChangeOf sessionID: String?, _ read: @escaping @Sendable () async throws -> Value
  ) -> AsyncThrowingStream<Value, Error> {
    let pace = pace
    return AsyncThrowingStream { continuation in
      let watch = client.watchSessions(headers: [:])
      // Holds one tick, so a change that comes during a read is read after it.
      let (ticks, tick) = AsyncStream<Void>.makeStream(bufferingPolicy: .bufferingNewest(1))
      let watching = Task {
        defer { tick.finish() }
        try watch.send(.init())
        for await result in watch.results() {
          switch result {
          case .headers: break
          case .message(let change):
            // The first names nothing: what changed before the watch was open has not been read.
            let isOurs = sessionID.map(change.sessionIds.contains) ?? true
            if change.sessionIds.isEmpty || isOurs { tick.yield() }
          case .complete(let code, let error, _):
            // A bossd without the call answers with a bare 404, which carries no error.
            if code == .unimplemented { throw BackendError.unsupported("Watching sessions") }
            throw (error as? ConnectError).map(Self.map) ?? BackendError(.offline, "Bossanova isn’t answering on this Mac.")
          }
        }
      }
      let task = Task {
        var timer: Task<Void, Error>?
        defer { timer?.cancel() }
        do {
          for await _ in ticks {
            timer?.cancel()
            continuation.yield(try await read())
            try await Task.sleep(for: pace.gap)
            timer = Task {
              try await Task.sleep(for: pace.limit - pace.gap)
              tick.yield()
            }
          }
          try await watching.value
          continuation.finish()
        } catch is CancellationError {
          continuation.finish()
        } catch {
          continuation.finish(throwing: error)
        }
      }
      continuation.onTermination = { _ in
        watching.cancel()
        task.cancel()
        watch.cancel()
      }
    }
  }
}
