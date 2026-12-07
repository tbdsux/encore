import Foundation
import Testing

@testable import KaraokeCore

/// Read in place from `packages/protocol`, so the fixture has a single source.
private let fixtureURL = URL(
    filePath: "../../../../../packages/protocol/fixtures/manifest.json",
    relativeTo: URL(filePath: #filePath)
)

@Test func decodesProtocolFixture() throws {
    let manifest = try JSONDecoder().decode(Manifest.self, from: Data(contentsOf: fixtureURL))

    #expect(manifest.schemaVersion == 1)
    #expect(manifest.id == "01JF8Z5Q4N2V7XK3M9T6R8W0YC")
    #expect(manifest.title == "Paper Lanterns")
    #expect(manifest.duetMode == .duet)
    #expect(manifest.singers.map(\.id) == [.a, .b])
    #expect(manifest.capabilities.hasWordSync)
    #expect(manifest.assets.cover?.path == "art/cover.jpg")
    #expect(manifest.assets.video == nil)
    #expect(manifest.source?.type == .localFolder)
    #expect(manifest.quizHints?.alternateTitles == ["Lanterns"])
}

@Test func roundTripsThroughJSON() throws {
    let manifest = try JSONDecoder().decode(Manifest.self, from: Data(contentsOf: fixtureURL))
    let encoded = try JSONEncoder().encode(manifest)

    #expect(try JSONDecoder().decode(Manifest.self, from: encoded) == manifest)
}
