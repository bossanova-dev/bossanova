import BossApp
import BossCore
import Foundation

/// Turns speech from the watch into words.
@MainActor
protocol Ears: AnyObject {
  /// Whether it can start at once.
  func isReady() async -> Bool
  /// Takes the next piece and gives back everything heard so far.
  func hear(_ chunk: VoiceChunk) async throws(SpeechReader.Failure) -> String
}

/// Reads one reply at a time with this iPhone's own dictation.
@MainActor
final class WatchEars: Ears {
  private var talk: UUID?
  private var opening: Task<SpeechReader, any Error>?
  private var pieces: [Int: VoiceChunk] = [:]
  private var next = 0
  private var closing: Task<Void, Never>?
  private var fetching: Task<Void, Never>?
  /// Stands in for speech in a screenshot run, as in `Dictation`.
  private let script = ProcessInfo.processInfo.environment["BOSS_DEMO_SPEECH"]

  func isReady() async -> Bool {
    if script != nil { return true }
    if await SpeechReader.isReady() { return true }
    // Until it is, the watch uses its own dictation. Asked only once there is a watch app.
    if fetching == nil { fetching = Task { await SpeechReader.prepare() } }
    return false
  }

  func hear(_ chunk: VoiceChunk) async throws(SpeechReader.Failure) -> String {
    if let script { return Self.act(script, chunk) }
    if talk != chunk.talk { start(chunk.talk) }
    pieces[chunk.index] = chunk
    closeLater()
    do {
      guard let reader = try await opening?.value, talk == chunk.talk else { return "" }
      feed(reader)
      guard chunk.isLast else { return reader.words }
      // The pieces before the last can still be on their way.
      for _ in 0..<20 where next <= chunk.index {
        try? await Task.sleep(for: .milliseconds(50))
        feed(reader)
      }
      let words = await reader.finish()
      if talk == chunk.talk { forget() }
      return words
    } catch let failure as SpeechReader.Failure {
      forget()
      throw failure
    } catch {
      forget()
      throw SpeechReader.Failure(words: "Your iPhone couldn’t listen: \(error.localizedDescription)")
    }
  }

  private func start(_ new: UUID) {
    stop()
    talk = new
    opening = Task { try await SpeechReader.open() }
  }

  private func feed(_ reader: SpeechReader) {
    while let piece = pieces.removeValue(forKey: next) {
      reader.feed(VoiceCodec.unpack(piece.sound), rate: VoiceCodec.sampleRate)
      next += 1
    }
  }

  /// The watch went out of reach, or its app was closed.
  private func closeLater() {
    closing?.cancel()
    closing = Task {
      try? await Task.sleep(for: .seconds(20))
      if !Task.isCancelled { stop() }
    }
  }

  private func stop() {
    let last = opening
    forget()
    Task { try? await last?.value.cancel() }
  }

  private func forget() {
    closing?.cancel()
    (talk, opening, pieces, next) = (nil, nil, [:], 0)
  }

  private static func act(_ script: String, _ chunk: VoiceChunk) -> String {
    let words = script.split(separator: " ")
    return (chunk.isLast ? words[...] : words.prefix(chunk.index + 1)).joined(separator: " ")
  }
}
