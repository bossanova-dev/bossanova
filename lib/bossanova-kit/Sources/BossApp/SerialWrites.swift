import Foundation

/// Runs async writes one after another in the order they were queued, so a later write never
/// finishes before an earlier one it should replace.
@MainActor
public final class SerialWrites {
  public init() {}

  private var last: Task<Void, Never>?

  public func enqueue(_ work: @escaping @MainActor () async -> Void) {
    let previous = last
    last = Task {
      await previous?.value
      await work()
    }
  }

  /// Waits for everything queued so far.
  public func drain() async { await last?.value }
}
