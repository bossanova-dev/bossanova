// swift-tools-version: 6.2
// BossanovaKit: everything the native apps share, so the macOS and iOS apps are two shells over
// one package. Only BossApp, the model and design both apps draw with, touches AppKit or UIKit, and
// only behind Platform.swift and the colour and icon types.
import PackageDescription

// Linux CI (Ubicloud) builds only the portable targets: connect-swift needs Apple's os.log, so
// BossProto and BossClient build on Apple platforms alone. CryptoKit is Apple's too, and
// swift-crypto stands in for it there.
#if os(Linux)
let crypto: [Target.Dependency] = [.product(name: "Crypto", package: "swift-crypto")]
let portableDependencies: [Package.Dependency] = [
  .package(url: "https://github.com/apple/swift-crypto.git", exact: "5.1.2")
]
#else
let crypto: [Target.Dependency] = []
let portableDependencies: [Package.Dependency] = []
#endif

let portableProducts: [Product] = [
  .library(name: "BossCore", targets: ["BossCore"]),
  .library(name: "BossCrypto", targets: ["BossCrypto"]),
  .library(name: "BossNotice", targets: ["BossNotice"]),
]

let portableTargets: [Target] = [
  .target(name: "BossCore", dependencies: crypto),
  .target(name: "BossCrypto", dependencies: crypto, resources: [.copy("Resources/bossanova.binpb")]),
  // What the iPhone app's notification extension opens a question with, kept small for its memory.
  .target(name: "BossNotice", dependencies: ["BossCore", "BossCrypto"]),
  .testTarget(name: "BossCoreTests", dependencies: ["BossCore"] + crypto, resources: [.copy("Fixtures")]),
  .testTarget(name: "BossCryptoTests", dependencies: ["BossCrypto"] + crypto),
  .testTarget(name: "BossNoticeTests", dependencies: ["BossCore", "BossCrypto", "BossNotice"] + crypto),
]

#if os(Linux)
let package = Package(
  name: "BossanovaKit",
  products: portableProducts,
  dependencies: portableDependencies,
  targets: portableTargets
)
#else
let package = Package(
  name: "BossanovaKit",
  platforms: [.macOS(.v26), .iOS(.v26), .watchOS(.v26)],
  products: portableProducts + [
    .library(name: "BossProto", targets: ["BossProto"]),
    .library(name: "BossClient", targets: ["BossClient"]),
    .library(name: "BossApp", targets: ["BossApp"]),
    .library(name: "BossCrash", targets: ["BossCrash"]),
  ],
  dependencies: portableDependencies + [
    // Keep these two in step with tools/swift-protoc-plugins, which generates BossProto.
    .package(url: "https://github.com/apple/swift-protobuf.git", exact: "1.41.0"),
    .package(url: "https://github.com/connectrpc/connect-swift.git", exact: "1.2.3"),
    .package(url: "https://github.com/pointfreeco/swift-sharing.git", exact: "2.10.1"),
    .package(url: "https://github.com/pointfreeco/swift-dependencies.git", exact: "1.17.2"),
    // Crash reports. Their SDK is a signed binary, which SwiftPM checks against the version's checksum.
    // The static product won't do: Xcode copies its framework into the app without the binary, and
    // such an app does not install.
    .package(url: "https://github.com/getsentry/sentry-cocoa.git", exact: "9.37.0"),
  ],
  targets: portableTargets + [
    .target(
      name: "BossProto",
      dependencies: [
        .product(name: "SwiftProtobuf", package: "swift-protobuf"),
        .product(name: "Connect", package: "connect-swift"),
      ],
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
    .target(
      name: "BossClient",
      dependencies: [
        "BossCore", "BossCrypto", "BossProto",
        .product(name: "Sharing", package: "swift-sharing"),
        .product(name: "Dependencies", package: "swift-dependencies"),
        .product(name: "DependenciesMacros", package: "swift-dependencies"),
      ],
      // The web's design world, recorded by scripts/dev/macos-design-world.mjs.
      resources: [.copy("Resources/design-world.json")]
    ),
    .target(
      name: "BossApp",
      dependencies: [
        "BossClient", "BossCore", "BossCrypto",
        .product(name: "Sharing", package: "swift-sharing"),
        .product(name: "Dependencies", package: "swift-dependencies"),
      ]
    ),
    .target(name: "BossCrash", dependencies: [.product(name: "Sentry-Dynamic", package: "sentry-cocoa")]),
    .testTarget(name: "BossCrashTests", dependencies: ["BossCrash", .product(name: "Sentry-Dynamic", package: "sentry-cocoa")]),
    .testTarget(
      name: "BossClientTests",
      dependencies: [
        "BossApp", "BossClient", "BossCore", "BossCrypto", "BossProto",
        .product(name: "Connect", package: "connect-swift"),
        .product(name: "DependenciesTestSupport", package: "swift-dependencies"),
      ]
    ),
  ]
)
#endif
