import EncoreTokens
import KaraokeCore
import SwiftUI

@main
struct EncoreApp: App {
    @AppStorage("server") private var server = ""
    @State private var player = Player()

    init() {
        // SwiftUI has no font setting for a navigation bar's title.
        UINavigationBar.appearance().largeTitleTextAttributes = [
            .font: UIFont(
                name: "BricolageGrotesque96ptExtraBold-Regular", size: EncoreTokens.Font.Size._3xl)!
        ]
    }

    var body: some Scene {
        WindowGroup {
            Group {
                if let client = EncoreClient(address: server) {
                    LibraryView(client: client) { server = "" }
                } else {
                    ConnectView { server = $0.server.absoluteString }
                }
            }
            .environment(player)
            .font(.encore(EncoreTokens.Font.Size.md))
            .foregroundStyle(EncoreTokens.Color.Fg.primary)
            .tint(EncoreTokens.Color.Accent.solid)
        }
    }
}
