// swift-tools-version: 6.2
// Builds the pinned XcodeGen that generates services/macos's Xcode project from
// project.yml. `make macos-project` runs it; the generated project is not committed.
import PackageDescription

let package = Package(
  name: "xcodegen-tool",
  platforms: [.macOS(.v26)],
  dependencies: [
    .package(url: "https://github.com/yonaskolb/XcodeGen.git", exact: "2.49.0"),
  ],
  targets: [
    // SwiftPM only fetches a dependency some target uses; this target pins XcodeGen's resolution
    // so `--product xcodegen` can build the CLI.
    .target(name: "Pin", dependencies: [.product(name: "XcodeGenKit", package: "XcodeGen")]),
  ]
)
