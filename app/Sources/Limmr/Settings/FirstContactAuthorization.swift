import LimmrKit
import SwiftUI

struct FirstContactAuthorization: View {
  @Bindable var store: AppStore
  let agent: Agent
  @State private var response: FirstContactOptinsResponse?
  @State private var audit: [Activity] = []
  @State private var linkAccount: LinkAccount?
  @State private var adding = false
  @State private var saving = false
  @State private var revoking: FirstContactOptin?
  @State private var keyID = ""
  @State private var publicKey = ""
  @State private var label = ""
  @State private var error: String?

  private var name: String { AIIdentity.name(agent, sync: store.connectionSync) }
  private var account: String? { response?.accountJid ?? store.status?.accountJid }
  private var hasAccount: Bool { store.status?.linked == true }
  private var optins: [FirstContactOptin] { (response?.optins ?? []).filter { $0.agentId == agent.id } }
  private var canSend: Bool {
    agent.enabled && (store.permissionsAgentID == agent.id ? store.permissions.requestSend : agent.permissions?.requestSend == true)
  }
  private var enabled: Bool {
    hasAccount && canSend && account != nil && optins.contains { $0.revokedAt == nil && $0.accountJid == account }
  }
  private var canAdd: Bool { hasAccount && canSend && response != nil && !saving }
  private var linkedAccountName: String {
    let display = linkAccount?.name ?? store.status?.accountName ?? ""
    return display.isEmpty ? "Linked WhatsApp account" : display
  }
  private var history: [Activity] {
    var seen = Set<Int64>()
    return (audit + store.allRecentActivity).filter { row in
      row.agentId == agent.id &&
        ["owner_authorization_accepted", "owner_authorization_rejected"].contains(row.kind) &&
        seen.insert(row.id).inserted
    }.sorted(by: Activity.newestFirst)
  }

  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      Text("Let \(name) start new chats when you approve them in \(name)")
        .font(LimmrTheme.TypeScale.card).accessibilityAddTraits(.isHeader)
      HStack(spacing: 8) {
        if response != nil {
          let unconfirmed = hasAccount && canSend && account == nil && optins.contains { $0.revokedAt == nil }
          PaperChip(text: unconfirmed ? "Account unconfirmed" : enabled ? "On" : "Off")
        }
        if hasAccount {
          Text("WhatsApp account · \(linkedAccountName)").foregroundStyle(LimmrTheme.ink2)
          if let masked = linkAccount?.phoneMasked, !masked.isEmpty {
            Text(masked).foregroundStyle(LimmrTheme.ink2)
          } else if let account, let number = account.split(separator: "@").first, account != linkedAccountName {
            Text("••• " + number.suffix(4))
              .foregroundStyle(LimmrTheme.ink2)
          }
        } else {
          Text("Link WhatsApp to enable this.").foregroundStyle(LimmrTheme.ink2)
        }
      }
      VStack(alignment: .leading, spacing: 4) {
        Text("Limmr keeps only the public key.")
        Text("Keep the private key in \(name)’s own approval prompt, outside the chat.")
      }.foregroundStyle(LimmrTheme.ink2)
      if hasAccount && !canSend {
        Text("Enable sending for \(name) before adding a key.").foregroundStyle(LimmrTheme.ink2)
      }
      if adding {
        entry
      } else {
        Button(enabled ? "Add another key" : "Turn on…") { adding = true }
          .buttonStyle(PaperButtonStyle()).disabled(!canAdd)
      }
      ForEach(optins) { optin in keyRow(optin) }
      if !history.isEmpty {
        Text("Authorization history").font(LimmrTheme.TypeScale.section).padding(.top, 4)
        ForEach(history.prefix(12)) { row in
          VStack(alignment: .leading, spacing: 4) {
            Text(auditLine(row))
            Text(store.relativeTime(row.at)).font(LimmrTheme.TypeScale.meta).foregroundStyle(LimmrTheme.ink2)
          }
        }
      }
      if let error {
        Text(error).foregroundStyle(LimmrTheme.needsYou)
        if response == nil {
          Button("Try again") { Task { await load() } }.buttonStyle(PaperButtonStyle())
        }
      }
    }.font(LimmrTheme.TypeScale.body).frame(maxWidth: .infinity, alignment: .leading).padding(16).n1Card()
      .task(id: "\(store.backendGeneration):\(agent.id):\(store.status?.linked == true):\(store.status?.accountName ?? "")") { await load() }
      .confirmationDialog("Revoke \(revoking?.displayLabel ?? "this key")?", isPresented: Binding(
        get: { revoking != nil }, set: { if !$0 { revoking = nil } })
      ) {
        if let optin = revoking {
          Button("Revoke", role: .destructive) { Task { await revoke(optin) } }
        }
      } message: { Text("\(name) will stop being able to use this key to start new chats.") }
  }

  private var entry: some View {
    VStack(alignment: .leading, spacing: 8) {
      TextField("Key ID", text: $keyID)
      TextField("Public key (base64)", text: $publicKey)
      TextField("Label", text: $label)
      HStack(spacing: 8) {
        Button("Save key") { Task { await save() } }.buttonStyle(PaperButtonStyle(primary: true))
          .disabled(!canAdd || keyID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
                    publicKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
        Button("Cancel") { clearEntry() }.buttonStyle(PaperButtonStyle()).disabled(saving)
      }
    }.textFieldStyle(.roundedBorder)
  }

  private func keyRow(_ optin: FirstContactOptin) -> some View {
    HStack(spacing: 8) {
      VStack(alignment: .leading, spacing: 4) {
        Text(optin.displayLabel).font(LimmrTheme.TypeScale.section)
        Text(keyState(optin)).font(LimmrTheme.TypeScale.meta).foregroundStyle(LimmrTheme.ink2)
      }
      Spacer()
      if optin.revokedAt == nil {
        Button("Revoke") { revoking = optin }.buttonStyle(PaperButtonStyle()).disabled(saving)
          .accessibilityLabel("Revoke \(optin.displayLabel)")
      }
    }.padding(.vertical, 8)
  }

  private func keyState(_ optin: FirstContactOptin) -> String {
    if optin.revokedAt != nil { return "Revoked" }
    guard hasAccount && canSend else { return "Inactive" }
    guard let account else { return "Registered · account unconfirmed" }
    return optin.accountJid == account ? "Active" : "Inactive · different WhatsApp account"
  }

  private func auditLine(_ row: Activity) -> String {
    let detail = row.ownerAuthorization
    let key = detail?.label ?? (detail?.optinId ?? row.optinId).flatMap { store.authorizationLabels[$0] }
    let label = key.map { " · \($0)" } ?? ""
    if row.kind == "owner_authorization_accepted" { return "Accepted" + label }
    let reason = detail?.reason ?? row.reason
    return "Rejected" + label + " · " + (reason == nil ? row.note ?? WANativePresentation.authorizationReason(nil)
                                                      : WANativePresentation.authorizationReason(reason))
  }

  private func clearEntry() {
    adding = false
    keyID = ""
    publicKey = ""
    label = ""
    error = nil
  }

  private func load() async {
    let generation = store.backendGeneration
    let source = store.backend
    async let link = try? source.get("/v1/link", as: LinkEvent.self)
    async let accepted = try? source.get(historyPath(kind: "owner_authorization_accepted"), as: ActivityPage.self)
    async let rejected = try? source.get(historyPath(kind: "owner_authorization_rejected"), as: ActivityPage.self)
    do {
      let current = try await source.firstContactOptins()
      guard generation == store.backendGeneration, !Task.isCancelled else { return }
      response = current
      store.rememberAuthorizationLabels(current.optins)
      error = nil
    } catch {
      guard generation == store.backendGeneration, !Task.isCancelled else { return }
      self.error = "First-contact keys couldn’t be loaded."
    }
    let (approved, denied, currentLink) = await (accepted, rejected, link)
    if generation == store.backendGeneration, !Task.isCancelled {
      audit = (approved?.items ?? []) + (denied?.items ?? [])
      linkAccount = currentLink?.account
    }
  }

  private func historyPath(kind: String) -> String {
    var url = URLComponents()
    url.path = "/v1/activity"
    url.queryItems = [.init(name: "agent", value: agent.id), .init(name: "kind", value: kind), .init(name: "limit", value: "12")]
    return url.string ?? "/v1/activity"
  }

  private func save() async {
    guard canAdd else { return }
    let value = publicKey.trimmingCharacters(in: .whitespacesAndNewlines)
    guard Data(base64Encoded: value)?.count == 32 else {
      error = "Paste a base64 Ed25519 public key that contains 32 bytes."
      return
    }
    let name = label.trimmingCharacters(in: .whitespacesAndNewlines)
    let input = NewFirstContactOptin(agentId: agent.id, keyId: keyID.trimmingCharacters(in: .whitespacesAndNewlines),
                                      publicKey: value, label: name.isEmpty ? nil : name)
    saving = true
    defer { saving = false }
    do {
      try await store.backend.createFirstContactOptin(input)
      clearEntry()
      await load()
    } catch BackendError.http(409) {
      error = "The key could not be added. Check the linked account and key ID."
    } catch {
      self.error = "The key couldn’t be saved."
    }
  }

  private func revoke(_ optin: FirstContactOptin) async {
    guard !saving else { return }
    saving = true
    defer { saving = false }
    do {
      try await store.backend.revokeFirstContactOptin(id: optin.id)
      if let index = response?.optins.firstIndex(where: { $0.id == optin.id }) {
        response?.optins[index].revokedAt = ISO8601DateFormatter().string(from: Date())
      }
      await load()
    } catch {
      self.error = "The key couldn’t be revoked."
    }
  }
}
