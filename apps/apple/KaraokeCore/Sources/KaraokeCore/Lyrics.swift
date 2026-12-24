/// A song's lyrics: the parts of `packages/protocol/schemas/lyrics.schema.json` the apps draw.
/// The timing rules are the web player's (`apps/web/src/playback.ts`), so both show a line alike.
public struct Lyrics: Decodable, Hashable, Sendable {
    public enum Granularity: String, Decodable, Sendable {
        case syllable, word, line, plain
    }

    public struct Line: Decodable, Hashable, Identifiable, Sendable {
        public enum Singer: String, Decodable, Sendable {
            case a = "A"
            case b = "B"
            case both, backing
        }

        public var id: String
        public var startMs: Double?
        public var endMs: Double?
        public var singer: Singer
        /// 0 is the top lane, 1 the bottom one, for duet lines that overlap.
        public var lane: Int
        public var text: String
        public var tokens: [Token]?
    }

    public struct Token: Decodable, Hashable, Sendable {
        public var text: String
        public var startMs: Double
        public var endMs: Double
    }

    public var timingGranularity: Granularity
    public var lines: [Line]

    /// The lines, all timed. Plain lyrics get spans spread over the song by their length, so they
    /// move along at an even pace.
    public func timedLines(durationMs: Double) -> [Line] {
        guard timingGranularity == .plain, durationMs > 0 else { return lines }
        let total = Double(max(1, lines.reduce(0) { $0 + $1.text.count }))
        var at = 0.0
        return lines.map { line in
            var timed = line
            timed.startMs = at
            at += Double(line.text.count) / total * durationMs
            timed.endMs = at
            return timed
        }
    }
}

extension Lyrics.Line {
    /// Start and end, from the line itself or its first and last word.
    var span: (start: Double, end: Double)? {
        guard let start = startMs ?? tokens?.first?.startMs, let end = endMs ?? tokens?.last?.endMs
        else { return nil }
        return (start, end)
    }

    /// How much of the line is sung at `ms`, 0–1: by the characters of each word as it is sung, or
    /// evenly when only the line is timed.
    public func progress(at ms: Double) -> Double {
        guard let span, ms > span.start else { return 0 }
        guard ms < span.end else { return 1 }
        guard let tokens else { return (ms - span.start) / (span.end - span.start) }
        var sung = 0.0
        var total = 0.0
        for token in tokens {
            let characters = Double(token.text.count)
            let length = token.endMs - token.startMs
            let part = length > 0 ? (ms - token.startMs) / length : (ms >= token.endMs ? 1 : 0)
            sung += characters * min(1, max(0, part))
            total += characters
        }
        return total == 0 ? 0 : sung / total
    }
}

extension [Lyrics.Line] {
    /// Whether the lines name two singers. Solo songs tag every line "A", which tells nobody apart.
    public var isDuet: Bool { contains { $0.singer == .b || $0.singer == .both } }

    /// Lines to show at `ms`: every line being sung, top lane first, then the next one to come.
    public func visible(at ms: Double) -> [(line: Lyrics.Line, active: Bool)] {
        let timed = compactMap { line in line.span.map { (line: line, span: $0) } }
            .sorted { ($0.span.start, $0.line.lane) < ($1.span.start, $1.line.lane) }
        let active = timed.filter { $0.span.start <= ms && ms < $0.span.end }
        let next = timed.first { $0.span.start > ms }
        return active.map { ($0.line, true) } + (next.map { [($0.line, false)] } ?? [])
    }

    /// Countdown dots at `ms`: 3, 2, 1 over the last three seconds of a break longer than 6 s.
    public func countdownDots(at ms: Double) -> Int {
        let spans = compactMap(\.span)
        guard let next = spans.lazy.map(\.start).filter({ $0 > ms }).min() else { return 0 }
        let sungUntil = spans.lazy.filter { $0.start <= ms }.map(\.end).max() ?? 0
        guard ms >= sungUntil, next - sungUntil > 6000, next - ms <= 3000 else { return 0 }
        return Int(((next - ms) / 1000).rounded(.up))
    }
}
