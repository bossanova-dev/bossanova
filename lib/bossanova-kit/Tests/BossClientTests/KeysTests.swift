import BossCore
import Dependencies
import DependenciesTestSupport
import Foundation
import Observation
import Sharing
import Synchronization
import Testing

@testable import BossClient

@MainActor
@Suite struct KeysTests {
  func eventually(_ timeout: Duration = .seconds(3), _ condition: () -> Bool) async -> Bool {
    let clock = ContinuousClock()
    let end = clock.now.advanced(by: timeout)
    while clock.now < end {
      if condition() { return true }
      try? await Task.sleep(for: .milliseconds(20))
    }
    return condition()
  }

  @Test func twoReadersShareOneSubscription() async throws {
    let fake = FakeBackend(.preview)
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      @SharedReader(.chats("s-question")) var a
      @SharedReader(.chats("s-question")) var b
      #expect(await eventually { a.chats.count == 2 && b.chats.count == 2 })
      try await Task.sleep(for: .milliseconds(100))
      #expect(fake.chatSubscriptions == 1)
      _ = (a, b)
    }
  }

  /// Every menu and list of repositories and daemons reads in name order, whatever order the
  /// backend answers in.
  @Test func repositoriesAndMachinesReadInNameOrder() async throws {
    var world = FakeBackend.World()
    world.repositories = ["wondercanvas", "hummingbee-go", "Gigantic", "fresh-claim"].map {
      Repository(id: $0, displayName: $0, originURL: "https://github.com/acme/\($0)")
    }
    world.machines = ["kamikai", "delta", "Alpha"].map { Machine(id: $0, hostname: $0, isOnline: true) }
    try await withDependencies { $0.backend = BackendRouter(FakeBackend(world)) } operation: {
      @SharedReader(.repositories) var repositories
      @SharedReader(.machines) var machines
      #expect(await eventually { repositories.map(\.id) == ["fresh-claim", "Gigantic", "hummingbee-go", "wondercanvas"] })
      #expect(await eventually { machines.map(\.id) == ["Alpha", "delta", "kamikai"] })
    }
  }

  @Test func streamedChangesReachReaders() async throws {
    let fake = FakeBackend(.preview)
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      @SharedReader(.chats("s-working")) var list
      #expect(await eventually { list.chats.first?.status == .working })
      try await fake.stopChat(sessionID: "s-working", chatID: "c-w1")
      #expect(await eventually { list.chats.first?.status == .stopped })
    }
  }

  @Test func swappingTheBackendSwapsTheData() async throws {
    var other = FakeBackend.World()
    other.sessions = [Session(id: "local-only", title: "From the local daemon")]
    let router = BackendRouter(FakeBackend(.preview))
    try await withDependencies { $0.backend = router } operation: {
      @SharedReader(.sessions) var list
      #expect(await eventually { list.sessions.count == FakeBackend.World.preview.sessions.count })
      router.set(FakeBackend(other))
      #expect(await eventually { list.sessions.map(\.id) == ["local-only"] })
    }
  }

  @Test func aBackendThatCannotAnswerShowsNoneOfTheOldOnesData() async throws {
    let down = FakeBackend(FakeBackend.World())
    down.fail(with: BackendError(.offline, "bossd is not responding"))
    let router = BackendRouter(FakeBackend(.preview))
    try await withDependencies { $0.backend = router } operation: {
      @SharedReader(.sessions) var list
      @SharedReader(.session("s-merge")) var session
      #expect(await eventually { !list.sessions.isEmpty && session != nil })
      router.set(down)
      #expect(await eventually { list.sessions.isEmpty && session == nil })
      // Until the new backend answers the list reads as loading, never as an empty account.
      #expect(list.isAwaitingAnswer)
    }
  }

  @Test func aTranscriptReadsAsAwaitingUntilItsBackendAnswers() async throws {
    var world = FakeBackend.World.preview
    world.transcripts["c-await"] = Transcript(messages: [], exists: false)
    let down = FakeBackend(FakeBackend.World())
    down.fail(with: BackendError(.offline, "bossd is not responding"))
    let router = BackendRouter(FakeBackend(world))
    try await withDependencies { $0.backend = router } operation: {
      @SharedReader(.transcript("s-await", "c-await")) var transcript
      #expect(await eventually { !transcript.isAwaitingAnswer })
      router.set(down)
      // An empty chat and one whose read has not answered must not look alike.
      #expect(await eventually { transcript.isAwaitingAnswer })
    }
  }

  @Test func openingAChatReadsItsTranscriptOnce() async throws {
    var world = FakeBackend.World.preview
    world.transcripts["c-once"] = Transcript(messages: [ChatMessage(id: 1, role: .user, text: "hello")])
    let fake = FakeBackend(world)
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      @SharedReader(.transcript("s-once", "c-once")) var transcript
      #expect(await eventually { !transcript.messages.isEmpty })
      try await Task.sleep(for: .milliseconds(300))
      #expect(fake.transcriptReads == 1)
    }
  }

  @Test func aReaderIsLoadingUntilItsFirstReadAnswers() async throws {
    try await withDependencies { $0.backend = BackendRouter(FakeBackend(.preview)) } operation: {
      @SharedReader(.repositories) var repositories
      #expect($repositories.isLoading)
      #expect(await eventually { !$repositories.isLoading && !repositories.isEmpty })
    }
  }

  @Test func reopeningAChatShowsItsLastTranscriptAtOnce() async throws {
    var world = FakeBackend.World.preview
    world.transcripts["c-again"] = Transcript(messages: [ChatMessage(id: 1, role: .user, text: "hello")])
    let fake = FakeBackend(world)
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      do {
        @SharedReader(.transcript("s-again", "c-again")) var first
        #expect(await eventually { !first.messages.isEmpty })
      }
      fake.fail(with: BackendError(.offline, "bossd is not responding"))
      @SharedReader(.transcript("s-again", "c-again")) var again
      #expect(again.messages == [ChatMessage(id: 1, role: .user, text: "hello")])
    }
  }

  @Test func anotherBackendNeverShowsTheLastOnesTranscript() async throws {
    var world = FakeBackend.World.preview
    world.transcripts["c-mine"] = Transcript(messages: [ChatMessage(id: 1, role: .user, text: "private")])
    let down = FakeBackend(FakeBackend.World())
    down.fail(with: BackendError(.offline, "bossd is not responding"))
    let router = BackendRouter(FakeBackend(world))
    try await withDependencies { $0.backend = router } operation: {
      do {
        @SharedReader(.transcript("s-mine", "c-mine")) var first
        #expect(await eventually { !first.messages.isEmpty })
      }
      router.set(down)
      @SharedReader(.transcript("s-mine", "c-mine")) var again
      try await Task.sleep(for: .milliseconds(100))
      #expect(again.isAwaitingAnswer)
      #expect(again.messages.isEmpty)
    }
  }

  @Test func swappingTheBackendNotifiesObserversOfCurrent() {
    let router = BackendRouter(FakeBackend(.preview, capabilities: .all))
    let changed = Mutex(false)
    let before = withObservationTracking {
      router.current.capabilities
    } onChange: {
      changed.withLock { $0 = true }
    }
    #expect(before.contains(.machineContent))
    #expect(!changed.withLock { $0 })

    router.set(FakeBackend(.preview, capabilities: BackendCapabilities.all.subtracting(.machineContent)))
    #expect(changed.withLock { $0 })
    #expect(!router.current.capabilities.contains(.machineContent))
  }

  @Test func aFailingReadReportsAndRecovers() async throws {
    let fake = FakeBackend(.preview)
    fake.fail(with: BackendError(.offline, "offline"))
    try await withDependencies { $0.backend = BackendRouter(fake) } operation: {
      @SharedReader(.sessions) var list
      #expect(await eventually { $list.loadError != nil })
      fake.fail(with: nil)
      #expect(await eventually(.seconds(8)) { !list.sessions.isEmpty })
      _ = list
    }
  }
}

/// Apart from `KeysTests`, which holds the main actor.
@Suite struct LeavingReaderTests {
  /// Leaving a reader and telling it news each lock the reader's task and the router, which once froze
  /// the app for good. Off Swift's own threads, so that a freeze fails the test and not the whole run.
  @Test("readers that leave while reads fail freeze nothing @multi-surface-journeys.AC573601") func leavingAsNewsArrives() {
    let router = BackendRouter(FakeBackend(.preview))
    let id = ResourceID("test")
    let isDone = DispatchSemaphore(value: 0)
    Thread.detachNewThread {
      for round in 0..<400 {
        let readers = (0..<16).map { _ in Task.detached { for await _ in router.health(of: id) {} } }
        DispatchQueue.concurrentPerform(iterations: 32) { n in
          if n.isMultiple(of: 2) {
            readers[n / 2].cancel()
          } else {
            router.failed(id, BackendError(.offline, "\(round) \(n)"), generation: 0)
          }
        }
      }
      isDone.signal()
    }
    #expect(isDone.wait(timeout: .now() + 30) == .success)
  }
}
