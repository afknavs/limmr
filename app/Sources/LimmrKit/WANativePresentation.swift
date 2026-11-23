import Foundation

public enum WANativePresentation {
  public static let order: [SendLifecycle] = [
    .pendingApproval, .sending, .uncertain, .sent, .failed, .expired, .canceled, .denied, .draft, .unknown,
  ]

  public static func groups(_ items: [OutboxItem], now: Date) -> [SendLifecycle: [OutboxItem]] {
    var seen = Set<String>()
    return Dictionary(grouping: items.filter { seen.insert($0.id).inserted }) {
      $0.lifecycle.at(now, expiresAt: $0.expiresAt)
    }
  }

  public static func label(_ lifecycle: SendLifecycle) -> String {
    switch lifecycle {
    case .pendingApproval: "Waiting for you"
    case .sending: "Sending"
    case .uncertain: "Delivery uncertain"
    case .sent: "Sent"
    case .failed: "Failed"
    case .expired: "Expired"
    case .canceled: "Canceled"
    case .denied: "Denied"
    case .draft: "Drafts"
    case .unknown: "Unknown status"
    }
  }

  public static func status(_ lifecycle: SendLifecycle, failure: SendFailure? = nil,
                            expiry: String? = nil, canceledBy: String? = nil) -> String {
    switch lifecycle {
    case .pendingApproval: "Waiting for your approval."
    case .sending: "Delivery is in progress."
    case .sent: "WhatsApp acknowledged this send."
    case .failed: failure?.message ?? "WhatsApp couldn’t complete this action."
    case .expired:
      if let date = expiry.flatMap(Timestamp.date) {
        "Expired \(date.formatted(.dateTime.hour(.twoDigits(amPM: .omitted)).minute(.twoDigits))), nothing was sent."
      } else { "Expired before approval. Nothing was sent." }
    case .canceled: canceledBy.map { "Canceled by \($0)." } ?? "Canceled before sending."
    case .denied: "You denied this request. Nothing was sent."
    case .draft: "Saved as a draft."
    case .uncertain: "WhatsApp may have received this. Limmr won’t retry it automatically."
    case .unknown: "Delivery status is unavailable."
    }
  }

  public static func isNative(_ kind: String) -> Bool {
    ["group_create", "group_add", "group_remove", "group_invite", "poll", "event", "event_update", "event_cancel"].contains(kind)
  }

  public static func title(kind: String, action: WhatsAppAction?, chatName: String) -> String {
    let group = action?.groupName ?? chatName
    switch kind {
    case "group_create": return "Create WhatsApp group \(action?.name ?? "with these members")"
    case "group_add": return "Add members to \(group)"
    case "group_remove": return "Remove members from \(group)"
    case "group_invite":
      let invitee = action?.member ?? action?.members?.first
      return "Send \(invitee?.displayName ?? "this person") a private invite to \(group)"
    case "poll": return "Send a WhatsApp poll to \(chatName)"
    case "event": return "Create a WhatsApp event in \(chatName)"
    case "event_update": return "Update the WhatsApp event in \(chatName)"
    case "event_cancel": return "Cancel the WhatsApp event in \(chatName)"
    default: return "Send to \(chatName)"
    }
  }

  public static func role(_ value: String) -> String {
    switch value {
    case "superadmin": "Super admin"
    case "admin": "Admin"
    case "member": "Member"
    case "none": "No group role"
    default: "Role unavailable"
    }
  }

  public static func memberStatus(_ value: String) -> String {
    switch value {
    case "added": "Added"
    case "already_member": "Already a member"
    case "invite_required": "Needs a private invite"
    case "not_on_whatsapp": "Not on WhatsApp"
    case "removed": "Removed"
    case "not_member": "Not a member"
    case "failed": "Failed"
    case "verified": "Verified"
    default: "Status unavailable"
    }
  }

  public static func choices(multiple: Bool?, selectableCount: Int?) -> String? {
    if let multiple { return multiple ? "Several choices" : "One choice" }
    return selectableCount.map { $0 == 1 ? "One choice" : "Several choices" }
  }

  public static func eventTimes(_ event: EventFields, macZone: TimeZone = .current,
                                locale: Locale = .current) -> [String] {
    guard let start = event.start.flatMap(Timestamp.date) else { return [] }
    let end = event.end.flatMap(Timestamp.date)
    let zone = event.timezone.flatMap(TimeZone.init(identifier:)) ?? macZone
    func line(in timeZone: TimeZone) -> String {
      let formatter = DateFormatter()
      formatter.timeZone = timeZone
      formatter.locale = locale
      formatter.dateStyle = .medium
      formatter.timeStyle = .short
      let times = formatter.string(from: start) + (end.map { " – " + formatter.string(from: $0) } ?? "")
      return times + " · " + timeZone.identifier
    }
    if zone == macZone || zone.identifier == macZone.identifier { return [line(in: zone)] }
    return [line(in: zone), "On this Mac · " + line(in: macZone)]
  }

  public static func authorizedFirstContact(agent: String, recipient: String, label: String?) -> String {
    let key = label.map { " with your key ‘\($0)’" } ?? " with your key"
    return "\(agent) started a new chat with \(recipient) · authorized in \(agent)\(key)"
  }

  public static func authorizationReason(_ code: String?) -> String {
    switch code {
    case "bad_signature": "The signature didn’t match the registered key."
    case "expired": "The authorization expired."
    case "replayed": "The authorization was already used."
    case "wrong_recipient": "The authorization named a different recipient."
    case "wrong_text": "The message changed after authorization."
    case "no_optin": "No matching key was registered."
    case "revoked": "The key was revoked."
    case "wrong_account": "The authorization named a different WhatsApp account."
    case "wrong_agent": "The authorization named a different AI."
    case "malformed": "The authorization couldn’t be read."
    case "not_first_contact": "This chat already exists."
    default: "The reason is unavailable."
    }
  }
}
