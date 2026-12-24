import EncoreTokens
import KaraokeCore
import SwiftUI

/// The server's songs, to search and sing.
struct LibraryView: View {
    let client: EncoreClient
    let onLeave: () -> Void

    @State private var query = ""
    @State private var results: EncoreClient.SearchResults?
    @State private var problem: String?
    @State private var needsFFmpeg = false

    var body: some View {
        NavigationStack {
            List {
                if let results {
                    ForEach(results.songs) { song in
                        SongRow(
                            song: song, cover: client.coverURL(of: song),
                            offline: results.offline.contains(song.id))
                    }
                    if results.songs.count == EncoreClient.searchLimit {
                        Text(
                            "These are the first \(EncoreClient.searchLimit) songs. Search to find more."
                        )
                        .foregroundStyle(EncoreTokens.Color.Fg.muted)
                        .listRowBackground(Color.clear)
                    }
                }
            }
            .listStyle(.plain)
            .scrollContentBackground(.hidden)
            .background(EncoreTokens.Color.Surface.base)
            .overlay { if results?.songs.isEmpty != false { notice } }
            .navigationTitle("Songs")
            .navigationDestination(for: Manifest.self) { PlayerView(client: client, song: $0) }
            .toolbar {
                Button("Change server", systemImage: "server.rack", action: onLeave)
            }
            .searchable(text: $query, prompt: "Title, artist or lyrics")
            .autocorrectionDisabled()
            .refreshable { await search() }
            .task(id: query) {
                // Wait for a pause in the typing.
                if results != nil { try? await Task.sleep(for: .milliseconds(250)) }
                if !Task.isCancelled { await search() }
            }
        }
    }

    @ViewBuilder private var notice: some View {
        if let problem {
            ContentUnavailableView {
                Label("Can’t load your songs", systemImage: "wifi.exclamationmark")
            } description: {
                Text(problem)
            } actions: {
                Button("Try again") { Task { await search() } }.buttonStyle(GoldButtonStyle())
            }
        } else if results == nil {
            ProgressView("Loading your songs…")
        } else if !query.isEmpty {
            ContentUnavailableView.search(text: query)
        } else {
            ContentUnavailableView(
                "No songs yet", systemImage: "music.mic",
                description: Text(
                    needsFFmpeg
                        ? "Encore needs ffmpeg to read your music. Install it on the computer Encore runs on, and your songs show up by themselves."
                        : "Add the folder your music is in, in Encore on your computer."))
        }
    }

    private func search() async {
        do {
            let found = try await client.search(query)
            if found.songs.isEmpty && query.isEmpty {
                needsFFmpeg = try await !client.info().capabilities.ffmpegFound
            }
            guard !Task.isCancelled else { return }
            (results, problem) = (found, nil)
        } catch {
            // A newer search took over: its answer is the one to show.
            guard !Task.isCancelled else { return }
            (results, problem) = (nil, error.localizedDescription)
        }
    }
}

private struct SongRow: View {
    let song: Manifest
    let cover: URL
    let offline: Bool

    var body: some View {
        NavigationLink(value: song) {
            HStack(spacing: EncoreTokens.Space._3) {
                Cover(url: cover)
                    .frame(width: EncoreTokens.Space.touch, height: EncoreTokens.Space.touch)
                    .clipShape(.rect(cornerRadius: EncoreTokens.Radius.sm))
                VStack(alignment: .leading) {
                    Text(song.title).font(.encore(EncoreTokens.Font.Size.md, bold: true))
                    Text(details)
                        .font(.encore(EncoreTokens.Font.Size.sm))
                        .foregroundStyle(EncoreTokens.Color.Fg.secondary)
                }
                .lineLimit(1)
            }
        }
        .disabled(offline)
        .opacity(offline ? 0.5 : 1)
        .listRowBackground(Color.clear)
        .listRowSeparatorTint(EncoreTokens.Color.Line.subtle)
    }

    private var details: String {
        var parts = [song.artist]
        if offline {
            parts.append("Drive not connected")
        } else {
            if !song.stems.isEmpty { parts.append("Stems") }
            if song.duetMode != .solo { parts.append("Duet") }
        }
        return parts.joined(separator: " · ")
    }
}
