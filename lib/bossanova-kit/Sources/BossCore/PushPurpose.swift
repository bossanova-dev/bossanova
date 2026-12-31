/// What Apple's token for this phone is for.
public enum PushPurpose: Sendable {
  /// A notification when a session starts needing the person.
  case notification
  /// Updates to one Lock Screen card.
  case liveStatus
  /// Starting such a card while the app is closed.
  case liveStatusStart
}
