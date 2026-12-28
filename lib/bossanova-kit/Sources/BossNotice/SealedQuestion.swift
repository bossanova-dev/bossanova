import BossCore
import BossCrypto
import Foundation

/// The question a push notification carries. It is a serialized `ChatStatusDelta`, encrypted for the
/// person's own devices, which the server passes on without being able to read it. It is decoded by
/// hand because the generated messages do not fit in a notification extension's memory.
public struct SealedQuestion: Sendable, Equatable {
  public let chatID: String
  public let question: ChatQuestion

  /// Nil unless `payload` opens with one of `keys` and holds a question of `sessionID`.
  public init?(payload: String, sessionID: String, keys: [KeyRef: Data]) {
    guard let sealed = Data(base64Encoded: payload) else { return nil }
    let opened = SealedEnvelope.open(type: "bossanova.v1.ChatStatusDelta", message: sealed) { keys[$0] }
    guard let delta = try? ProtoFields(opened), delta.string(1) == sessionID, !delta.string(4).isEmpty,
      let body = delta.message(7), let question = ChatQuestion(body), !question.id.isEmpty
    else { return nil }
    chatID = delta.string(4)
    self.question = question
  }
}

/// The task a push notification carries, a serialized `HumanTaskNotice`, encrypted and read as a
/// `SealedQuestion` is.
public struct SealedTask: Sendable, Equatable {
  public let task: HumanTask
  /// Its details were too long for a notification.
  public let isCut: Bool

  /// Nil unless `payload` opens with one of `keys` and holds a task of `sessionID`.
  public init?(payload: String, sessionID: String, keys: [KeyRef: Data], now: Date = Date()) {
    guard let sealed = Data(base64Encoded: payload) else { return nil }
    let opened = SealedEnvelope.open(type: "bossanova.v1.HumanTaskNotice", message: sealed) { keys[$0] }
    guard let notice = try? ProtoFields(opened), notice.string(2) == sessionID, !notice.string(1).isEmpty, !notice.string(4).isEmpty else { return nil }
    task = HumanTask(
      id: notice.string(1), chatID: notice.string(3), title: notice.string(4), body: notice.string(5), options: notice.strings(6), createdAt: now)
    isCut = notice.bool(7)
  }
}

/// A protobuf message's fields by number, the last occurrence winning, as the format asks.
private struct ProtoFields {
  private var values: [UInt32: [ProtoWireValue]] = [:]

  init(_ data: Data) throws {
    for field in try ProtoWireReader.decodeFields(data) { values[field.number, default: []].append(field.value) }
  }

  func strings(_ number: UInt32) -> [String] {
    (values[number] ?? []).compactMap { if case .lengthDelimited(let data) = $0 { String(data: data, encoding: .utf8) } else { nil } }
  }

  func string(_ number: UInt32) -> String { strings(number).last ?? "" }

  func bool(_ number: UInt32) -> Bool {
    if case .varint(let value) = values[number]?.last { value != 0 } else { false }
  }

  func message(_ number: UInt32) -> Data? {
    if case .lengthDelimited(let data) = values[number]?.last { data } else { nil }
  }

  func has(_ number: UInt32) -> Bool { values[number] != nil }
}

extension ChatQuestion {
  /// Reads a wire `ChatQuestion`. One with tabs counts as taking several choices: one tap cannot
  /// answer either.
  fileprivate init?(_ data: Data) {
    guard let fields = try? ProtoFields(data) else { return nil }
    self.init(
      id: fields.string(3), title: fields.string(6), text: fields.string(1), options: fields.strings(2),
      isAnswerable: fields.bool(4), isMultiSelect: fields.bool(10) || fields.has(12), hasFreeText: fields.bool(13),
      kind: fields.string(5), detail: fields.string(7), warning: fields.string(8), isDetailTruncated: fields.bool(9))
  }
}
