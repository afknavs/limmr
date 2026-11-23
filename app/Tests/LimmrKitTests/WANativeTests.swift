import Foundation
import Testing
@testable import LimmrKit

@Suite struct WANativeTests {
  private func fixture<T: Decodable>(_ name: String, as type: T.Type) throws -> T {
    let url = URL(filePath: #filePath).deletingLastPathComponent().appending(path: "Fixtures/wa_native/\(name).json")
    return try Wire.decode(type, from: Data(contentsOf: url))
  }

  @Test(arguments: ["group_add", "group_create", "group_invite", "poll", "event", "event_cancel"])
  func approvalFixtures(kind: String) throws {
    let value = try fixture("approval_" + kind, as: Approval.self)
    #expect(value.kind == kind)
    #expect(value.action != nil)
    #expect(value.lifecycle != nil)
    #expect(try Wire.decode(Approval.self, from: Wire.data(value)) == value)
  }

  @Test func groupAndOutboxFixturesDecode() throws {
    let group = try fixture("group_members", as: GroupMembersResponse.self)
    #expect(!group.group.members.isEmpty)
    #expect(group.group.members.allSatisfy { $0.role != nil })
    let outbox = try fixture("outbox", as: OutboxResponse.self)
    #expect(!outbox.items.isEmpty)
    #expect(outbox.items.allSatisfy { $0.lifecycle != .unknown })
    let counts = try fixture("outbox_counts", as: OutboxCounts.self)
    #expect(counts.pendingApproval >= 0)
    #expect(counts.failed24h != nil)
    #expect(counts.expired24h != nil)
    #expect(try Wire.decode(OutboxCounts.self, from: Wire.data(counts)) == counts)
  }

  @Test func nativeReadsDecodeOnTheNormalMessageModel() throws {
    let poll = try fixture("poll_read", as: PollRead.self)
    #expect(!poll.options.isEmpty)
    let event = try fixture("event_read", as: EventRead.self)
    #expect(Timestamp.date(event.start) != nil)
    let messages = try [Wire.decode(Message.self, from: Wire.data(poll)), Wire.decode(Message.self, from: Wire.data(event))]
    #expect(messages[0].poll == poll)
    #expect(messages[1].event == event)
    #expect(try Wire.decode(Message.self, from: Wire.data(messages[0])).poll == poll)
    #expect(try Wire.decode(Message.self, from: Wire.data(messages[1])).event == event)
  }

  @Test func optinsAndVerifiedAuthorizationDecode() throws {
    let response = try fixture("optins", as: FirstContactOptinsResponse.self)
    #expect(!response.optins.isEmpty)
    #expect(response.optins.allSatisfy { !$0.accountJid.isEmpty })
    let result = try fixture("draft_first_contact_authorized", as: SendDraftStatus.self)
    #expect(result.ownerAuthorization?.accepted == true)
    #expect(result.ownerAuthorization?.optinId != nil)
  }

  @Test func legacyPayloadsAndUnknownLifecycleStayReadable() throws {
    let value = try Wire.decode(Approval.self, from: Data(#"{"id":"a1","created_at":"2026-11-19T12:00:00Z","expires_at":"2026-11-19T12:30:00Z","text":"See you Friday","kind":"message","chat_jid":"fake-chat","agent_id":"agent-1","state":"pending","edited":false,"new_extra":true}"#.utf8))
    #expect(value.isPending)
    #expect(value.action == nil)
    #expect(value.lifecycle == nil)
    let unknown = try Wire.decode(OutboxItem.self, from: Data(#"{"id":"future","kind":"group_add","agent_id":"agent-1","lifecycle":"future_state","future_field":"ignored"}"#.utf8))
    #expect(unknown.lifecycle == .unknown)
    let message = try Wire.decode(Message.self, from: Data(#"{"id":"old","chat_jid":"fake-chat","sender":"maya","timestamp":"2026-11-19T12:00:00Z","content":"Hi"}"#.utf8))
    #expect(message.poll == nil && message.event == nil)
    #expect(message.displayText == "Hi")
    let noCounts = try Wire.decode(PollRead.self, from: Data(#"{"question":"When?","voters_available":false,"options":[{"name":"Friday","votes":null}],"total_voters":null}"#.utf8))
    #expect(noCounts.options.first?.votes == nil)
    #expect(noCounts.totalVoters == nil)
    #expect(noCounts.votersAvailable == false)
  }

  @Test func groupingMovesExpiredApprovalsAndDeduplicatesByID() throws {
    let now = try #require(Timestamp.date("2026-11-19T12:00:00Z"))
    var expired = OutboxItem(id: "expired", kind: "message", lifecycle: .pendingApproval, agentId: "agent-1")
    expired.expiresAt = "2026-11-19T12:00:00Z"
    let wait = OutboxItem(id: "wait", kind: "event", lifecycle: .pendingApproval, agentId: "agent-1")
    let otherItems = SendLifecycle.allCases.filter { $0 != .pendingApproval && $0 != .expired }.map {
      OutboxItem(id: $0.rawValue, kind: "message", lifecycle: $0, agentId: "agent-1")
    }
    var retry = wait
    retry.deduplicated = true
    let groups = WANativePresentation.groups([expired, wait, retry] + otherItems, now: now)
    #expect(groups[.expired]?.map(\.id) == ["expired"])
    #expect(groups[.pendingApproval]?.map(\.id) == ["wait"])
    #expect(WANativePresentation.order.allSatisfy { groups[$0]?.count == 1 })
    #expect(WANativePresentation.status(.failed, failure: SendFailure(code: "offline", message: "Phone offline.")) == "Phone offline.")
    #expect(WANativePresentation.status(.canceled, canceledBy: "Claude Code") == "Canceled by Claude Code.")
    #expect(WANativePresentation.status(.expired, expiry: expired.expiresAt).contains("nothing was sent"))
  }

  @Test func eachNativeCardAndMemberResultHasPlainCopy() throws {
    let titles = [
      "Create WhatsApp group Poster Team", "Add members to Design Club", "Remove members from Design Club",
      "Send Ivy Chen a private invite to Design Club", "Send a WhatsApp poll to Design Club",
      "Create a WhatsApp event in Design Club", "Update the WhatsApp event in Design Club",
      "Cancel the WhatsApp event in Design Club",
    ]
    #expect(WANativeDemo.approvals.map {
      WANativePresentation.title(kind: $0.kind, action: $0.action, chatName: "Design Club")
    } == titles)
    let statuses = ["added", "already_member", "invite_required", "not_on_whatsapp", "removed", "not_member", "failed"]
    #expect(statuses.map(WANativePresentation.memberStatus) ==
      ["Added", "Already a member", "Needs a private invite", "Not on WhatsApp", "Removed", "Not a member", "Failed"])
    #expect(WANativePresentation.choices(multiple: false, selectableCount: 1) == "One choice")
    #expect(WANativePresentation.choices(multiple: true, selectableCount: 0) == "Several choices")
    #expect(WANativePresentation.authorizedFirstContact(agent: "Claude Code", recipient: "Leo Park", label: "Laptop") ==
      "Claude Code started a new chat with Leo Park · authorized in Claude Code with your key ‘Laptop’")
  }

  @Test func eventUsesTheTwoZonesAndPreservesUnchangedFieldsOnUpdates() throws {
    let event = WANativeDemo.event.fields
    let utc = try #require(TimeZone(identifier: "UTC"))
    let kolkata = try #require(TimeZone(identifier: "Asia/Kolkata"))
    let locale = Locale(identifier: "en_GB")
    let lines = WANativePresentation.eventTimes(event, macZone: utc, locale: locale)
    #expect(lines.count == 2)
    #expect(lines.first?.contains("18:00") == true)
    #expect(lines.last?.contains("12:30") == true)
    #expect(lines.last?.hasPrefix("On this Mac") == true)
    #expect(WANativePresentation.eventTimes(event, macZone: kolkata, locale: locale).count == 1)
    let update = try Wire.decode(WhatsAppAction.self, from: Data(#"{"message_id":"event","before":{"title":"Sketch night","start":"2026-11-28T18:00:00+05:30","timezone":"Asia/Kolkata","location":"204"},"after":{"location":"306"}}"#.utf8))
    #expect(update.previousEvent?.location == "204")
    #expect(update.eventFields.location == "306")
    #expect(update.eventFields.title == "Sketch night")
    #expect(update.eventFields.timezone == "Asia/Kolkata")
  }

  @Test func controlClientUsesTheCancellationAndOptinRoutes() async throws {
    let config = URLSessionConfiguration.ephemeral
    config.protocolClasses = [WANativeURLProtocol.self]
    let session = URLSession(configuration: config)
    defer { session.invalidateAndCancel() }
    let client = APIClient(baseURL: URL(string: "http://127.0.0.1:31990")!, token: "synthetic", session: session)
    let canceled = try await client.cancelOutbox(id: "draft-1")
    #expect(canceled.lifecycle == .canceled)
    try await client.revokeFirstContactOptin(id: "optin-1")
    try await client.createFirstContactOptin(.init(agentId: "agent-1", keyId: "laptop",
                                                  publicKey: Data(repeating: 0, count: 32).base64EncodedString(), label: "Laptop"))
    #expect(try await client.outbox(lifecycles: [.pendingApproval, .failed]).isEmpty)
    #expect(try await client.outboxCounts().pendingApproval == 42)
    #expect(try await client.groupMembers(id: WANativeDemo.groupID).group.ownerRole == "admin")
  }

  @Test func demoMutationsUpdateTheSyntheticRows() async throws {
    let demo = DemoBackend(waNative: true)
    let initial = try await demo.outboxCounts().pendingApproval
    let pending = try await demo.outbox(lifecycles: [.pendingApproval])
    let item = try #require(pending.first)
    let approvalID = try #require(item.approvalID)
    let canceled = try await demo.cancelOutbox(id: item.id)
    #expect(canceled.lifecycle == .canceled)
    #expect(try await demo.cancelOutbox(id: item.id).lifecycle == .canceled)
    #expect(try await demo.approval(id: approvalID).sendLifecycle == .canceled)
    #expect(try await demo.outboxCounts().pendingApproval == initial - 1)
    try await demo.revokeFirstContactOptin(id: "laptop")
    #expect(try await demo.firstContactOptins().optins.first { $0.id == "laptop" }?.revokedAt != nil)
    #expect(try await EmptyBackend().outboxCounts().pendingApproval == 0)
  }
}

private final class WANativeURLProtocol: URLProtocol, @unchecked Sendable {
  override class func canInit(with request: URLRequest) -> Bool { true }
  override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

  override func startLoading() {
    guard let url = request.url, let method = request.httpMethod else { return }
    var status = 200
    let body: String
    switch (method, url.path) {
    case ("POST", "/v1/outbox/draft-1/cancel"):
      body = #"{"id":"draft-1","agent_id":"agent-1","kind":"message","lifecycle":"canceled"}"#
    case ("POST", "/v1/first-contact/optins/optin-1/revoke"):
      body = "{}"
    case ("POST", "/v1/first-contact/optins"):
      let payload = requestBody().flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: String] }
      if Set(payload?.keys.map { $0 } ?? []) != ["agent_id", "key_id", "public_key", "label"] { status = 400 }
      body = "{}"
    case ("GET", "/v1/outbox") where URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?.contains(
      .init(name: "lifecycle", value: "pending_approval,failed")) == true:
      body = #"{"items":[]}"#
    case ("GET", "/v1/outbox/counts"):
      body = #"{"pending_approval":42,"failed_24h":2,"expired_24h":3}"#
    case ("GET", "/v1/groups/120363000000000001@g.us/members"):
      body = #"{"group":{"id":"120363000000000001@g.us","name":"Design Club","owner_role":"admin","members":[]}}"#
    default:
      status = 404
      body = "{}"
    }
    let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: ["Content-Type": "application/json"])!
    client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
    client?.urlProtocol(self, didLoad: Data(body.utf8))
    client?.urlProtocolDidFinishLoading(self)
  }
  private func requestBody() -> Data? {
    if let body = request.httpBody { return body }
    guard let stream = request.httpBodyStream else { return nil }
    stream.open()
    defer { stream.close() }
    var body = Data()
    var buffer = [UInt8](repeating: 0, count: 1024)
    while true {
      let count = stream.read(&buffer, maxLength: buffer.count)
      if count == 0 { return body }
      if count < 0 || body.count + count > 4096 { return nil }
      body.append(contentsOf: buffer.prefix(count))
    }
  }

  override func stopLoading() {}
}
