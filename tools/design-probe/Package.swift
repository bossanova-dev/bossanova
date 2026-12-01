// swift-tools-version: 6.2
import PackageDescription

let package = Package(
  name: "design-probe",
  platforms: [.macOS(.v26)],
  products: [
    .executable(name: "design-probe", targets: ["DesignProbe"]),
    .library(name: "DesignProbeKit", targets: ["DesignProbeKit"]),
  ],
  targets: [
    .target(name: "DesignProbeKit"),
    .executableTarget(name: "DesignProbe", dependencies: ["DesignProbeKit"]),
    .testTarget(name: "DesignProbeKitTests", dependencies: ["DesignProbeKit"]),
  ]
)
