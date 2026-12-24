import Foundation
import Testing

@testable import KaraokeCore

private let fixture = URL(
    filePath: "../../../../../packages/protocol/fixtures/lyrics.json",
    relativeTo: URL(filePath: #filePath))

private func line(_ id: String, _ start: Double?, _ end: Double?, _ text: String = "la")
    -> Lyrics.Line
{
    Lyrics.Line(id: id, startMs: start, endMs: end, singer: .a, lane: 0, text: text)
}

@Test func readsTheProtocolFixture() throws {
    let lyrics = try JSONDecoder().decode(Lyrics.self, from: Data(contentsOf: fixture))
    let lines = lyrics.timedLines(durationMs: 24_000)
    #expect(lines == lyrics.lines)
    #expect(lines.isDuet)

    // Two singers overlap at 3.6 s; the top lane comes first, then the next line.
    let shown = lines.visible(at: 3600)
    #expect(shown.map(\.line.id) == ["l1", "l2", "l3"])
    #expect(shown.map(\.active) == [true, true, false])

    // "Light the " (10 of 24 characters) is sung at 1.6 s.
    #expect(abs(lines[0].progress(at: 1600) - 10.0 / 24) < 0.001)
    #expect(lines[0].progress(at: 0) == 0)
    #expect(lines[0].progress(at: 9999) == 1)

    // The break from 6.5 s to 14 s counts down over its last three seconds.
    #expect([10_900, 11_100, 12_500, 13_999, 14_000].map(lines.countdownDots) == [0, 3, 2, 1, 0])
}

@Test func lineTimedLyricsSweepEvenly() {
    #expect(line("l", 1000, 3000).progress(at: 1500) == 0.25)
    #expect(line("l", 1000, 1000).progress(at: 1000) == 0)
    #expect(line("l", nil, nil).progress(at: 5000) == 0)
}

@Test func plainLyricsSpreadOverTheSong() {
    let plain = Lyrics(
        timingGranularity: .plain,
        lines: [line("a", nil, nil, "la"), line("b", nil, nil, "la la ")])
    let timed = plain.timedLines(durationMs: 8000)
    #expect(timed.map(\.startMs) == [0, 2000])
    #expect(timed.map(\.endMs) == [2000, 8000])
    #expect(!timed.isDuet)
    #expect(Lyrics(timingGranularity: .plain, lines: []).timedLines(durationMs: 8000).isEmpty)
}
