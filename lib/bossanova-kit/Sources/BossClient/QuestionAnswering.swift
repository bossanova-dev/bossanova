import BossCore

extension BossBackend {
  /// Answers `q`, and finds it again when the computer no longer knows it by that id. A prompt that
  /// counts down gets a new id each second from a computer on an older release, so the id read a
  /// moment ago is already out of date while the prompt is still up. Only the same prompt, word for
  /// word, is answered again: one that changed is the person's to read first.
  public func answer(_ q: ChatQuestion, _ answer: QuestionAnswer, sessionID: String, chatID: String) async throws {
    var id = q.id
    for _ in 0..<5 {
      do {
        return try await answerQuestion(sessionID: sessionID, chatID: chatID, questionID: id, answer: answer)
      } catch let error as BackendError where error.isQuestionGone {
        guard let now = try await transcript(sessionID: sessionID, chatID: chatID).lastQuestion, now.asked == q.asked else {
          throw BackendError.questionMovedOn
        }
        id = now.id
      }
    }
    throw BackendError.answerMissed
  }
}
