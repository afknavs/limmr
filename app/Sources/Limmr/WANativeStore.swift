import Foundation
import LimmrKit

extension AppStore {
  var approvalNow: Date { usesFixtureClock ? fixtureNow : max(approvalClock, Date()) }

  var pendingApprovalCount: Int {
    if let counts = sendCounts, let asOf = sendCountsAsOf {
      let end = approvalNow
      let expiredLocally = approvals.filter { item in
        item.isPending(at: asOf) && !item.isPending(at: end)
      }.count
      return max(0, counts.pendingApproval - expiredLocally)
    }
    if !approvals.isEmpty { return pending.count }
    return status?.pendingApprovals ?? 0
  }

  var hasApprovalRoute: Bool {
    switch pendingActivityRoute ?? activityPath.last {
    case .approvals, .approval: true
    default: false
    }
  }

  func openApprovals(_ id: String? = nil) {
    showSetup = false
    if let id, activityPath.last == .outbox {
      activityPath.append(.approval(id))
    } else {
      openActivityRoute(id.map(ActivityRoute.approval) ?? .approvals)
    }
  }

  func approvalRecord(_ id: String) -> Approval? {
    approvalDetails[id] ?? approvals.first { $0.id == id }
  }

  func fetchApproval(_ id: String) async throws {
    let generation = backendGeneration
    let revision = sendRevision
    let value = try await backend.approval(id: id)
    guard generation == backendGeneration, revision == sendRevision, !Task.isCancelled else { return }
    approvalDetails[id] = value
  }

  private func recordApproval(_ approval: Approval) {
    approvalDetails[approval.id] = approval
    if let index = approvals.firstIndex(where: { $0.id == approval.id }) { approvals[index] = approval }
  }

  func refreshSendCounts() async {
    let generation = backendGeneration
    let revision = sendRevision
    let counts = try? await backend.outboxCounts()
    guard generation == backendGeneration, revision == sendRevision, !Task.isCancelled else { return }
    if let counts {
      sendCounts = counts
      sendCountsAsOf = approvalNow
    }
  }

  func monitorApprovalBadge() async {
    var nextCountRead = Date.distantPast
    while !Task.isCancelled {
      // The badge sleeps on wall-clock deadlines even when sample data freezes the display clock.
      let clock = Date()
      let nearest = (approvals + Array(approvalDetails.values))
        .filter { $0.isPending(at: clock) }
        .compactMap { Timestamp.date($0.expiresAt) }.min() ?? .distantFuture
      let outboxExpiry = (outboxItems ?? []).filter { $0.lifecycle.at(clock, expiresAt: $0.expiresAt) == .pendingApproval }
        .compactMap { $0.expiresAt.flatMap(Timestamp.date) }.min() ?? .distantFuture
      let target = min(nearest, outboxExpiry, nextCountRead)
      let delay = min(15, target.timeIntervalSinceNow)
      if delay > 0 {
        do { try await Task.sleep(for: .seconds(delay)) } catch { return }
      }
      let now = Date()
      approvalClock = now
      updateApprovalNotifications()
      if now >= nextCountRead || now >= nearest {
        nextCountRead = now.addingTimeInterval(15)
        if status?.linked == true { await refreshSendCounts() }
      }
    }
  }

  func refreshPendingApprovals() async throws {
    let generation = backendGeneration
    let revision = sendRevision
    var path = "/v1/approvals?state=pending"
    var cursors = Set<String>()
    var pending: [Approval] = []
    repeat {
      let response: ApprovalsResponse = try await backend.get(path)
      guard generation == backendGeneration, revision == sendRevision, !Task.isCancelled else { return }
      pending += response.approvals.filter(\.isPending)
      guard let cursor = response.nextCursor, !cursor.isEmpty, cursors.insert(cursor).inserted else { break }
      var next = URLComponents()
      next.path = "/v1/approvals"
      next.queryItems = [.init(name: "state", value: "pending"), .init(name: "cursor", value: cursor)]
      guard let nextPath = next.string else { break }
      path = nextPath
    } while true
    var ids = Set<String>()
    approvals = (pending + approvals.filter { !$0.isPending }).filter { ids.insert($0.id).inserted }
    updateApprovalNotifications()
  }

  func refreshPendingOutboxIDs() async {
    let generation = backendGeneration
    let revision = sendRevision
    guard let items = try? await backend.outbox(lifecycles: [.pendingApproval]),
          generation == backendGeneration, revision == sendRevision, !Task.isCancelled else { return }
    pendingOutboxIDs = Dictionary(items.compactMap { item in
      item.approvalID.map { ($0, item.id) }
    }, uniquingKeysWith: { first, _ in first })
  }

  func refreshOutbox() async {
    let generation = backendGeneration
    let revision = sendRevision
    do {
      let items = try await backend.outbox()
      guard generation == backendGeneration, revision == sendRevision, !Task.isCancelled else { return }
      outboxItems = items
      outboxError = nil
    } catch {
      guard generation == backendGeneration, revision == sendRevision, !Task.isCancelled else { return }
      outboxError = "The outbox couldn’t be loaded."
    }
  }

  func resolve(_ id: String, approve: Bool, text: String? = nil) async {
    guard !busy else { return }
    let generation = backendGeneration
    await perform(action: "approval-\(id)") { [self] in
      guard generation == backendGeneration else { return }
      if approvalRecord(id) == nil { try await fetchApproval(id) }
      guard let record = approvalRecord(id), record.isPending(at: approvalNow) else {
        throw BackendError.invalidTransition
      }
      do {
        if let result = try await backend.decideApproval(id: id, approve: approve, text: text),
           generation == backendGeneration {
          recordApproval(result)
        }
      } catch BackendError.http(409) {
        try? await fetchApproval(id)
        if let updated = approvalDetails[id] { recordApproval(updated) }
        await refreshSendCounts()
        updateApprovalNotifications()
        throw BackendError.invalidTransition
      }
      guard generation == backendGeneration else { return }
      sendRevision += 1
      if approvalRecord(id)?.isPending(at: approvalNow) == true {
        try? await fetchApproval(id)
        if let updated = approvalDetails[id] { recordApproval(updated) }
      }
      updateApprovalNotifications()
      await refresh()
    }
  }

  func cancelOutgoing(_ id: String) async {
    guard !busy else { return }
    let generation = backendGeneration
    await perform(action: "outbox-\(id)") { [self] in
      guard generation == backendGeneration else { return }
      do {
        let item = try await backend.cancelOutbox(id: id)
        guard generation == backendGeneration else { return }
        let index = outboxItems?.firstIndex(where: { $0.id == id })
        let priorApprovalID = index.flatMap { outboxItems?[$0].approvalID }
        if let index { outboxItems?[index] = item }
        if let approvalID = item.approvalID ?? priorApprovalID ?? approvals.first(where: { outboxID(for: $0) == id })?.id,
           var approval = approvalRecord(approvalID) {
          approval.lifecycle = item.lifecycle
          recordApproval(approval)
        }
      } catch BackendError.http(409) {
        await refresh()
        await refreshOutbox()
        throw BackendError.invalidTransition
      }
      guard generation == backendGeneration else { return }
      sendRevision += 1
      updateApprovalNotifications()
      await refresh()
    }
  }

  func outboxID(for approval: Approval) -> String? {
    approval.draftId ?? approval.outboxId ?? pendingOutboxIDs[approval.id] ?? outboxItems?.first { $0.approvalID == approval.id }?.id
  }

  func refreshAuthorizationLabels() async {
    let generation = backendGeneration
    guard let response = try? await backend.firstContactOptins(),
          generation == backendGeneration, !Task.isCancelled else { return }
    rememberAuthorizationLabels(response.optins)
  }

  func rememberAuthorizationLabels(_ optins: [FirstContactOptin]) {
    for optin in optins { authorizationLabels[optin.id] = optin.displayLabel }
  }

  func authorizedFirstContactLine(_ activity: Activity) -> String? {
    guard activity.kind == "sent",
          activity.confirmedVia == "owner_authorization" || activity.ownerAuthorization?.accepted == true else { return nil }
    let recipient = activity.firstContactPerson?.name ?? activity.chatJids.first.map(chatName) ?? "a new contact"
    let authorization = activity.ownerAuthorization
    let id = authorization?.optinId ?? activity.optinId
    let label = authorization?.label ?? id.flatMap { authorizationLabels[$0] }
    return WANativePresentation.authorizedFirstContact(agent: agentName(activity.agentId), recipient: recipient, label: label)
  }
}
