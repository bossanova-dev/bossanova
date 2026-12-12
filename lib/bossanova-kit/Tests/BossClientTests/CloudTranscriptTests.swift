import BossCore
import BossProto
import Foundation
import Testing

@testable import BossClient

@Suite final class CloudTranscriptTests: Sendable {
  private static let sealedReason =
    "This transcript is end-to-end encrypted. This Mac can read it once it is a verified device."

  @Test("maps sealed transcript as unavailable without partial content @chat.AC293603")
  func sealedTranscriptFailsClosedWithoutPartialContent() {
    var message = Bossanova_V1_ChatMessage()
    message.role = "assistant"
    message.text = "secret reply that must never leak"

    var body = Bossanova_V1_SealedBody()
    body.sealedType = "bossanova.v1.GetChatTranscriptResponse"
    body.ciphertext = Data([0x01, 0x02, 0x03])

    var response = Bossanova_V1_ProxyGetChatTranscriptResponse()
    response.exists = true
    response.reason = "ignored reason"
    response.messages = [message]
    response.sealedBody = body

    let transcript = CloudBackend.transcript(from: response)
    #expect(!transcript.exists)
    #expect(transcript.messages.isEmpty)
    #expect(transcript.reason == Self.sealedReason)
  }

  @Test func sealedTranscriptWithEmptyBodiesStillFailsClosed() {
    var body = Bossanova_V1_SealedBody()
    body.sealedType = "bossanova.v1.GetChatTranscriptResponse"

    var response = Bossanova_V1_ProxyGetChatTranscriptResponse()
    response.exists = true
    response.sealedBody = body

    let transcript = CloudBackend.transcript(from: response)
    #expect(!transcript.exists)
    #expect(transcript.messages.isEmpty)
    #expect(transcript.reason == Self.sealedReason)
  }

  @Test func unsealedTranscriptMapsMessagesExistsAndReason() {
    var user = Bossanova_V1_ChatMessage()
    user.role = "user"
    user.text = "hello"

    var assistant = Bossanova_V1_ChatMessage()
    assistant.role = "assistant"
    assistant.text = "world"

    var response = Bossanova_V1_ProxyGetChatTranscriptResponse()
    response.exists = true
    response.messages = [user, assistant]

    let transcript = CloudBackend.transcript(from: response)
    #expect(transcript.exists)
    #expect(transcript.reason.isEmpty)
    #expect(transcript.messages.count == 2)
    #expect(transcript.messages[0].role == .user)
    #expect(transcript.messages[0].text == "hello")
    #expect(transcript.messages[1].role == .assistant)
    #expect(transcript.messages[1].text == "world")
  }

  @Test func unsealedMissingTranscriptPreservesReason() {
    var response = Bossanova_V1_ProxyGetChatTranscriptResponse()
    response.exists = false
    response.reason = "Transcript not created yet."

    let transcript = CloudBackend.transcript(from: response)
    #expect(!transcript.exists)
    #expect(transcript.messages.isEmpty)
    #expect(transcript.reason == "Transcript not created yet.")
  }
}
