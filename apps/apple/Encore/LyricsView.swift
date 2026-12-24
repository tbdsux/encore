import EncoreTokens
import KaraokeCore
import SwiftUI

private typealias Classic = EncoreTokens.Lyric.Classic

/// The lines being sung and the next one, in the Classic style of `packages/ui/DESIGN.md`.
struct LyricsView: View {
    let lines: [Lyrics.Line]
    let player: Player
    let offsetMs: Double

    var body: some View {
        let duet = lines.isDuet
        TimelineView(.animation) { _ in
            let ms = player.positionMs - offsetMs
            VStack(spacing: EncoreTokens.Space._6) {
                Countdown(dots: lines.countdownDots(at: ms))
                ForEach(lines.visible(at: ms), id: \.line.id) { line, active in
                    LyricLine(
                        line: line, progress: line.progress(at: ms), active: active, duet: duet)
                }
            }
            .frame(maxWidth: .infinity)
        }
    }
}

private struct LyricLine: View {
    let line: Lyrics.Line
    let progress: Double
    let active: Bool
    /// Solo songs tag every line "A": a badge there would tell nobody apart.
    let duet: Bool

    var body: some View {
        let backing = line.singer == .backing
        VStack(spacing: EncoreTokens.Space._1) {
            if duet, let badge = line.singer.badge {
                Text(badge.text)
                    .font(.encore(EncoreTokens.Font.Size.sm, bold: true))
                    .foregroundStyle(EncoreTokens.Color.Fg.onAccent)
                    .padding(.horizontal, EncoreTokens.Space._2)
                    .background(
                        active ? sung : EncoreTokens.Color.Fg.muted,
                        in: .rect(cornerRadius: EncoreTokens.Radius.xs))
            }
            Text(line.text)
                .font(.display(EncoreTokens.Font.Size._3xl * (backing ? 0.75 : 1)))
                .italic(backing)
                .foregroundStyle(Classic.unsung)
                .textRenderer(Sweep(progress: progress, sung: sung))
                .multilineTextAlignment(.center)
                .minimumScaleFactor(0.5)
                .shadow(color: Classic.outline, radius: Classic.outlineWidth)
        }
        .opacity(active ? 1 : Classic.inactiveOpacity)
        .accessibilityElement()
        .accessibilityLabel(
            [duet ? line.singer.badge?.spoken : nil, line.text].compactMap(\.self)
                .joined(separator: ": "))
    }

    private var sung: Color {
        switch line.singer {
        case .backing: EncoreTokens.Color.Duet.backing
        case .a where duet: EncoreTokens.Color.Duet.a
        case .b: EncoreTokens.Color.Duet.b
        case .both: EncoreTokens.Color.Duet.both
        case .a: Classic.sung
        }
    }
}

extension Lyrics.Line.Singer {
    fileprivate var badge: (text: String, spoken: String)? {
        switch self {
        case .a: ("A", "Singer A")
        case .b: ("B", "Singer B")
        case .both: ("A+B", "Both singers")
        case .backing: nil
        }
    }
}

/// Fills white text with the singer's colour from the left as it is sung, row by row where it wraps.
private struct Sweep: TextRenderer {
    let progress: Double
    let sung: Color

    func draw(layout: Text.Layout, in context: inout GraphicsContext) {
        let rows = layout.map { (row: $0, bounds: $0.typographicBounds.rect) }
        var left = rows.reduce(0) { $0 + $1.bounds.width } * progress
        for (row, bounds) in rows {
            context.draw(row)
            guard left > 0 else { continue }
            var filled = context
            // Taller than the row, for letters that reach out of it.
            filled.clip(
                to: Path(
                    CGRect(
                        x: bounds.minX, y: bounds.minY - bounds.height / 2,
                        width: min(left, bounds.width), height: bounds.height * 2)))
            filled.addFilter(.colorMultiply(sung))
            filled.draw(row)
            left -= bounds.width
        }
    }
}

/// Dots that go out one a second before the singing comes back after a long break.
private struct Countdown: View {
    let dots: Int

    var body: some View {
        if dots > 0 {
            HStack(spacing: EncoreTokens.Space._3) {
                ForEach([3, 2, 1], id: \.self) { dot in
                    Circle()
                        .fill(EncoreTokens.Color.Accent.solid)
                        .frame(width: EncoreTokens.Space._4, height: EncoreTokens.Space._4)
                        .opacity(dot > dots ? 0.15 : 1)
                }
            }
            .accessibilityHidden(true)
        }
    }
}
