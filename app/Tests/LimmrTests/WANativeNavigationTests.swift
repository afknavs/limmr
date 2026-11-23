import Foundation
import LimmrKit
import Testing
@testable import Limmr

@MainActor @Suite struct WANativeNavigationTests {
  @Test func deepLinkFetchesTheRequestedApprovalWithAnEmptyStore() async throws {
    let store = AppStore(demo: true, snapshot: true, backend: DemoBackend(waNative: true))
    store.showSetup = true
    let id = "approval-group_invite"
    store.navigate(try #require(URL(string: "limmr://approvals/" + id)))
    #expect(store.hasApprovalRoute)
    #expect(!store.showSetup)
    #expect(store.page == .activity)
    #expect(store.pendingActivityRoute == .approval(id))
    #expect(store.approvalRecord(id) == nil)
    await store.activityDidAppear()
    #expect(store.activityPath == [.approval(id)])
    try await store.fetchApproval(id)
    #expect(store.approvalRecord(id)?.action?.member?.name == "Ivy Chen")
    store.leaveActivityRoute()
    #expect(store.page == .overview)
  }

  @Test func notificationDecisionCanResolveWithoutAnApprovalList() async {
    let store = AppStore(demo: true, snapshot: true, backend: DemoBackend(waNative: true))
    #expect(store.approvals.isEmpty)
    await store.resolve("approval-group_add", approve: false)
    #expect(store.approvalRecord("approval-group_add")?.sendLifecycle == .denied)
    #expect(store.error == nil)
  }

  @Test func approvalCountUsesTheControlCountAndDropsLocallyExpiredItems() async throws {
    let store = AppStore(demo: true, snapshot: true, backend: DemoBackend(waNative: true))
    await store.refresh()
    #expect(store.pendingApprovalCount == WANativeDemo.approvals.count)
    #expect(store.pending.count == WANativeDemo.approvals.count)
    store.fixtureNow = try #require(Timestamp.date(WANativeDemo.cutoff))
    #expect(store.pendingApprovalCount == 0)
    #expect(store.pending.isEmpty)
    let id = try #require(WANativeDemo.approvals.first?.id)
    await store.resolve(id, approve: true)
    #expect(store.approvalRecord(id)?.sendLifecycle == .pendingApproval)
    #expect(store.error != nil)
  }

  @Test func approvalListAndOutboxUseTheirRegisteredRoutes() async {
    let store = AppStore(demo: true, snapshot: true, backend: DemoBackend(waNative: true))
    store.openApprovals()
    await store.activityDidAppear()
    #expect(store.activityPath == [.approvals])
    store.openActivityRoute(.outbox)
    #expect(store.activityPath == [.outbox])
    await store.refreshOutbox()
    #expect(store.outboxItems?.contains { $0.lifecycle == .failed } == true)
    await store.cancelOutgoing("draft-group_invite")
    #expect(store.approvalRecord("approval-group_invite")?.sendLifecycle == .canceled)
    #expect(store.pendingApprovalCount == WANativeDemo.approvals.count - 1)
  }
}
