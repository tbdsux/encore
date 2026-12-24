import EncoreTokens
import KaraokeCore
import SwiftUI

/// Asks for the Encore server's address, and checks that one answers there.
struct ConnectView: View {
    let onConnect: (EncoreClient) -> Void

    @State private var address = ""
    @State private var connecting = false
    @State private var problem: String?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: EncoreTokens.Space._5) {
                Text("Where are your songs?")
                    .font(.display(EncoreTokens.Font.Size._3xl))
                    .accessibilityAddTraits(.isHeader)
                Text(
                    "Type the address of the computer Encore runs on, or paste the guest remote’s link from it."
                )
                .foregroundStyle(EncoreTokens.Color.Fg.secondary)
                TextField("192.168.1.20:8080", text: $address)
                    .accessibilityLabel("Server address")
                    .keyboardType(.URL)
                    .textContentType(.URL)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .submitLabel(.go)
                    .onSubmit(connect)
                    .padding(.horizontal, EncoreTokens.Space._4)
                    .frame(minHeight: EncoreTokens.Space.touch)
                    .background(
                        EncoreTokens.Color.Surface.raised,
                        in: .rect(cornerRadius: EncoreTokens.Radius.sm)
                    )
                if let problem {
                    Text(problem).foregroundStyle(EncoreTokens.Color.danger)
                }
                Button(connecting ? "Connecting…" : "Connect", action: connect)
                    .buttonStyle(GoldButtonStyle())
                    .disabled(connecting || address.isEmpty)
            }
            .padding(EncoreTokens.Space._6)
            .frame(maxWidth: 480)
            .frame(maxWidth: .infinity)
        }
        .defaultScrollAnchor(.center)
        .background(EncoreTokens.Color.Surface.base)
    }

    private func connect() {
        guard !connecting else { return }
        guard let client = EncoreClient(address: address) else {
            problem = "That isn’t an address. It looks like 192.168.1.20:8080."
            return
        }
        (connecting, problem) = (true, nil)
        Task {
            defer { connecting = false }
            do {
                _ = try await client.info()
                onConnect(client)
            } catch let error as EncoreError {
                problem = error.localizedDescription
            } catch {
                problem =
                    "No answer from \(client.server.absoluteString). Check that Encore is running, that this device is on the same Wi-Fi, and that Settings > Apps > Encore allows Local Network."
            }
        }
    }
}
