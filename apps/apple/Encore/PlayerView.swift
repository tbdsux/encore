import EncoreTokens
import KaraokeCore
import SwiftUI

/// Sings one song: its lyrics over its cover, and the controls. Leaving the screen stops it.
struct PlayerView: View {
    let client: EncoreClient
    let song: Manifest

    @Environment(Player.self) private var player
    @State private var lines: [Lyrics.Line] = []
    /// Why there are no lyrics.
    @State private var lyricsNotice: String?
    @State private var problem: String?
    @State private var attempt = 0
    @State private var mixing = false

    var body: some View {
        VStack(spacing: EncoreTokens.Space._4) {
            stage.frame(maxWidth: .infinity, maxHeight: .infinity)
            SeekBar(player: player)
            controls
        }
        .padding(EncoreTokens.Space._5)
        .background { backdrop }
        .navigationTitle(song.title)
        .navigationSubtitle(song.artist)
        .navigationBarTitleDisplayMode(.inline)
        .task(id: attempt) { await start() }
        .onChange(of: player.playing) { _, playing in
            // Nobody touches the screen while singing.
            UIApplication.shared.isIdleTimerDisabled = playing
        }
        .onDisappear {
            player.unload()
            UIApplication.shared.isIdleTimerDisabled = false
        }
        .sheet(isPresented: $mixing) { MixSheet(player: player) }
    }

    @ViewBuilder private var stage: some View {
        if let problem = problem ?? player.problem {
            ContentUnavailableView {
                Label("Can’t play this song", systemImage: "speaker.slash")
            } description: {
                Text(problem)
            } actions: {
                Button("Try again") { attempt += 1 }.buttonStyle(GoldButtonStyle())
            }
        } else if player.durationMs == 0 {
            ProgressView("Loading the song…")
        } else if let lyricsNotice {
            VStack(spacing: EncoreTokens.Space._5) {
                Cover(url: client.coverURL(of: song))
                    .frame(maxWidth: 280, maxHeight: 280)
                    .aspectRatio(1, contentMode: .fit)
                    .clipShape(.rect(cornerRadius: EncoreTokens.Radius.lg))
                Text(lyricsNotice).foregroundStyle(EncoreTokens.Color.Fg.secondary)
            }
        } else {
            // The mixer covers the lower half.
            LyricsView(lines: lines, player: player, offsetMs: Double(song.lyricOffsetMs))
                .frame(maxHeight: .infinity, alignment: mixing ? .top : .center)
        }
    }

    private var controls: some View {
        HStack(spacing: EncoreTokens.Space._6) {
            Button {
                player.seek(to: 0)
            } label: {
                icon("Restart", "backward.end.fill")
            }
            Button {
                if player.playing { player.pause() } else { player.play() }
            } label: {
                player.playing ? icon("Pause", "pause.fill") : icon("Play", "play.fill")
            }
            .buttonStyle(GoldButtonStyle())
            Button {
                mixing = true
            } label: {
                icon("Key, tempo and vocals", "slider.horizontal.3")
            }
        }
        .foregroundStyle(EncoreTokens.Color.Fg.primary)
        .disabled(player.durationMs == 0)
    }

    private func icon(_ label: String, _ name: String) -> some View {
        Image(systemName: name)
            .font(.system(size: EncoreTokens.Font.Size.xl))
            .frame(width: EncoreTokens.Space.touch, height: EncoreTokens.Space.touch)
            .contentShape(.rect)
            .accessibilityLabel(label)
    }

    private var backdrop: some View {
        EncoreTokens.Color.Surface.base
            .overlay { Cover(url: client.coverURL(of: song)).blur(radius: 60) }
            .overlay { EncoreTokens.Color.scrim }
            .clipped()
            .ignoresSafeArea()
    }

    private func start() async {
        problem = nil
        async let lyrics = client.lyrics(of: song)
        do {
            try await player.load(song, from: client)
        } catch {
            if !Task.isCancelled { problem = error.localizedDescription }
            return
        }
        // The server may look for lyrics online: don't hold the song up for them.
        player.play()
        do {
            lines = try await lyrics.timedLines(durationMs: player.durationMs)
            lyricsNotice = nil
        } catch {
            lyricsNotice = error.localizedDescription
        }
    }
}

/// The song's timeline: the song moves once the thumb comes to rest.
private struct SeekBar: View {
    let player: Player

    @State private var dragged: Double?

    var body: some View {
        TimelineView(.periodic(from: .now, by: 0.25)) { _ in
            let ms = dragged ?? player.positionMs
            HStack(spacing: EncoreTokens.Space._3) {
                Text(time(ms))
                Slider(
                    value: Binding(get: { ms }, set: { dragged = $0 }),
                    in: 0...max(1, player.durationMs)
                )
                Text(time(player.durationMs))
            }
            // The slider alone would step by a tenth of the song and speak a fraction.
            .accessibilityElement()
            .accessibilityLabel("Song position")
            .accessibilityValue("\(time(ms)) of \(time(player.durationMs))")
            .accessibilityAdjustableAction { direction in
                player.seek(to: player.positionMs + (direction == .increment ? 10_000 : -10_000))
            }
        }
        .font(.encore(EncoreTokens.Font.Size.xs))
        .monospacedDigit()
        .foregroundStyle(EncoreTokens.Color.Fg.secondary)
        .disabled(player.durationMs == 0)
        .task(id: dragged) {
            // Not `onEditingChanged`: on iOS 27 the thumb glides on when let go, and its end goes unreported.
            guard let dragged, (try? await Task.sleep(for: .milliseconds(150))) != nil else {
                return
            }
            player.seek(to: dragged)
            self.dragged = nil
        }
    }

    private func time(_ ms: Double) -> String {
        Duration.milliseconds(ms).formatted(.time(pattern: .minuteSecond))
    }
}

/// Key, tempo and stem levels, over the lyrics so the singer hears and sees each change.
private struct MixSheet: View {
    @Bindable var player: Player

    var body: some View {
        Form {
            Stepper(value: $player.key, in: -12...12) {
                LabeledContent(
                    "Key", value: player.key,
                    format: .number.sign(strategy: .always(includingZero: false)))
            }
            level("Tempo", $player.tempo, in: 0.75...1.25)
            if player.stems.isEmpty {
                Text("This song isn’t split into stems, so its vocals can’t be turned down.")
                    .foregroundStyle(EncoreTokens.Color.Fg.secondary)
            }
            ForEach(player.stems.reversed(), id: \.self) { stem in
                level(
                    stem.label,
                    Binding(get: { player.levels[stem] ?? 1 }, set: { player.levels[stem] = $0 }),
                    in: 0...1)
            }
        }
        .font(.encore(EncoreTokens.Font.Size.md))
        .presentationDetents([.medium])
        .presentationBackgroundInteraction(.enabled)
    }

    private func level(_ label: String, _ value: Binding<Double>, in range: ClosedRange<Double>)
        -> some View
    {
        VStack(alignment: .leading) {
            LabeledContent(
                label, value: value.wrappedValue, format: .percent.precision(.fractionLength(0))
            )
            .accessibilityHidden(true)
            Slider(value: value, in: range, step: 0.05) { Text(label) }
                .accessibilityValue(
                    value.wrappedValue.formatted(.percent.precision(.fractionLength(0))))
        }
    }
}

extension Player.Stem {
    fileprivate var label: String {
        switch self {
        case .lead: "Lead vocal"
        case .backing: "Backing vocals"
        case .instrumental: "Instrumental"
        }
    }
}
