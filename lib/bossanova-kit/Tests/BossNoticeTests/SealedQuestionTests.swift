import BossCore
import BossCrypto
import Foundation
import Testing

@testable import BossNotice

private let ref = KeyRef(scopeKind: .organization, scopeID: "org", version: 1)
private let key = Data(repeating: 7, count: 32)

private func payload(session: String) throws -> String {
  var question = ProtoWireWriter()
  question.writeStringField(1, "Which policy?")
  question.writeStringField(2, "Exponential")
  question.writeStringField(2, "Fixed")
  question.writeStringField(3, "q1")
  question.writeBoolField(4, true)
  question.writeBoolField(13, true)
  var delta = ProtoWireWriter()
  delta.writeStringField(1, session)
  delta.writeStringField(4, "chat")
  delta.writeMessageField(7, question.data)
  delta.writeBoolField(8, true)
  return try SealedEnvelope.seal(type: "bossanova.v1.ChatStatusDelta", message: delta.data, key: key, ref: ref).base64EncodedString()
}

@Test func opensAQuestionSealedForThisPhone() throws {
  let sealed = try payload(session: "s1")
  let asked = try #require(SealedQuestion(payload: sealed, sessionID: "s1", keys: [ref: key]))
  #expect(asked.chatID == "chat")
  #expect(asked.question == ChatQuestion(id: "q1", text: "Which policy?", options: ["Exponential", "Fixed"], hasFreeText: true))
  #expect(SealedQuestion(payload: sealed, sessionID: "s1", keys: [:]) == nil, "no key")
  #expect(SealedQuestion(payload: sealed, sessionID: "another", keys: [ref: key]) == nil, "another session's question")
}

@Test("a phone opens a task sealed for it @human-tasks.AC554003") func opensATaskSealedForThisPhone() throws {
  var notice = ProtoWireWriter()
  for (field, text) in [(1, "t1"), (2, "s1"), (3, "chat"), (4, "Which plan?"), (5, "Why it matters."), (6, "Pro"), (6, "Free")] as [(UInt32, String)] {
    notice.writeStringField(field, text)
  }
  let sealed = try SealedEnvelope.seal(type: "bossanova.v1.HumanTaskNotice", message: notice.data, key: key, ref: ref)
  #expect(String(data: sealed, encoding: .isoLatin1)?.contains("Which plan?") == false)
  let now = Date(timeIntervalSince1970: 0)
  let asked = try #require(SealedTask(payload: sealed.base64EncodedString(), sessionID: "s1", keys: [ref: key], now: now))
  #expect(asked.task == HumanTask(id: "t1", chatID: "chat", title: "Which plan?", body: "Why it matters.", options: ["Pro", "Free"], createdAt: now))
  #expect(!asked.isCut)
  #expect(SealedTask(payload: sealed.base64EncodedString(), sessionID: "another", keys: [ref: key]) == nil, "another session's task")
  #expect(SealedTask(payload: try payload(session: "s1"), sessionID: "s1", keys: [ref: key]) == nil, "a chat's question")
}

@Test func keysSurviveBeingStored() throws {
  #expect(SharedContentKeys.decode(try SharedContentKeys.encode([ref: key])) == [ref: key])
}
