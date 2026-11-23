import Foundation

public enum WANativeDemo {
  public static let groupID = "120363000000000001@g.us"
  public static let account = "15550100@s.whatsapp.net"
  public static let cutoff = "2026-10-17T12:30:00Z"
  public static let maya = WhatsAppMember(personId: "maya", name: "Maya Rao", phoneMasked: "+1 ••• 0101", role: "member", status: "verified")
  public static let leo = WhatsAppMember(personId: "leo", name: "Leo Park", phoneMasked: "+1 ••• 0102", role: "member", status: "verified")
  public static let ivy = WhatsAppMember(personId: "ivy", name: "Ivy Chen", phoneMasked: "+1 ••• 0103", role: "member", status: "verified")

  public static let group = GroupMembersResponse(
    group: .init(id: groupID, name: "Design Club", ownerRole: "admin", memberCount: 3,
                 members: [.init(name: "Sam Owner", role: "admin"), maya, leo]),
    source: "live", fetchedAt: DemoData.now)

  public static let poll = PollRead(
    type: "poll", messageId: "studio-poll", chat: groupID, question: "When should we meet?",
    multiple: true, selectableCount: 0,
    options: [.init(name: "Friday", votes: 2, voters: [maya, leo]),
              .init(name: "Saturday", votes: 1, voters: [leo])],
    totalVoters: 2, votersAvailable: true, countsComplete: false,
    note: "Votes cast before this Mac was linked are not visible.")

  public static let event = EventRead(
    type: "event", messageId: "studio-event", chat: groupID, title: "Studio sketch night",
    start: "2026-11-28T18:00:00+05:30", end: "2026-11-28T20:00:00+05:30",
    timezone: "Asia/Kolkata", timezoneSource: "limmr", location: "Room 204",
    link: "https://example.com/studio", description: "Bring your sketches for the poster.", canceled: false,
    rsvps: .init(going: [maya], notGoing: [ivy], maybe: [leo]), rsvpsAvailable: true)

  public static let optins: [FirstContactOptin] = [
    .init(id: "laptop", agentId: "agent-1", accountJid: account, keyId: "laptop", label: "Laptop", createdAt: DemoData.now),
    .init(id: "old-desktop", agentId: "agent-1", accountJid: account, keyId: "old-desktop", label: "Old desktop",
          createdAt: DemoData.date(1440), revokedAt: DemoData.now),
  ]

  public static let approvals: [Approval] = {
    func approval(_ kind: String, action: WhatsAppAction) -> Approval {
      Approval(id: "approval-" + kind, agentId: "agent-1", chatJid: groupID, kind: kind, text: "",
               createdAt: DemoData.now, expiresAt: cutoff, state: "pending", lifecycle: .pendingApproval,
               action: action, draftId: "draft-" + kind, chatName: "Design Club")
    }
    var changed = event.fields
    changed.start = "2026-11-28T19:00:00+05:30"
    changed.end = "2026-11-28T21:00:00+05:30"
    changed.location = "Room 306"
    return [
      approval("group_create", action: .init(name: "Poster Team", members: [maya, leo])),
      approval("group_add", action: .init(group: groupID, groupName: "Design Club", ownerRole: "admin", members: [ivy])),
      approval("group_remove", action: .init(group: groupID, groupName: "Design Club", ownerRole: "admin", members: [leo])),
      approval("group_invite", action: .init(group: groupID, groupName: "Design Club", member: ivy)),
      approval("poll", action: .init(poll: .init(question: poll.question, options: ["Friday", "Saturday"], multiple: true))),
      approval("event", action: .init(event: event.fields)),
      approval("event_update", action: .init(messageId: event.messageId, before: event.fields, after: changed)),
      approval("event_cancel", action: .init(messageId: event.messageId, event: event.fields)),
    ]
  }()

  public static let history: [OutboxItem] = {
    let samples: [(SendLifecycle, String, String)] = [
      (.draft, "Maya Rao", "Poster copy"),
      (.sending, "Maya Rao", "Studio directions"),
      (.sent, "Leo Park", "Hello from Design Club"),
      (.uncertain, "Maya Rao", "Room booking"),
      (.failed, "Book Swap", "Reading list"),
      (.expired, "Maya Rao", "The next studio session"),
      (.canceled, "Design Club", "Saturday reminder"),
      (.denied, "Book Swap", "A new meetup time"),
    ]
    return samples.map { lifecycle, chat, summary in
      var item = OutboxItem(id: "sample-" + lifecycle.rawValue, kind: "message", lifecycle: lifecycle, agentId: "agent-1")
      item.agentName = "Claude Code"
      item.chatName = chat
      item.summary = summary
      item.updatedAt = DemoData.now
      if lifecycle == .expired { item.expiresAt = DemoData.date(10) }
      if lifecycle == .canceled { item.canceledBy = "Claude Code" }
      if lifecycle == .failed { item.failure = .init(code: "offline", message: "The linked phone was offline.") }
      if lifecycle == .sent {
        item.firstContact = true
        item.ownerAuthorization = .init(accepted: true, optinId: "laptop", kid: "laptop", label: "Laptop")
      }
      return item
    }
  }()

  public static let authorizationActivity: [Activity] = ([
    .init(id: 8091, at: DemoData.now, agentId: "agent-1", tool: "send", kind: "sent", chatJids: [],
          messageIds: [], count: 1, confirmedVia: "owner_authorization",
          ownerAuthorization: .init(accepted: true, optinId: "laptop", kid: "laptop", label: "Laptop")),
    .init(id: 8092, at: DemoData.now, agentId: "agent-1", tool: "send", kind: "owner_authorization_accepted",
          chatJids: [], messageIds: [], count: 0, optinId: "laptop"),
    .init(id: 8090, at: DemoData.date(2), agentId: "agent-1", tool: "send", kind: "owner_authorization_rejected",
          chatJids: [], messageIds: [], count: 0, reason: "expired"),
  ] as [Activity]).map {
    var row = $0
    if row.kind == "sent" {
      row.firstContact = true
      row.firstContactPerson = .init(id: "leo", name: "Leo Park")
    }
    return row
  }

  static func outboxItem(_ approval: Approval, agentName: String?) -> OutboxItem {
    var item = OutboxItem(id: approval.draftId ?? approval.id, kind: approval.kind,
                         lifecycle: approval.sendLifecycle, agentId: approval.agentId)
    item.agentName = agentName
    item.chatJid = approval.chatJid
    item.chatName = approval.chatName
    item.summary = approval.text
    item.createdAt = approval.createdAt
    item.expiresAt = approval.expiresAt
    item.updatedAt = approval.createdAt
    item.approvalId = approval.id
    item.action = approval.action
    item.memberResults = approval.memberResults
    return item
  }

  static let messages: [Message] = [
    .init(id: "studio-poll", chatJid: groupID, sender: "15550101@s.whatsapp.net", text: "", timestamp: DemoData.now, poll: poll),
    .init(id: "studio-event", chatJid: groupID, sender: "15550101@s.whatsapp.net", text: "", timestamp: DemoData.date(2), event: event),
  ]
}
