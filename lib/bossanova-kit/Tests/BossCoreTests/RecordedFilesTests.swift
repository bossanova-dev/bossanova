import BossCore
import Testing

@Suite struct RecordedFilesTests {
  @Test func theFilesComeOffTheFrontOfTheWords() {
    let turn = RecordedFiles("/tmp/bossd-chat-uploads-1000/upload-61.png /var/folders/x/T/bossd-chat-uploads-501/upload-7.csv Use these\nrates")
    #expect(turn.files.map(\.fileExtension) == ["png", "csv"])
    #expect(turn.files.map(\.isPicture) == [true, false])
    #expect(turn.files.first?.path == "/tmp/bossd-chat-uploads-1000/upload-61.png")
    #expect(turn.words == "Use these\nrates")
    #expect(RecordedFiles("/tmp/bossd-chat-uploads-1000/upload-61.png").words.isEmpty)
    #expect(RecordedFiles("[Image #1] What is this?").words == "What is this?")
  }

  @Test func otherWordsStayAsTheyAre() {
    for words in ["  Read /tmp/bossd-chat-uploads-1/upload-6.png first", "/boss-build UPL-12", "/etc/hosts is wrong", "[Draft] send it"] {
      #expect(RecordedFiles(words).files.isEmpty)
      #expect(RecordedFiles(words).words == words)
    }
  }
}
