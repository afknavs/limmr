import SwiftUI
import LimmrKit

struct MenuBarView: View {
  @Bindable var store: AppStore
  var open: () -> Void = {}
  var stateOverride: EngineSurfaceState? = nil
  private var state: EngineSurfaceState { stateOverride ?? store.engineSurfaceState }
  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: 18) {
        HStack {
          Label("Limmr", systemImage: "bubble.left.and.text.bubble.right").font(
            .system(size: 15, weight: .semibold))
          Spacer()
          Badge(text: "\(store.menuWaitingCount) waiting", accent: store.menuWaitingCount > 0)
        }
        HStack(spacing: 32) {
          menuCount(store.menuWatchCount, label: "Watches")
          Button {
            store.openApprovals()
            open()
          } label: {
            menuCount(store.pendingApprovalCount, label: "Approvals")
          }.buttonStyle(.plain)
        }
        ConnectionStatusCard(store: store, stateOverride: stateOverride)
        FileSendReviewBanner(store: store)
        if store.pendingApprovalCount == 0 && store.home.waiting.isEmpty && store.fileReviewSuggestions.isEmpty {
          EmptyState(
            symbol: "checkmark.bubble", title: "All caught up",
            detail: "Watch updates and requests for your approval will appear here when they arrive."
          ).frame(height: 220)
        }
        ForEach(store.pending.prefix(3)) { item in
          ApprovalCard(store: store, approval: item)
            .disabled(state != .connected)
        }
        if !store.home.waiting.isEmpty {
          VStack(alignment: .leading, spacing: 10) {
            BlockHeading(title: "Waiting")
            ForEach(store.home.waiting) { item in
              WaitingTile(store: store, item: item)
            }
          }
        }
        ActionFeedback(store: store, action: store.action)
      }.padding(20)
    }
    .safeAreaInset(edge: .bottom, spacing: 0) {
      VStack(spacing: 12) {
        Divider()
        Button {
          store.selectPage(.overview)
          open()
        } label: {
          HStack {
            Text("Open Limmr")
            Spacer()
            Image(systemName: "arrow.up.right")
          }
        }.limmrButton().font(.system(size: 13)).accessibilityLabel("Open Limmr")
      }.padding(20).background(Color(nsColor: .windowBackgroundColor))
    }
    .frame(width: 390)
      .frame(maxHeight: 620)
      .background(Color(nsColor: .windowBackgroundColor))
      .task(id: store.sendRevision) {
        if !store.pending.isEmpty { await store.refreshPendingOutboxIDs() }
      }
  }
  private func menuCount(_ count: Int, label: String) -> some View {
    VStack(alignment: .leading, spacing: 4) {
      Text(count.formatted()).font(.title2.weight(.semibold)).monospacedDigit()
      Text(label).font(.caption).foregroundStyle(AccessibleSecondary())
    }.accessibilityElement(children: .ignore).accessibilityLabel("\(count) \(label)")
  }
}

extension AppStore {
  var fileReviewSuggestions: [CircleSuggestion] { home.suggestions.filter { $0.attachment != nil && $0.state == "pending" } }
  var menuWaitingCount: Int { pendingApprovalCount + home.waiting.count + fileReviewSuggestions.count }
  var menuWatchCount: Int {
    HomeTriggerPresentation.armedWatches(home.watches, now: presentationNow).count
  }
}
