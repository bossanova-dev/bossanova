import AVFoundation
import BossApp
import Observation
import Speech

/// Speech to words on this phone. Nothing recorded leaves it, and nothing is kept.
@MainActor
@Observable
final class Dictation {
  enum Phase: Equatable { case idle, preparing, listening, finishing }

  private(set) var phase = Phase.idle
  private(set) var startedAt: Date?
  /// How loud the last moments were, oldest first, each from 0 to 1.
  private(set) var levels = [Double](repeating: 0, count: Dictation.bars)
  /// What a screenshot run's script has said so far.
  private var acted = ""
  private var reader: SpeechReader?

  static let bars = 30

  @ObservationIgnored private var engine: AVAudioEngine?
  @ObservationIgnored private var acting: Task<Void, Never>?
  /// Goes up with every start and stop, so a start that was overtaken gives up.
  @ObservationIgnored private var turn = 0

  var words: String { reader?.words ?? acted.trimmingCharacters(in: .whitespacesAndNewlines) }

  struct Failure: Error {
    let words: String
  }

  /// Starts listening. The first use can fetch the language from Apple before it starts.
  func start() async throws(Failure) {
    guard phase == .idle else { return }
    turn += 1
    let mine = turn
    (phase, acted, startedAt) = (.preparing, "", nil)
    levels = Array(repeating: 0, count: Self.bars)
    if let script = ProcessInfo.processInfo.environment["BOSS_DEMO_SPEECH"] { return act(script) }
    do {
      if await !AVAudioApplication.requestRecordPermission() {
        throw Failure(words: "Bossanova can’t use the microphone. Allow it in Settings → Apps → Bossanova.")
      }
      let reader = try await SpeechReader.open()
      guard mine == turn else { return await reader.cancel() }
      self.reader = reader
      let tap = SpeechTap(reader) { [weak self] level in Task { @MainActor in self?.heard(level) } }
      engine = try Self.listen(with: tap)
      (phase, startedAt) = (.listening, Date())
    } catch let failure as Failure {
      await end()
      throw failure
    } catch let failure as SpeechReader.Failure {
      await end()
      throw Failure(words: failure.words)
    } catch {
      await end()
      throw Failure(words: "Dictation couldn’t start: \(error.localizedDescription)")
    }
  }

  /// Hears `script` in place of the microphone, for a screenshot run: a simulator has no speech models.
  private func act(_ script: String) {
    (phase, startedAt) = (.listening, Date())
    acting = Task {
      for word in script.split(separator: " ") {
        acted += " " + word
        for _ in 0..<3 {
          heard(Double.random(in: 0.1...0.9))
          try? await Task.sleep(for: .milliseconds(80))
        }
        if Task.isCancelled { return }
      }
    }
  }

  /// Stops listening and gives back everything heard.
  func finish() async -> String {
    guard phase == .listening else {
      await end()
      return ""
    }
    turn += 1
    phase = .finishing
    silence()
    await acting?.value
    let words = await reader?.finish() ?? words
    await end()
    return words
  }

  func cancel() { Task { await end() } }

  private func end() async {
    turn += 1
    silence()
    acting?.cancel()
    let last = reader
    (reader, acting, phase, startedAt) = (nil, nil, .idle, nil)
    await last?.cancel()
  }

  private func silence() {
    if let engine {
      engine.stop()
      engine.inputNode.removeTap(onBus: 0)
      try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
    }
    engine = nil
  }

  private func heard(_ level: Double) {
    guard phase == .listening else { return }
    levels = levels.dropFirst() + [level]
  }

  private static func listen(with tap: SpeechTap) throws -> AVAudioEngine {
    let audio = AVAudioSession.sharedInstance()
    try audio.setCategory(.record, mode: .default, options: .duckOthers)
    try audio.setActive(true)
    let engine = AVAudioEngine()
    tap.install(on: engine.inputNode)
    engine.prepare()
    try engine.start()
    return engine
  }
}

/// Hands the microphone's sound to the reader. It runs on the audio thread, one buffer at a time.
private final class SpeechTap: @unchecked Sendable {
  let reader: SpeechReader
  let onLevel: @Sendable (Double) -> Void

  init(_ reader: SpeechReader, onLevel: @escaping @Sendable (Double) -> Void) { (self.reader, self.onLevel) = (reader, onLevel) }

  func install(on node: AVAudioInputNode) {
    node.installTap(onBus: 0, bufferSize: 4096, format: node.outputFormat(forBus: 0)) { @Sendable [self] buffer, _ in
      onLevel(Self.level(buffer))
      reader.feed(buffer)
    }
  }

  /// Loudness from 0 to 1, where quiet speech already shows.
  private static func level(_ buffer: AVAudioPCMBuffer) -> Double {
    guard let samples = buffer.floatChannelData?[0], buffer.frameLength > 0 else { return 0 }
    var sum: Float = 0
    for i in 0..<Int(buffer.frameLength) { sum += samples[i] * samples[i] }
    let decibels = 20 * log10(Double(max((sum / Float(buffer.frameLength)).squareRoot(), 0.000_01)))
    return min(max((decibels + 50) / 40, 0), 1)
  }
}
