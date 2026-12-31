// swift-tools-version: 6.2
// The Mac-only layer of the native app: the local bossd backend, its socket
// transport, and the SwiftUI screens. The Xcode project (project.yml) wraps
// these libraries in the Bossanova.app target.
import PackageDescription

let package = Package(
  name: "BossanovaMac",
  platforms: [.macOS(.v26)],
  products: [
    .library(name: "BossDaemon", targets: ["BossDaemon"]),
    .library(name: "BossUI", targets: ["BossUI"]),
    .library(name: "BossUpdate", targets: ["BossUpdate"]),
    .executable(name: "bossanova-snapshots", targets: ["BossSnapshots"]),
    .executable(name: "bossanova-window-watch", targets: ["BossWindowWatch"]),
  ],
  dependencies: [
    .package(path: "../../lib/bossanova-kit"),
    .package(url: "https://github.com/connectrpc/connect-swift.git", exact: "1.2.3"),
    .package(url: "https://github.com/pointfreeco/swift-sharing.git", exact: "2.10.1"),
    .package(url: "https://github.com/pointfreeco/swift-dependencies.git", exact: "1.17.2"),
    // The fallback terminal surface (BOS-2837); libghostty replaces it if its spike wins.
    // 1.11.2 is the last release before SwiftTerm's Metal renderer, which needs Xcode's separate
    // Metal toolchain to build.
    .package(url: "https://github.com/migueldeicaza/SwiftTerm.git", exact: "1.11.2"),
  ],
  targets: [
    .target(name: "BossUpdate"),
    .target(
      name: "BossDaemon",
      dependencies: [
        "BossUpdate",
        .product(name: "BossClient", package: "bossanova-kit"),
        .product(name: "BossCore", package: "bossanova-kit"),
        .product(name: "BossCrypto", package: "bossanova-kit"),
        .product(name: "BossProto", package: "bossanova-kit"),
        .product(name: "Connect", package: "connect-swift"),
      ]
    ),
    .target(
      name: "BossUI",
      dependencies: [
        "BossUpdate",
        .product(name: "BossApp", package: "bossanova-kit"),
        .product(name: "BossClient", package: "bossanova-kit"),
        .product(name: "BossCore", package: "bossanova-kit"),
        .product(name: "BossCrash", package: "bossanova-kit"),
        .product(name: "BossCrypto", package: "bossanova-kit"),
        .product(name: "BossNotice", package: "bossanova-kit"),
        .product(name: "Sharing", package: "swift-sharing"),
        .product(name: "Dependencies", package: "swift-dependencies"),
        .product(name: "SwiftTerm", package: "SwiftTerm"),
      ]
    ),
    .executableTarget(
      name: "BossSnapshots",
      dependencies: [
        "BossUI",
        "BossUpdate",
        .product(name: "BossApp", package: "bossanova-kit"),
        .product(name: "BossClient", package: "bossanova-kit"),
        .product(name: "Dependencies", package: "swift-dependencies"),
      ]
    ),
    .executableTarget(name: "BossWindowWatch"),
    .testTarget(name: "BossUpdateTests", dependencies: ["BossUpdate"]),
    .testTarget(
      name: "BossUITests",
      dependencies: [
        "BossUI",
        "BossUpdate",
        .product(name: "BossApp", package: "bossanova-kit"),
        .product(name: "BossClient", package: "bossanova-kit"),
        .product(name: "BossCore", package: "bossanova-kit"),
        .product(name: "BossCrypto", package: "bossanova-kit"),
        .product(name: "Dependencies", package: "swift-dependencies"),
      ]
    ),
    .testTarget(
      name: "BossDaemonTests",
      dependencies: [
        "BossDaemon",
        "BossUpdate",
        .product(name: "BossApp", package: "bossanova-kit"),
        .product(name: "BossClient", package: "bossanova-kit"),
        .product(name: "BossCore", package: "bossanova-kit"),
        .product(name: "BossCrypto", package: "bossanova-kit"),
        .product(name: "BossProto", package: "bossanova-kit"),
        .product(name: "Connect", package: "connect-swift"),
        .product(name: "Sharing", package: "swift-sharing"),
        .product(name: "Dependencies", package: "swift-dependencies"),
      ]
    ),
  ]
)
