// swift-tools-version: 6.4

import PackageDescription

let package = Package(
    name: "KaraokeCore",
    // macOS only so `swift test` runs on a Mac; the apps target iOS/iPadOS and tvOS.
    platforms: [.iOS(.v26), .tvOS(.v26), .macOS(.v26)],
    products: [
        .library(name: "KaraokeCore", targets: ["KaraokeCore"]),
        .library(name: "EncoreTokens", targets: ["EncoreTokens"]),
    ],
    targets: [
        .target(name: "KaraokeCore"),
        // Its only source is a symlink to packages/tokens/src/EncoreTokens.gen.swift (see README).
        .target(name: "EncoreTokens"),
        .testTarget(name: "KaraokeCoreTests", dependencies: ["KaraokeCore"]),
    ]
)
