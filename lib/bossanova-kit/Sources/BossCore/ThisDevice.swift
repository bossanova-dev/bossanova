/// What the app calls the device it runs on.
public enum ThisDevice {
  #if os(iOS)
  public static let words = "this iPhone"
  /// `words` at the start of a sentence.
  public static let subject = "This iPhone"
  public static let appName = "Bossanova for iPhone"
  #else
  public static let words = "this Mac"
  /// `words` at the start of a sentence.
  public static let subject = "This Mac"
  public static let appName = "Bossanova for Mac"
  #endif
}
