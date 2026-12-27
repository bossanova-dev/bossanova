@preconcurrency import AVFoundation
import Observation
import Speech

/// Turns sound, fed in as it comes, into words on this device. Nothing recorded leaves it, and
/// nothing is kept.
@MainActor
@Observable
public final class SpeechReader {
  public struct Failure: Error {
    public let words: String
    public init(words: String) { self.words = words }
  }

  private var settled = ""
  private var guess = ""

  @ObservationIgnored private let analyzer: SpeechAnalyzer
  @ObservationIgnored nonisolated private let input: AsyncStream<AnalyzerInput>.Continuation
  @ObservationIgnored nonisolated private let shaper: SoundShaper
  @ObservationIgnored private var reading: Task<Void, Never>?

  public var words: String { (settled + guess).trimmingCharacters(in: .whitespacesAndNewlines) }

  /// Whether `open` would start at once, with nothing to fetch. The status of the assets themselves
  /// says no until this app has asked for them once, though the language is there.
  public static func isReady() async -> Bool {
    guard let locale = await locale() else { return false }
    return await DictationTranscriber.installedLocales.contains { $0.identifier(.bcp47) == locale.identifier(.bcp47) }
  }

  /// Fetches the language, so a later `open` starts at once.
  public static func prepare() async {
    guard let locale = await locale() else { return }
    try? await AssetInventory.assetInstallationRequest(supporting: [transcriber(locale)])?.downloadAndInstall()
  }

  /// Starts reading. The first use fetches the language from Apple before it starts.
  public static func open() async throws -> SpeechReader {
    guard let locale = await locale() else { throw Failure(words: "Dictation isn’t available on this iPhone in your language.") }
    let transcriber = transcriber(locale)
    if let request = try await AssetInventory.assetInstallationRequest(supporting: [transcriber]) { try await request.downloadAndInstall() }
    guard let format = await SpeechAnalyzer.bestAvailableAudioFormat(compatibleWith: [transcriber]) else {
      throw Failure(words: "Dictation isn’t available on this iPhone.")
    }
    let (stream, input) = AsyncStream<AnalyzerInput>.makeStream()
    let reader = SpeechReader(SpeechAnalyzer(modules: [transcriber]), input, SoundShaper(format))
    reader.reading = Task { [weak reader] in
      do {
        for try await result in transcriber.results { reader?.heard(String(result.text.characters), isFinal: result.isFinal) }
      } catch {}
    }
    try await reader.analyzer.start(inputSequence: stream)
    return reader
  }

  private init(_ analyzer: SpeechAnalyzer, _ input: AsyncStream<AnalyzerInput>.Continuation, _ shaper: SoundShaper) {
    (self.analyzer, self.input, self.shaper) = (analyzer, input, shaper)
  }

  /// Takes sound in any shape, from any one thread.
  public nonisolated func feed(_ buffer: AVAudioPCMBuffer) {
    if let shaped = shaper.shape(buffer) { input.yield(AnalyzerInput(buffer: shaped)) }
  }

  /// Takes one channel of samples, as the watch sends them.
  public nonisolated func feed(_ samples: [Int16], rate: Double) {
    guard !samples.isEmpty, let format = AVAudioFormat(commonFormat: .pcmFormatInt16, sampleRate: rate, channels: 1, interleaved: true),
      let buffer = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: AVAudioFrameCount(samples.count)), let room = buffer.int16ChannelData?[0]
    else { return }
    buffer.frameLength = AVAudioFrameCount(samples.count)
    samples.withUnsafeBufferPointer { room.update(from: $0.baseAddress!, count: samples.count) }
    feed(buffer)
  }

  /// Reads what is left, and gives back everything heard.
  public func finish() async -> String {
    input.finish()
    try? await analyzer.finalizeAndFinishThroughEndOfInput()
    await reading?.value
    return words
  }

  public func cancel() async {
    input.finish()
    reading?.cancel()
    await analyzer.cancelAndFinishNow()
  }

  private func heard(_ text: String, isFinal: Bool) {
    if isFinal { (settled, guess) = (settled + text, "") } else { guess = text }
  }

  private static func transcriber(_ locale: Locale) -> DictationTranscriber { DictationTranscriber(locale: locale, preset: .progressiveLongDictation) }

  private static func locale() async -> Locale? {
    if let mine = await DictationTranscriber.supportedLocale(equivalentTo: .current) { return mine }
    return await DictationTranscriber.supportedLocale(equivalentTo: Locale(identifier: "en_US"))
  }
}

/// Turns sound into the shape the transcriber takes, one buffer at a time.
private final class SoundShaper: @unchecked Sendable {
  let format: AVAudioFormat
  private var converter: AVAudioConverter?

  init(_ format: AVAudioFormat) { self.format = format }

  func shape(_ buffer: AVAudioPCMBuffer) -> AVAudioPCMBuffer? {
    if converter?.inputFormat != buffer.format { converter = AVAudioConverter(from: buffer.format, to: format) }
    let room = AVAudioFrameCount((Double(buffer.frameLength) * format.sampleRate / buffer.format.sampleRate).rounded(.up)) + 16
    guard let converter, let out = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: room) else { return nil }
    nonisolated(unsafe) var isTaken = false
    var error: NSError?
    converter.convert(to: out, error: &error) { _, status in
      status.pointee = isTaken ? .noDataNow : .haveData
      defer { isTaken = true }
      return isTaken ? nil : buffer
    }
    return error == nil && out.frameLength > 0 ? out : nil
  }
}
