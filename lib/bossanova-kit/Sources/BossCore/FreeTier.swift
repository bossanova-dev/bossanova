/// What the Mac app says about the free plan's machine limit. The sentence is the CLI's
/// (lib/bossalib/contract/cloud/freetier), and both are tested against one fixture.
public enum FreeTier {
  public static func refusedMessage(maxMachineCount: Int) -> String {
    "Free covers \(maxMachineCount) machines. Start Cloud ($9 a month per seat) to add this one, or remove one of your machines with `boss daemon remove <machine>` or in the web app."
  }
}
