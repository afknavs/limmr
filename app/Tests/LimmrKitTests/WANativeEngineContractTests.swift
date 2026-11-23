import Foundation
import Testing
@testable import LimmrKit

/// The fixtures in Fixtures/wa_native are copied byte for byte from the engine's
/// generated handler output (engine/internal/api/testdata/wa_native). These tests
/// pin what each card and view actually shows, not only that decoding succeeds.
@Suite struct WANativeEngineContractTests {
  private func fixture<T: Decodable>(_ name: String, as type: T.Type) throws -> T {
    let url = URL(filePath: #filePath).deletingLastPathComponent().appending(path: "Fixtures/wa_native/\(name).json")
    return try Wire.decode(type, from: Data(contentsOf: url))
  }

  @Test func groupCardsNameTheGroupTheRoleAndEveryMember() throws {
    let create = try fixture("approval_group_create", as: Approval.self)
    #expect(create.lifecycle == .pendingApproval)
    #expect(create.approval?.url == "limmr://approvals/\(create.id)")
    #expect(WANativePresentation.title(kind: create.kind, action: create.action, chatName: "") == "Create WhatsApp group Sketch Club")
    #expect(create.action?.members?.map(\.displayName) == ["Leo Park", "Ivy Chen"])
    #expect(create.action?.members?.allSatisfy { $0.phoneMasked?.isEmpty == false } == true)

    let add = try fixture("approval_group_add", as: Approval.self)
    #expect(WANativePresentation.title(kind: add.kind, action: add.action, chatName: "fallback") == "Add members to Design Club")
    #expect(add.action?.ownerRole == "admin")
    #expect(add.action?.members?.map(\.displayName) == ["Leo Park"])

    let invite = try fixture("approval_group_invite", as: Approval.self)
    #expect(WANativePresentation.title(kind: invite.kind, action: invite.action, chatName: "") == "Send Ivy Chen a private invite to Sketch Club")
  }

  @Test func pollAndEventCardsCarryTheirContent() throws {
    let poll = try fixture("approval_poll", as: Approval.self)
    #expect(poll.action?.pollFields.question == "Which day?")
    #expect(poll.action?.pollFields.options == ["Friday", "Saturday"])
    #expect(WANativePresentation.choices(multiple: poll.action?.pollFields.multiple, selectableCount: poll.action?.pollFields.selectableCount) == "Several choices")

    let event = try fixture("approval_event", as: Approval.self)
    #expect(event.action?.eventFields.title == "Meetup")
    #expect(event.action?.eventFields.timezone == "Asia/Kolkata")

    // A cancel card must say which event it cancels.
    let cancel = try fixture("approval_event_cancel", as: Approval.self)
    #expect(cancel.action?.messageId?.isEmpty == false)
    #expect(cancel.action?.previousEvent?.title == "Meetup")
    #expect(cancel.action?.previousEvent?.start == "2026-11-28T18:00:00+05:30")
  }

  @Test func pollAndEventReadsShowCountsVotersAndRSVPs() throws {
    let poll = try fixture("poll_read", as: PollRead.self)
    #expect(poll.question == "Which day?")
    #expect(poll.options.map(\.name) == ["Friday", "Saturday"])
    #expect(poll.options.map(\.votes) == [1, 0])
    #expect(poll.options.first?.voters?.map(\.displayName) == ["Leo Park"])
    #expect(poll.totalVoters == 1)
    #expect(poll.votersAvailable == true)
    #expect(poll.note?.isEmpty == false)

    let event = try fixture("event_read", as: EventRead.self)
    #expect(event.title == "Meetup")
    #expect(event.timezone == "Asia/Kolkata")
    #expect(event.timezoneSource == "limmr")
    #expect(event.canceled == false)
    #expect(event.rsvps?.going?.map(\.displayName) == ["Leo Park"])
    #expect(event.rsvpsAvailable == true)
  }

  @Test func membersOutboxAndCountsMatchTheEngine() throws {
    let group = try fixture("group_members", as: GroupMembersResponse.self)
    #expect(group.group.name == "Design Club")
    #expect(group.group.ownerRole == "admin")
    #expect(group.membersSource == "live")
    #expect(group.group.members.map { "\($0.displayName):\($0.role ?? "")" } == ["Leo Park:member", "Sam Owner:admin"])

    let outbox = try fixture("outbox", as: OutboxResponse.self)
    let item = try #require(outbox.items.first)
    #expect(item.kind == "poll")
    #expect(item.lifecycle == .pendingApproval)
    #expect(item.chatName == "Design Club")
    #expect(item.agentName == "Example AI")

    let counts = try fixture("outbox_counts", as: OutboxCounts.self)
    #expect(counts.pendingApproval == 1)
    #expect(counts.failed24h == 0)
    #expect(counts.expired24h == 0)
  }

  @Test func optinsAreActiveForTheLinkedAccountAndAuthorizedSendsSayHow() throws {
    let response = try fixture("optins", as: FirstContactOptinsResponse.self)
    let optin = try #require(response.optins.first)
    #expect(response.accountJid == "15550100@s.whatsapp.net")
    #expect(optin.accountJid == response.accountJid)
    #expect(optin.keyId == "fixture-key")
    #expect(optin.revokedAt == nil)

    let sent = try fixture("draft_first_contact_authorized", as: SendDraftStatus.self)
    #expect(sent.ownerAuthorization?.accepted == true)
    #expect(sent.ownerAuthorization?.optinId == optin.id)
    #expect(sent.ownerAuthorization?.kid == "fixture-key")
  }
}
