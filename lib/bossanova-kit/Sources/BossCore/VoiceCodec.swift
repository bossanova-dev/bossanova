import Foundation

/// A moment of speech on its way from the watch to the iPhone, which turns it into words.
public struct VoiceChunk: Codable, Sendable, Equatable {
  /// One reply being spoken.
  public let talk: UUID
  public let index: Int
  public let sound: Data
  /// Nothing follows, so the answer holds the final words.
  public let isLast: Bool

  public init(talk: UUID, index: Int, sound: Data, isLast: Bool = false) {
    (self.talk, self.index, self.sound, self.isLast) = (talk, index, sound, isLast)
  }
}

/// Packs speech to a quarter of its size, as IMA ADPCM: four bits for the difference from the sample
/// before. Each packed piece starts afresh, so a lost one spoils no other. Apple's own AAC encoder
/// would be smaller, but holds back sound until it has a full frame.
public enum VoiceCodec {
  /// What the recogniser takes, one channel.
  public static let sampleRate = 16_000.0

  private static let steps: [Int32] = [
    7, 8, 9, 10, 11, 12, 13, 14, 16, 17, 19, 21, 23, 25, 28, 31, 34, 37, 41, 45, 50, 55, 60, 66, 73, 80, 88, 97, 107, 118, 130, 143, 157, 173,
    190, 209, 230, 253, 279, 307, 337, 371, 408, 449, 494, 544, 598, 658, 724, 796, 876, 963, 1060, 1166, 1282, 1411, 1552, 1707, 1878, 2066,
    2272, 2499, 2749, 3024, 3327, 3660, 4026, 4428, 4871, 5358, 5894, 6484, 7132, 7845, 8630, 9493, 10442, 11487, 12635, 13899, 15289, 16818,
    18500, 20350, 22385, 24623, 27086, 29794, 32767,
  ]
  private static let turns: [Int] = [-1, -1, -1, -1, 2, 4, 6, 8]

  private struct State {
    var last: Int32
    var step: Int

    /// The sample `code` stands for, following on from the last.
    mutating func follow(_ code: UInt8) -> Int16 {
      let size = steps[step]
      var change = size >> 3
      if code & 4 != 0 { change += size }
      if code & 2 != 0 { change += size >> 1 }
      if code & 1 != 0 { change += size >> 2 }
      last = min(max(last + (code & 8 != 0 ? -change : change), -32768), 32767)
      step = min(max(step + turns[Int(code & 7)], 0), steps.count - 1)
      return Int16(last)
    }

    func code(for sample: Int32) -> UInt8 {
      var gap = sample - last
      var code: UInt8 = gap < 0 ? 8 : 0
      gap = abs(gap)
      var size = steps[step]
      for bit: UInt8 in [4, 2, 1] {
        if gap >= size {
          code |= bit
          gap -= size
        }
        size >>= 1
      }
      return code
    }
  }

  /// `step` carries the loudness from one piece to the next, so none starts too coarse or too fine.
  public static func pack(_ samples: [Int16], step: inout Int) -> Data {
    guard let first = samples.first else { return Data() }
    var state = State(last: Int32(first), step: min(max(step, 0), steps.count - 1))
    let start = UInt16(bitPattern: first)
    var out = Data([UInt8(start & 255), UInt8(start >> 8), UInt8(state.step), UInt8(samples.count % 2)])
    var half: UInt8?
    for sample in samples {
      let code = state.code(for: Int32(sample))
      _ = state.follow(code)
      if let low = half {
        out.append(low | code << 4)
        half = nil
      } else {
        half = code
      }
    }
    if let half { out.append(half) }
    step = state.step
    return out
  }

  /// Empty for anything `pack` did not make.
  public static func unpack(_ data: Data) -> [Int16] {
    let bytes = [UInt8](data)
    guard bytes.count > 4, Int(bytes[2]) < steps.count else { return [] }
    var state = State(last: Int32(Int16(bitPattern: UInt16(bytes[0]) | UInt16(bytes[1]) << 8)), step: Int(bytes[2]))
    var out: [Int16] = []
    out.reserveCapacity((bytes.count - 4) * 2)
    for byte in bytes[4...] {
      out.append(state.follow(byte & 15))
      out.append(state.follow(byte >> 4))
    }
    if bytes[3] == 1 { out.removeLast() }
    return out
  }
}
