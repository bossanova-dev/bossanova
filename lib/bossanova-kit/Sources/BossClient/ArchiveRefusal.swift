import BossProto
import Connect

extension BackendError {
  /// The daemon's refusal to delete files held nowhere else, whose message says what would go;
  /// nil for any other failure.
  public static func archiveRefusal(_ e: ConnectError) -> BackendError? {
    let isRefusal = e.details.contains { $0.type == Bossanova_V1_ArchiveRefusal.protoMessageName }
    return isRefusal ? BackendError(.losesFiles, e.message ?? e.localizedDescription) : nil
  }
}
