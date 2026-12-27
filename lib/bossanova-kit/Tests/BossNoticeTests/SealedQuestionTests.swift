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

@Test func keysSurviveBeingStored() throws {
  #expect(SharedContentKeys.decode(try SharedContentKeys.encode([ref: key])) == [ref: key])
}
