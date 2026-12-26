import BossClient
import Foundation
import Synchronization
import Testing

@testable import BossApp
@testable import BossUI

@MainActor
@Suite struct ReplyFilesTests {
  /// Holds every upload until the test releases it, answering with `answer`.
  final class Gate: ChatUploadChannel, @unchecked Sendable {
    let started = Mutex<[String]>([])
    let release = Mutex<[String: CheckedContinuation<Void, Never>]>([:])
    let answer: @Sendable (URL) -> UploadResult

    init(answer: @escaping @Sendable (URL) -> UploadResult) { self.answer = answer }

    func upload(_ file: URL, progress: @escaping @Sendable (Double) -> Void) async -> UploadResult {
      await withCheckedContinuation { c in
        started.withLock { $0.append(file.lastPathComponent) }
        release.withLock { $0[file.lastPathComponent] = c }
      }
      return answer(file)
    }

    func open(_ name: String) { release.withLock { $0.removeValue(forKey: name) }?.resume() }
    func close() async {}
  }

  func urls(_ n: Int) -> [URL] { (1...n).map { URL(fileURLWithPath: "/tmp/f\($0).txt") } }

  /// Waits for the uploads' tasks to reach `done`.
  func until(_ done: () -> Bool) async {
    for _ in 0..<500 where !done() { try? await Task.sleep(for: .milliseconds(5)) }
  }

  @Test func fourFilesUploadAtOnceAndTheFifthWaitsItsTurn() async {
    let gate = Gate { .uploaded(id: "id-\($0.lastPathComponent)") }
    let files = ReplyFiles(route: .uploads(gate))
    files.add(urls(5))
    await until { gate.started.withLock { $0.count } == 4 }

    #expect(Set(gate.started.withLock { $0 }) == ["f1.txt", "f2.txt", "f3.txt", "f4.txt"])
    #expect(files.items.last?.phase == .queued)
    #expect(files.isUploading)

    gate.open("f1.txt")
    await until { gate.started.withLock { $0.count } == 5 }
    #expect(files.items.first?.phase == .ready("id-f1.txt"))
    #expect(gate.started.withLock { $0.last } == "f5.txt")
  }

  @Test func aSendTakesTheFinishedFilesAndDropsTheFailedOnes() async {
    let gate = Gate { $0.lastPathComponent == "f2.txt" ? .failed("Too big.") : .uploaded(id: "id-\($0.lastPathComponent)") }
    let files = ReplyFiles(route: .uploads(gate))
    files.add(urls(3))
    await until { gate.started.withLock { $0.count } == 3 }
    gate.open("f1.txt")
    gate.open("f2.txt")
    await until { !files.items.prefix(2).contains { if case .uploading = $0.phase { true } else { false } } }

    let taken = files.take()

    #expect(taken.map(\.phase) == [.ready("id-f1.txt")])
    #expect(files.items.map(\.name) == ["f3.txt"])
    files.putBack(taken)
    #expect(files.items.map(\.name) == ["f1.txt", "f3.txt"])
  }

  @Test func aLocalAgentGetsEachFileAsItsPathAtOnce() {
    let files = ReplyFiles(route: .paths)
    files.add(urls(2))

    #expect(files.items.map(\.phase) == [.ready("/tmp/f1.txt"), .ready("/tmp/f2.txt")])
    #expect(!files.isUploading)
  }
}
