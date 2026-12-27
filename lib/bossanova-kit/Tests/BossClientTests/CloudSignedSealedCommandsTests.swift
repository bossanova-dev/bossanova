import BossCore
import BossCrypto
import BossProto
import Connect
import Foundation
import SwiftProtobuf
import Testing

@testable import BossClient

/// bossd admits `send_chat_message`, `answer_chat_question`, `create_session`, `create_cron_job`,
/// `update_cron_job`, `add_account` and `update_account` only signed and sealed
/// (`lib/bossalib/kit/daemoncaps/admission.go`), and checks the signature against the command it
/// receives, sealed body included (`verifyViewerCommandArm` in
/// `services/bossd/internal/streamseal/command.go`). So the Mac must seal first and sign the arm
/// bosso relays from the sealed request: the sealed body bytes it sent, and none of the plaintext
/// the seal removed.
@Suite struct CloudSignedSealedCommandsTests {
  private static func mac(responses: [String: Data] = [:]) throws -> SignedMac {
    var answered = Bossanova_V1_ProxyAnswerChatQuestionResponse()
    answered.isAnswered = true
    var bodies = ["ProxyAnswerChatQuestion": try answered.serializedData()]
    bodies.merge(responses) { _, new in new }
    return try SignedMac(
      session: SignedMac.session(id: "s1", daemonID: "d1", organizationID: "org-1"),
      daemons: [SignedMac.daemon("d1", organizationID: "org-1")],
      responses: bodies,
      contentKeys: FakeContentKeys())
  }

  /// The statement signs the sealed body the request carries and none of `plaintext`.
  private static func expectSignedOverSealedBody(
    _ statement: Bossanova_V1_ViewerCommandStatement, sealedBody: Bossanova_V1_SealedBody, hasSealedBody: Bool,
    plaintext: [String]
  ) throws {
    #expect(hasSealedBody, "the request left unsealed")
    #expect(sealedBody.ciphertext.isEmpty == false)
    let statementBytes = try statement.serializedData()
    #expect(statementBytes.range(of: sealedBody.ciphertext) != nil, "the signed arm does not carry the sealed body sent")
    for marker in plaintext {
      #expect(statementBytes.range(of: Data(marker.utf8)) == nil, "\(marker) was signed in plaintext")
    }
  }

  @Test func chatSendIsSignedOverTheSealedBodyItSends() async throws {
    let mac = try Self.mac()
    _ = try await mac.backend.sendMessage(sessionID: "s1", chatID: "c1", text: "marker-send")

    #expect(mac.procedures == ["ProxyGetSession", "ProxySendChatMessage"], "one session read serves the seal and the signature")
    let request = try mac.request("ProxySendChatMessage")
    let statement = try mac.statement(of: request)
    let sent = try mac.sent(Bossanova_V1_ProxySendChatMessageRequest.self, request)
    #expect(statement.daemonID == "d1")
    #expect(statement.viewerDeviceID == mac.keys.deviceID)
    #expect(statement.command == ViewerCommand.sendChatMessage(sent))
    let arm = statement.command.sendChatMessage
    try Self.expectSignedOverSealedBody(
      statement, sealedBody: arm.sealedBody, hasSealedBody: sent.hasSealedBody && arm.hasSealedBody, plaintext: ["marker-send"])
    #expect(arm.sealedBody == sent.sealedBody)
    #expect(arm.agentSessionID == "c1")
    #expect(arm.message.isEmpty)
    #expect(arm.submit && arm.wakeIfAsleep)
    #expect(arm.actingUserID.isEmpty && arm.attachmentUploadIds.isEmpty)
    #expect(sent.organizationID == "org-1")
  }

  /// bosso relays the authenticated user as the attachments' owner (`attachmentUploader`), the one
  /// it named when it minted this Mac's attach token.
  @Test func chatSendWithAttachmentsNamesTheUploaderBossoMintedTheTokenFor() async throws {
    var token = Bossanova_V1_IssueAttachTokenResponse()
    token.token = "tok"
    token.actingUserID = "usr_owner"
    let mac = try Self.mac(responses: ["IssueAttachToken": try token.serializedData()])
    _ = try await mac.backend.attachTokenProvider(
      sessionID: "s1", chatID: "c1", scope: .upload, viewerDeviceID: mac.keys.deviceID)()

    _ = try await mac.backend.sendMessage(sessionID: "s1", chatID: "c1", text: "see attached", uploadIDs: ["up_1", "up_2"])

    let request = try mac.request("ProxySendChatMessage")
    let statement = try mac.statement(of: request)
    let sent = try mac.sent(Bossanova_V1_ProxySendChatMessageRequest.self, request)
    #expect(statement.command == ViewerCommand.sendChatMessage(sent))
    #expect(statement.command.sendChatMessage.attachmentUploadIds == ["up_1", "up_2"])
    #expect(statement.command.sendChatMessage.actingUserID == "usr_owner")
    #expect(sent.actingUserID == "usr_owner")
  }

  @Test func chatSendWithAttachmentsAndNoKnownUploaderIsRefusedBeforeItLeaves() async throws {
    let mac = try Self.mac()
    let error = await #expect(throws: BackendError.self) {
      _ = try await mac.backend.sendMessage(sessionID: "s1", chatID: "c1", text: "", uploadIDs: ["up_1"])
    }
    #expect(error?.message == CloudBackend.attachmentOwnerUnknownMessage)
    #expect(mac.requests("ProxySendChatMessage").isEmpty)
  }

  @Test func answersAreSignedOverTheSealedBodyWithOnlyAnOptionInTheClear() async throws {
    let mac = try Self.mac()
    try await mac.backend.answerQuestion(sessionID: "s1", chatID: "c1", questionID: "q1", answer: .text("marker-answer"))
    try await mac.backend.answerQuestion(sessionID: "s1", chatID: "c1", questionID: "q2", answer: .option(2))

    let answers = mac.requests("ProxyAnswerChatQuestion")
    #expect(answers.count == 2)
    let text = try mac.statement(of: answers[0])
    let textSent = try mac.sent(Bossanova_V1_ProxyAnswerChatQuestionRequest.self, answers[0])
    #expect(text.command == ViewerCommand.answerChatQuestion(textSent))
    try Self.expectSignedOverSealedBody(
      text, sealedBody: text.command.answerChatQuestion.sealedBody,
      hasSealedBody: textSent.hasSealedBody && text.command.answerChatQuestion.hasSealedBody, plaintext: ["marker-answer"])
    #expect(text.command.answerChatQuestion.answer == nil)
    #expect(text.command.answerChatQuestion.questionID == "q1")

    let option = try mac.statement(of: answers[1])
    let optionSent = try mac.sent(Bossanova_V1_ProxyAnswerChatQuestionRequest.self, answers[1])
    #expect(option.command == ViewerCommand.answerChatQuestion(optionSent))
    #expect(option.command.answerChatQuestion.optionIndex == 2)
    #expect(option.command.answerChatQuestion.sealedBody == optionSent.sealedBody)
    for statement in [text, option] {
      #expect(statement.daemonID == "d1")
    }
  }

  @Test func aTasksAnswerIsSignedOverItsSealedBodyAndADismissalAndAHandOverAreSigned() async throws {
    let mac = try Self.mac()
    let task = HumanTask(id: "t1", chatID: "c1", title: "Which plan?")
    #expect(try await mac.backend.closeTask(task, sessionID: "s1", answer: "marker-answer"))
    #expect(try await mac.backend.closeTask(task, sessionID: "s1", answer: nil))

    let answer = try mac.request("ProxyAnswerHumanTask")
    let sent = try mac.sent(Bossanova_V1_ProxyAnswerHumanTaskRequest.self, answer)
    let statement = try mac.statement(of: answer)
    #expect(statement.command == ViewerCommand.answerHumanTask(sent))
    let arm = statement.command.answerHumanTask
    try Self.expectSignedOverSealedBody(
      statement, sealedBody: arm.sealedBody, hasSealedBody: sent.hasSealedBody && arm.hasSealedBody, plaintext: ["marker-answer"])
    #expect(sent.answer.isEmpty && arm.humanTaskID == "t1" && arm.agentSessionID == "c1")

    let dismissal = try mac.request("ProxyCancelHumanTask")
    let dismissed = try mac.sent(Bossanova_V1_ProxyCancelHumanTaskRequest.self, dismissal)
    #expect(try mac.statement(of: dismissal).command == ViewerCommand.cancelHumanTask(dismissed))

    try await mac.backend.assignTask(task, sessionID: "s1", to: OrganizationMember(id: "m1", name: "Sam", email: "", userID: "u-sam"))
    let handOver = try mac.request("ProxyAssignHumanTask")
    let handed = try mac.sent(Bossanova_V1_ProxyAssignHumanTaskRequest.self, handOver)
    #expect(try mac.statement(of: handOver).command == ViewerCommand.assignHumanTask(handed) && handed.assignee == "u-sam")
  }

  @Test func newSessionStreamOpensSignedOverTheSealedBodyItSends() async throws {
    let mac = try Self.mac()
    let repository = Repository(
      id: "r1", displayName: "repo", originURL: "git@example.com:repo.git", organizationID: "org-1",
      machineRepoIDs: ["d1": "repo-on-d1"])
    var request = NewSession(
      repository: repository, machineID: "d1", baseBranch: "main", title: "marker-title", firstMessage: "marker-plan")
    request.accountID = "acct-1"

    for try await _ in mac.backend.startSession(request) {}

    let stream = try mac.request("ProxyCreateSession")
    let statement = try mac.statement(of: stream)
    let input = try #require(mac.recorder.streamInputs.first { $0.path.hasSuffix("ProxyCreateSession") })
    let sent = try Bossanova_V1_ProxyCreateSessionRequest(serializedBytes: input.message)
    #expect(statement.daemonID == "d1")
    #expect(statement.viewerDeviceID == mac.keys.deviceID)
    #expect(statement.command == ViewerCommand.createSession(sent))
    let arm = statement.command.createSession
    try Self.expectSignedOverSealedBody(
      statement, sealedBody: arm.sealedBody, hasSealedBody: sent.hasSealedBody && arm.hasSealedBody,
      plaintext: ["marker-title", "marker-plan"])
    #expect(arm.repoID == "repo-on-d1")
    #expect(arm.baseBranch == "main")
    #expect(arm.accountID == "acct-1")
    #expect(arm.title.isEmpty && arm.plan.isEmpty)
  }

  @Test func cronWritesAreSignedOverTheSealedBodyWithOptionalPresenceKept() async throws {
    let mac = try Self.mac()
    let created = try await mac.backend.saveJob(
      ScheduledJob(id: "", machineID: "d1", name: "Nightly", prompt: "marker-prompt", schedule: "0 2 * * *"))
    _ = try await mac.backend.saveJob(
      ScheduledJob(id: "job_1", machineID: "d1", name: "Nightly", prompt: "marker-edit", schedule: "0 3 * * *"))
    try await mac.backend.setJobEnabled(
      ScheduledJob(id: "job_1", machineID: "d1", name: "Nightly", prompt: "", schedule: "0 3 * * *"), false)
    _ = created

    let createRequest = try mac.request("ProxyCreateCronJob")
    let create = try mac.statement(of: createRequest)
    let createSent = try mac.sent(Bossanova_V1_ProxyCreateCronJobRequest.self, createRequest)
    #expect(create.daemonID == "d1")
    #expect(create.command == ViewerCommand.createCronJob(createSent))
    try Self.expectSignedOverSealedBody(
      create, sealedBody: create.command.createCronJob.sealedBody,
      hasSealedBody: createSent.hasSealedBody && create.command.createCronJob.hasSealedBody, plaintext: ["marker-prompt"])
    #expect(create.command.createCronJob.name == "Nightly")
    #expect(create.command.createCronJob.schedule == "0 2 * * *")
    #expect(create.command.createCronJob.prompt.isEmpty)

    let updates = mac.requests("ProxyUpdateCronJob")
    #expect(updates.count == 2)
    let edit = try mac.statement(of: updates[0])
    let editSent = try mac.sent(Bossanova_V1_ProxyUpdateCronJobRequest.self, updates[0])
    #expect(edit.command == ViewerCommand.updateCronJob(editSent))
    try Self.expectSignedOverSealedBody(
      edit, sealedBody: edit.command.updateCronJob.sealedBody,
      hasSealedBody: editSent.hasSealedBody && edit.command.updateCronJob.hasSealedBody, plaintext: ["marker-edit"])
    #expect(edit.command.updateCronJob.id == "job_1")
    #expect(edit.command.updateCronJob.hasName && edit.command.updateCronJob.name == "Nightly")
    #expect(!edit.command.updateCronJob.hasPrompt, "the prompt travels sealed")

    let toggle = try mac.statement(of: updates[1])
    let toggleSent = try mac.sent(Bossanova_V1_ProxyUpdateCronJobRequest.self, updates[1])
    #expect(toggle.command == ViewerCommand.updateCronJob(toggleSent))
    #expect(toggle.command.updateCronJob.hasIsEnabled && !toggle.command.updateCronJob.isEnabled)
    #expect(!toggle.command.updateCronJob.hasName && !toggle.command.updateCronJob.hasSchedule)
    #expect(toggle.command.updateCronJob.sealedBody == toggleSent.sealedBody)
    #expect(toggle.daemonID == "d1")
  }

  @Test func accountWritesAreSignedOverTheSealedBodyWithNoSecretInTheClear() async throws {
    let mac = try Self.mac()
    try await mac.backend.addAgentAccount(
      machineID: "d1", provider: "claude", label: "marker-label", priority: 2, credential: Data("sk-marker-secret".utf8))
    try await mac.backend.updateAgentAccount(
      machineID: "d1", id: "acct_1", AgentAccountEdit(label: "marker-renamed", priority: 3, status: "disabled", allowedModels: ["opus"]))

    let addRequest = try mac.request("ProxyAddAgentAccount")
    let add = try mac.statement(of: addRequest)
    let addSent = try mac.sent(Bossanova_V1_ProxyAddAgentAccountRequest.self, addRequest)
    #expect(add.daemonID == "d1")
    #expect(add.command == ViewerCommand.addAccount(addSent))
    try Self.expectSignedOverSealedBody(
      add, sealedBody: add.command.addAccount.sealedBody,
      hasSealedBody: addSent.hasSealedBody && add.command.addAccount.hasSealedBody,
      plaintext: ["marker-label", "sk-marker-secret"])
    #expect(add.command.addAccount.provider == "claude")
    #expect(add.command.addAccount.priority == 2)
    #expect(add.command.addAccount.label.isEmpty && add.command.addAccount.credential.isEmpty)

    let updateRequest = try mac.request("ProxyUpdateAgentAccount")
    let update = try mac.statement(of: updateRequest)
    let updateSent = try mac.sent(Bossanova_V1_ProxyUpdateAgentAccountRequest.self, updateRequest)
    #expect(update.daemonID == "d1")
    #expect(update.command == ViewerCommand.updateAccount(updateSent))
    try Self.expectSignedOverSealedBody(
      update, sealedBody: update.command.updateAccount.sealedBody,
      hasSealedBody: updateSent.hasSealedBody && update.command.updateAccount.hasSealedBody,
      plaintext: ["marker-renamed", "opus"])
    #expect(update.command.updateAccount.id == "acct_1")
    #expect(update.command.updateAccount.hasPriority && update.command.updateAccount.priority == 3)
    #expect(update.command.updateAccount.hasStatus && update.command.updateAccount.status == "disabled")
    #expect(!update.command.updateAccount.hasLabel && update.command.updateAccount.allowedModels.isEmpty)
  }

  @Test func anAddedAgentsKeyIsSealedAndNeverLeavesInTheClear() async throws {
    let mac = try Self.mac()
    _ = try await mac.backend.saveAgent(machineID: "d1", .key(name: "goose", variable: "OPENAI_API_KEY", value: "sk-marker-key"))
    let request = try mac.request("ProxySaveAgent")
    let statement = try mac.statement(of: request)
    let sent = try mac.sent(Bossanova_V1_ProxySaveAgentRequest.self, request)
    #expect(statement.command == ViewerCommand.saveAgent(sent))
    let arm = statement.command.saveAgent
    try Self.expectSignedOverSealedBody(
      statement, sealedBody: arm.sealedBody, hasSealedBody: sent.hasSealedBody && arm.hasSealedBody, plaintext: ["sk-marker-key"])
    #expect(arm.name == "goose")

    let keyless = try SignedMac(daemons: [SignedMac.daemon("d1")])
    await #expect(throws: (any Error).self) {
      _ = try await keyless.backend.saveAgent(machineID: "d1", .key(name: "goose", variable: "OPENAI_API_KEY", value: "sk-marker-key"))
    }
    #expect(keyless.requests("ProxySaveAgent").isEmpty)
  }
}
