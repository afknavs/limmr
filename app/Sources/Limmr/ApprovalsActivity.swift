import SwiftUI
import LimmrKit

struct ApprovalsPage: View {
  @Bindable var store: AppStore
  var approvalID: String?
  @State private var error: String?

  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: 16) {
        Button(store.activityBackTitle, systemImage: "chevron.left") { store.leaveActivityRoute() }
          .buttonStyle(PaperButtonStyle())
        Text(approvalID == nil ? "Approvals" : "Approval").font(LimmrTheme.TypeScale.page)
          .accessibilityAddTraits(.isHeader)
        if let approvalID {
          if let approval = store.approvalRecord(approvalID) {
            ApprovalCard(store: store, approval: approval).id(approval.id)
          } else if error == nil {
            ProgressView("Loading approval…")
          }
        } else if store.pending.isEmpty && error == nil {
          Text("No requests are waiting for your approval.").foregroundStyle(LimmrTheme.ink2)
        } else {
          ForEach(store.pending) { item in ApprovalCard(store: store, approval: item) }
        }
        if let error {
          Text(error).foregroundStyle(LimmrTheme.ink2)
          Button("Try again") { Task { await load() } }.buttonStyle(PaperButtonStyle())
        }
      }
      .frame(maxWidth: 800, alignment: .leading).padding(24).frame(maxWidth: .infinity)
    }
    .navigationBarBackButtonHidden(true)
    .task(id: store.sendRevision) { await load() }
  }

  private func load() async {
    error = nil
    async let outbox: Void = store.refreshPendingOutboxIDs()
    if let approvalID {
      do { try await store.fetchApproval(approvalID) }
      catch BackendError.http(404) { error = "This approval couldn’t be found." }
      catch { if !Task.isCancelled { self.error = "This approval couldn’t be loaded." } }
    } else {
      do { try await store.refreshPendingApprovals() }
      catch { if !Task.isCancelled { self.error = "Approvals couldn’t be loaded." } }
    }
    await outbox
  }
}

struct ApprovalCard: View {
  @Bindable var store: AppStore
  let approval: Approval
  @State private var text: String
  @State private var editing = false

  init(store: AppStore, approval: Approval) {
    self.store = store
    self.approval = approval
    _text = State(initialValue: approval.text)
  }

  var recipientName: String {
    approval.firstContactPerson?.name ?? approval.chatName ?? store.chatName(approval.chatJid)
  }

  private var lifecycle: SendLifecycle { approval.sendLifecycle.at(store.approvalNow, expiresAt: approval.expiresAt) }
  private var native: Bool { WANativePresentation.isNative(approval.kind) }

  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      HStack(alignment: .firstTextBaseline) {
        Text(native ? store.agentName(approval.agentId) : "\(store.agentName(approval.agentId)) → \(recipientName)")
          .font(LimmrTheme.TypeScale.section)
        Spacer()
        PaperChip(text: WANativePresentation.label(lifecycle), kind: lifecycle == .pendingApproval ? "need" : "plain")
      }
      if approval.firstContact == true {
        Label("New chat with \(recipientName)", systemImage: "person.crop.circle.badge.plus").font(.callout.weight(.medium))
        Text("This starts a conversation. Reply access follows the AI’s existing permissions.")
          .font(.callout).foregroundStyle(AccessibleSecondary())
      }
      if let attachment = approval.attachment {
        FileApprovalPreview(file: attachment, target: recipientName)
      }
      if native {
        WhatsAppActionSummary(kind: approval.kind, action: approval.action, chatName: recipientName,
                              verifiedMembers: approval.verifiedMembers, results: approval.memberResults)
      } else if editing && lifecycle == .pendingApproval {
        TextEditor(text: $text).font(.body).frame(minHeight: 80)
      } else if !text.isEmpty {
        Text(text).lineSpacing(4).textSelection(.enabled)
      }
      if lifecycle == .pendingApproval {
        HStack(spacing: 8) {
          Spacer(minLength: 0)
          if let id = store.outboxID(for: approval) {
            Button("Cancel") { Task { await store.cancelOutgoing(id) } }.buttonStyle(PaperButtonStyle())
          }
          if !native {
            Button(editing ? "Done editing" : "Edit") { editing.toggle() }.buttonStyle(PaperButtonStyle())
          }
          Button("Deny") { Task { await store.resolve(approval.id, approve: false) } }.buttonStyle(PaperButtonStyle())
          Button("Approve") {
            let editedText = !native && text != approval.text ? text : nil
            Task { await store.resolve(approval.id, approve: true, text: editedText) }
          }.buttonStyle(PaperButtonStyle(primary: true))
            .disabled(native && approval.action == nil)
        }.disabled(store.busy)
      } else {
        Text(WANativePresentation.status(lifecycle, failure: approval.failure, expiry: approval.expiresAt))
          .foregroundStyle(LimmrTheme.ink2)
      }
      ActionFeedback(store: store, action: "approval-\(approval.id)")
      if let id = store.outboxID(for: approval) { ActionFeedback(store: store, action: "outbox-\(id)") }
    }
    .padding(16).n1Card()
    .onChange(of: approval.text) { _, value in if !editing || lifecycle != .pendingApproval { text = value } }
  }
}

struct OutboxPage: View {
  @Environment(\.snapshotOutboxLoaded) private var snapshotLoaded
  @Bindable var store: AppStore

  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: 16) {
        Button(store.activityBackTitle, systemImage: "chevron.left") { store.leaveActivityRoute() }
          .buttonStyle(PaperButtonStyle())
        Text("Outbox").font(LimmrTheme.TypeScale.page).accessibilityAddTraits(.isHeader)
        if let error = store.outboxError {
          Text(error).foregroundStyle(LimmrTheme.ink2)
          Button("Try again") { Task { await store.refreshOutbox() } }.buttonStyle(PaperButtonStyle())
        }
        if let items = store.outboxItems {
          let groups = WANativePresentation.groups(items, now: store.approvalNow)
          if items.isEmpty { Text("No outgoing requests yet.").foregroundStyle(LimmrTheme.ink2) }
          ForEach(WANativePresentation.order, id: \.self) { state in
            if let rows = groups[state] {
              VStack(alignment: .leading, spacing: 8) {
                BlockHeading(title: WANativePresentation.label(state))
                ForEach(rows) { item in
                  if state == .pendingApproval, let id = item.approvalID,
                     let approval = store.approvalRecord(id), approval.isPending(at: store.approvalNow) {
                    ApprovalCard(store: store, approval: approval)
                  } else {
                    OutboxRow(store: store, item: item, lifecycle: state)
                  }
                }
              }
            }
          }
        } else if store.outboxError == nil {
          ProgressView("Loading outbox…")
        }
      }.frame(maxWidth: 800, alignment: .leading).padding(24).frame(maxWidth: .infinity)
    }
    .navigationBarBackButtonHidden(true)
    .task(id: store.sendRevision) { if !snapshotLoaded { await store.refreshOutbox() } }
  }
}

private struct OutboxRow: View {
  @Bindable var store: AppStore
  let item: OutboxItem
  let lifecycle: SendLifecycle
  private var agent: String { item.agentName ?? store.agentName(item.agentId) }
  private var chat: String {
    item.firstContactPerson?.name ?? item.chatName ?? item.chatJid.map(store.chatName) ?? "Chat"
  }

  var body: some View {
    VStack(alignment: .leading, spacing: 8) {
      let native = WANativePresentation.isNative(item.kind)
      if !native {
        Text(item.summary.flatMap { $0.isEmpty ? nil : $0 } ?? WANativePresentation.title(kind: item.kind, action: item.action, chatName: chat))
          .font(LimmrTheme.TypeScale.section)
      }
      if native || item.memberResults != nil {
        WhatsAppActionSummary(kind: item.kind, action: item.action, chatName: chat, results: item.memberResults)
      }
      if lifecycle == .sent, item.firstContact == true, item.ownerAuthorization?.accepted == true {
        let label = item.ownerAuthorization?.label ?? item.ownerAuthorization?.optinId.flatMap { store.authorizationLabels[$0] }
        Text(WANativePresentation.authorizedFirstContact(agent: agent, recipient: chat, label: label))
      } else {
        Text(native ? agent : "\(agent) → \(chat)").foregroundStyle(LimmrTheme.ink2)
      }
      HStack(alignment: .firstTextBaseline, spacing: 8) {
        Text(WANativePresentation.status(lifecycle, failure: item.failure, expiry: item.expiresAt, canceledBy: item.canceledBy))
          .foregroundStyle(LimmrTheme.ink2)
        Spacer(minLength: 0)
        if lifecycle == .pendingApproval || lifecycle == .draft {
          if lifecycle == .pendingApproval, let approval = item.approvalID {
            Button("Review") { store.openApprovals(approval) }.buttonStyle(PaperButtonStyle(primary: true))
          }
          Button("Cancel") { Task { await store.cancelOutgoing(item.id) } }
            .buttonStyle(PaperButtonStyle()).disabled(store.busy)
        }
      }
      ActionFeedback(store: store, action: "outbox-\(item.id)")
    }
    .padding(12).frame(maxWidth: .infinity, alignment: .leading).n1Card()
  }
}

extension EnvironmentValues {
  @Entry var snapshotOutboxLoaded = false
}
