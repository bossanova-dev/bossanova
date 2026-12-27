/// What the Mac app says about the free plan's computer limit. The CLI's sentence
/// (lib/bossalib/contract/cloud/freetier) names a command; an app never does.
public enum FreeTier {
  public static func refusedMessage(maxMachineCount: Int) -> String {
    "Free covers \(maxMachineCount) computers. Start Cloud ($9 a month per seat) to add this one, or remove one of your computers in the web app."
  }
}
