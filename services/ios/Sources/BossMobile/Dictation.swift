import AVFoundation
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
  private var settled = ""
  private var guess = ""

  static let bars = 30

  @ObservationIgnored private var engine: AVAudioEngine?
  @ObservationIgnored private var analyzer: SpeechAnalyzer?
  @ObservationIgnored private var input: AsyncStream<AnalyzerInput>.Continuation?
  @ObservationIgnored private var reading: Task<Void, Never>?
  /// Goes up with every start and stop, so a start that was overtaken gives up.
  @ObservationIgnored private var turn = 0

  var words: String { (settled + guess).trimmingCharacters(in: .whitespacesAndNewlines) }

  struct Failure: Error {
    let words: String
  }

  /// Starts listening. The first use can fetch the language from Apple before it starts.
  func start() async throws(Failure) {
    guard phase == .idle else { return }
    turn += 1
    let mine = turn
    (phase, settled, guess, startedAt) = (.preparing, "", "", nil)
    levels = Array(repeating: 0, count: Self.bars)
    if let script = ProcessInfo.processInfo.environment["BOSS_DEMO_SPEECH"] { return act(script) }
    do {
      if await !AVAudioApplication.requestRecordPermission() {
        throw Failure(words: "Bossanova can’t use the microphone. Allow it in Settings → Apps → Bossanova.")
      }
      guard let locale = await Self.locale() else { throw Failure(words: "Dictation isn’t available on this iPhone in your language.") }
      let transcriber = DictationTranscriber(locale: locale, preset: .progressiveLongDictation)
      if let request = try await AssetInventory.assetInstallationRequest(supporting: [transcriber]) { try await request.downloadAndInstall() }
      guard let format = await SpeechAnalyzer.bestAvailableAudioFormat(compatibleWith: [transcriber]) else {
        throw Failure(words: "Dictation isn’t available on this iPhone.")
      }
      guard mine == turn else { return }
      let (stream, input) = AsyncStream<AnalyzerInput>.makeStream()
      let analyzer = SpeechAnalyzer(modules: [transcriber])
      (self.analyzer, self.input) = (analyzer, input)
      reading = Task { [weak self] in
        do {
          for try await result in transcriber.results { self?.heard(String(result.text.characters), isFinal: result.isFinal) }
        } catch {}
      }
      try await analyzer.start(inputSequence: stream)
      guard mine == turn else { return }
      let tap = SpeechTap(format: format, input: input) { [weak self] level in Task { @MainActor in self?.heard(level) } }
      engine = try Self.listen(with: tap)
      (phase, startedAt) = (.listening, Date())
    } catch let failure as Failure {
      await end()
      throw failure
    } catch {
      await end()
      throw Failure(words: "Dictation couldn’t start: \(error.localizedDescription)")
    }
  }

  /// Hears `script` in place of the microphone, for a screenshot run: a simulator has no speech models.
  private func act(_ script: String) {
    (phase, startedAt) = (.listening, Date())
    reading = Task {
      for word in script.split(separator: " ") {
        heard(" " + word, isFinal: true)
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
    try? await analyzer?.finalizeAndFinishThroughEndOfInput()
    await reading?.value
    let words = words
    await end()
    return words
  }

  func cancel() { Task { await end() } }

  private func end() async {
    turn += 1
    silence()
    reading?.cancel()
    let last = analyzer
    (analyzer, reading, phase, startedAt) = (nil, nil, .idle, nil)
    await last?.cancelAndFinishNow()
  }

  private func silence() {
    if let engine {
      engine.stop()
      engine.inputNode.removeTap(onBus: 0)
      try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
    }
    engine = nil
    input?.finish()
    input = nil
  }

  private func heard(_ text: String, isFinal: Bool) {
    if isFinal { (settled, guess) = (settled + text, "") } else { guess = text }
  }

  private func heard(_ level: Double) {
    guard phase == .listening else { return }
    levels = levels.dropFirst() + [level]
  }

  private static func locale() async -> Locale? {
    if let mine = await DictationTranscriber.supportedLocale(equivalentTo: .current) { return mine }
    return await DictationTranscriber.supportedLocale(equivalentTo: Locale(identifier: "en_US"))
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

/// Turns sound into the shape the transcriber takes. It runs on the audio thread, one buffer at a time.
private final class SpeechTap: @unchecked Sendable {
  let format: AVAudioFormat
  let input: AsyncStream<AnalyzerInput>.Continuation
  let onLevel: @Sendable (Double) -> Void
  private var converter: AVAudioConverter?

  init(format: AVAudioFormat, input: AsyncStream<AnalyzerInput>.Continuation, onLevel: @escaping @Sendable (Double) -> Void) {
    (self.format, self.input, self.onLevel) = (format, input, onLevel)
  }

  func install(on node: AVAudioInputNode) {
    node.installTap(onBus: 0, bufferSize: 4096, format: node.outputFormat(forBus: 0)) { @Sendable [self] buffer, _ in take(buffer) }
  }

  private func take(_ buffer: AVAudioPCMBuffer) {
    onLevel(Self.level(buffer))
    if converter?.inputFormat != buffer.format { converter = AVAudioConverter(from: buffer.format, to: format) }
    let room = AVAudioFrameCount((Double(buffer.frameLength) * format.sampleRate / buffer.format.sampleRate).rounded(.up)) + 16
    guard let converter, let out = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: room) else { return }
    nonisolated(unsafe) var isTaken = false
    var error: NSError?
    converter.convert(to: out, error: &error) { _, status in
      status.pointee = isTaken ? .noDataNow : .haveData
      defer { isTaken = true }
      return isTaken ? nil : buffer
    }
    if error == nil, out.frameLength > 0 { input.yield(AnalyzerInput(buffer: out)) }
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
