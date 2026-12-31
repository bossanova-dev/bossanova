// swift-tools-version: 6.2
// The iPhone app's screens. The models, sign-in, device enrolment and the web's tokens and icons
// come from bossanova-kit, which the Mac app shares; this package draws them for a phone. The
// Xcode project (project.yml) wraps it in Bossanova.app.
import PackageDescription

let package = Package(
  name: "BossanovaPhone",
  platforms: [.iOS(.v26)],
  products: [.library(name: "BossMobile", targets: ["BossMobile"])],
  dependencies: [
    .package(path: "../../lib/bossanova-kit"),
    .package(url: "https://github.com/pointfreeco/swift-sharing.git", exact: "2.10.1"),
    .package(url: "https://github.com/pointfreeco/swift-dependencies.git", exact: "1.17.2"),
    // The version the Mac app pins, for the same reason (services/macos/Package.swift).
    .package(url: "https://github.com/migueldeicaza/SwiftTerm.git", exact: "1.11.2"),
  ],
  targets: [
    .target(
      name: "BossMobile",
      dependencies: [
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
    .testTarget(
      name: "BossMobileTests",
      dependencies: [
        "BossMobile",
        .product(name: "BossApp", package: "bossanova-kit"),
        .product(name: "BossClient", package: "bossanova-kit"),
        .product(name: "BossCore", package: "bossanova-kit"),
        .product(name: "Dependencies", package: "swift-dependencies"),
      ]
    ),
  ]
)
