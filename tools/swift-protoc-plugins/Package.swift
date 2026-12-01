// swift-tools-version: 6.2
// Builds the protoc plugins `make generate-swift` runs. The versions are pinned
// here and must match the runtime libraries lib/bossanova-kit depends on, so the
// generated code and the library that runs it always agree.
import PackageDescription

let package = Package(
  name: "swift-protoc-plugins",
  platforms: [.macOS(.v26)],
  dependencies: [
    .package(url: "https://github.com/apple/swift-protobuf.git", exact: "1.41.0"),
    .package(url: "https://github.com/connectrpc/connect-swift.git", exact: "1.2.3"),
  ],
  targets: []
)
