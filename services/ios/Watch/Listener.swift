@preconcurrency import AVFoundation
import BossCore
import Observation
import WatchKit

/// Hears a reply: the watch's microphone, and the iPhone's ear for words. watchOS has no speech
/// recogniser an app can use, only a keyboard with a dictation button.
@MainActor
@Observable
final class Listener {
  enum Phase: Equatable {
    case starting, listening, finishing
    /// The iPhone can't hear just now, so the watch's own dictation takes over.
    case unavailable
  }

  private(set) var phase = Phase.starting
  private(set) var words = ""
  /// How loud the last moments were, oldest first, each from 0 to 1.
  private(set) var levels = [Double](repeating: 0, count: Listener.bars)

  static let bars = 15

  @ObservationIgnored private let talk = UUID()
  @ObservationIgnored private var engine: AVAudioEngine?
  @ObservationIgnored private var microphone: Microphone?
  @ObservationIgnored private var sent = 0
  @ObservationIgnored private var heardUpTo = -1
  @ObservationIgnored private var isStopped = false

  func start(canHear: Bool) async {
    #if DEBUG
      if WatchDemo.screen?.hasPrefix("type/") == true { return give(up: true) }
      if WatchDemo.screen != nil || WatchDemo.speech != nil { return act() }
    #endif
    guard canHear, PhoneLink.shared.isInReach, await AVAudioApplication.requestRecordPermission(), !isStopped else { return give(up: true) }
    do {
      let audio = AVAudioSession.sharedInstance()
      try audio.setCategory(.record, mode: .default)
      try audio.setActive(true)
      let engine = AVAudioEngine()
      let microphone = try Microphone { [weak self] piece in Task { @MainActor in self?.take(piece) } }
      microphone.install(on: engine.inputNode)
      engine.prepare()
      try engine.start()
      (self.engine, self.microphone, phase) = (engine, microphone, .listening)
      WKInterfaceDevice.current().play(.start)
    } catch { give(up: true) }
  }

  /// Stops, and gives back everything heard.
  func finish() async -> String {
    guard phase == .listening else { return words }
    phase = .finishing
    let rest = microphone?.rest() ?? Data()
    silence()
    let last = VoiceChunk(talk: talk, index: sent, sound: rest, isLast: true)
    if let reply = try? await PhoneLink.shared.ask(WatchRequest(.hear(last)), wait: .seconds(8)), let all = reply.words, !all.isEmpty { words = all }
    return words
  }

  func cancel() {
    isStopped = true
    silence()
  }

  private func take(_ piece: Microphone.Piece) {
    guard phase == .listening else { return }
    levels = levels.dropFirst() + [piece.level]
    guard !piece.sound.isEmpty else { return }
    let chunk = VoiceChunk(talk: talk, index: sent, sound: piece.sound)
    sent += 1
    Task {
      do {
        let reply = try await PhoneLink.shared.ask(WatchRequest(.hear(chunk)), wait: .seconds(12))
        if case .failed = reply.result { return give(up: false) }
        // Answers can cross, and an older one has fewer words.
        guard let words = reply.words, chunk.index > heardUpTo else { return }
        heardUpTo = chunk.index
        self.words = words
      } catch { give(up: false) }
    }
  }

  /// Hands over to the watch's own dictation, unless words are already here to send.
  private func give(up atOnce: Bool) {
    guard atOnce || (phase == .listening && words.isEmpty) else { return }
    silence()
    phase = .unavailable
  }

  private func silence() {
    guard let engine else { return }
    engine.stop()
    engine.inputNode.removeTap(onBus: 0)
    (self.engine, microphone) = (nil, nil)
    try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
  }

  #if DEBUG
    /// A simulator hears nothing, so a script speaks.
    private func act() {
      phase = .listening
      WKInterfaceDevice.current().play(.start)
      Task {
        while phase == .listening, !isStopped {
          take(.init(sound: Data([0]), level: .random(in: 0.15...0.95)))
          try? await Task.sleep(for: .milliseconds(160))
        }
      }
    }
  #endif
}

/// Packs what the microphone hears into pieces small enough to send. It runs on the audio thread.
private final class Microphone: @unchecked Sendable {
  struct Piece: Sendable {
    /// Empty between pieces, when only the level is news.
    let sound: Data
    let level: Double
  }

  struct NoSound: Error {}

  /// Three pieces a second: words keep up with the voice, and the link is not flooded.
  private static let size = Int(VoiceCodec.sampleRate / 3)

  private let format: AVAudioFormat
  private let give: @Sendable (Piece) -> Void
  private let lock = NSLock()
  private var converter: AVAudioConverter?
  private var samples: [Int16] = []
  private var step = 0

  init(give: @escaping @Sendable (Piece) -> Void) throws {
    guard let format = AVAudioFormat(commonFormat: .pcmFormatInt16, sampleRate: VoiceCodec.sampleRate, channels: 1, interleaved: true) else { throw NoSound() }
    (self.format, self.give) = (format, give)
  }

  func install(on node: AVAudioInputNode) {
    node.installTap(onBus: 0, bufferSize: 2048, format: node.outputFormat(forBus: 0)) { @Sendable [self] buffer, _ in take(buffer) }
  }

  /// What is left over once the microphone is off.
  func rest() -> Data {
    lock.withLock {
      defer { samples = [] }
      return VoiceCodec.pack(samples, step: &step)
    }
  }

  private func take(_ buffer: AVAudioPCMBuffer) {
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
    guard error == nil, out.frameLength > 0, let heard = out.int16ChannelData?[0] else { return }
    let new = Array(UnsafeBufferPointer(start: heard, count: Int(out.frameLength)))
    let sound = lock.withLock { () -> Data in
      samples += new
      guard samples.count >= Self.size else { return Data() }
      defer { samples = [] }
      return VoiceCodec.pack(samples, step: &step)
    }
    give(Piece(sound: sound, level: Self.level(new)))
  }

  /// Loudness from 0 to 1, where quiet speech already shows.
  private static func level(_ samples: [Int16]) -> Double {
    let sum = samples.reduce(0.0) { $0 + pow(Double($1) / 32768, 2) }
    let decibels = 20 * log10(max((sum / Double(samples.count)).squareRoot(), 0.000_01))
    return min(max((decibels + 50) / 40, 0), 1)
  }
}
