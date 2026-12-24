import EncoreTokens
import KaraokeCore
import SwiftUI

extension Font {
    /// Figtree, for text; it grows with the reader's text size.
    static func encore(_ size: CGFloat, bold: Bool = false) -> Font {
        .custom(bold ? "Figtree-Bold" : "Figtree-Regular", size: size)
    }

    /// Bricolage Grotesque, for headings, song titles and lyrics.
    static func display(_ size: CGFloat) -> Font {
        .custom("BricolageGrotesque96ptExtraBold-Regular", size: size, relativeTo: .title)
    }
}

/// The one gold button of a screen.
struct GoldButtonStyle: ButtonStyle {
    @Environment(\.isEnabled) private var isEnabled

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.encore(EncoreTokens.Font.Size.md, bold: true))
            .foregroundStyle(EncoreTokens.Color.Fg.onAccent)
            .padding(.horizontal, EncoreTokens.Space._6)
            .frame(minHeight: EncoreTokens.Space.touch)
            .background(
                configuration.isPressed
                    ? EncoreTokens.Color.Accent.hover : EncoreTokens.Color.Accent.solid,
                in: .capsule
            )
            .opacity(isEnabled ? 1 : 0.5)
    }
}

/// A song's cover, or the plum glow for a song without one.
struct Cover: View {
    let url: URL

    var body: some View {
        AsyncImage(url: url) { image in
            image.resizable().scaledToFill()
        } placeholder: {
            LinearGradient(
                colors: [EncoreTokens.Color.glow, EncoreTokens.Color.Surface.raised],
                startPoint: .topLeading, endPoint: .bottomTrailing)
        }
        .accessibilityHidden(true)
    }
}
