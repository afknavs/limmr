import Foundation

public enum SendLifecycle: String, Codable, CaseIterable, Sendable {
  case draft, pendingApproval = "pending_approval", sending, sent, uncertain, failed, denied, expired, canceled, unknown

  public init(from decoder: Decoder) throws {
    self = Self(rawValue: try decoder.singleValueContainer().decode(String.self)) ?? .unknown
  }

  public init(legacyState: String) {
    switch legacyState {
    case "pending", "needs_confirmation": self = .pendingApproval
    case "approved", "edited", "queued", "queued_peer": self = .sending
    default: self = Self(rawValue: legacyState) ?? .unknown
    }
  }

  public func at(_ now: Date, expiresAt: String?) -> Self {
    guard self == .pendingApproval, let expiry = expiresAt.flatMap(Timestamp.date), expiry <= now else { return self }
    return .expired
  }
}

public struct SendFailure: Codable, Sendable, Equatable {
  public var code: String
  public var message: String
}

public struct ApprovalLocator: Codable, Sendable, Equatable {
  public var id: String
  public var url: String
  public var `where`: String?
  public var expiresAt: String?
}

public struct WhatsAppMember: Codable, Sendable, Equatable {
  public var input: String?
  public var personId: String?
  public var name: String?
  public var phoneMasked: String?
  public var role: String?
  public var status: String?
  public var detail: String?

  public var displayName: String { name ?? phoneMasked ?? input ?? "Unknown person" }

  public init(input: String? = nil, personId: String? = nil, name: String? = nil, phoneMasked: String? = nil,
              role: String? = nil, status: String? = nil, detail: String? = nil) {
    self.input = input; self.personId = personId; self.name = name; self.phoneMasked = phoneMasked
    self.role = role; self.status = status; self.detail = detail
  }

  public init(from decoder: Decoder) throws {
    if let value = try? decoder.singleValueContainer().decode(String.self) {
      self.init(input: value)
    } else {
      let c = try decoder.container(keyedBy: CodingKeys.self)
      self.init(input: try c.decodeIfPresent(String.self, forKey: .input),
                personId: try c.decodeIfPresent(String.self, forKey: .personId),
                name: try c.decodeIfPresent(String.self, forKey: .name),
                phoneMasked: try c.decodeIfPresent(String.self, forKey: .phoneMasked),
                role: try c.decodeIfPresent(String.self, forKey: .role),
                status: try c.decodeIfPresent(String.self, forKey: .status),
                detail: try c.decodeIfPresent(String.self, forKey: .detail))
    }
  }
}

public struct EventFields: Codable, Sendable, Equatable {
  public var title: String?
  public var start: String?
  public var end: String?
  public var timezone: String?
  public var location: String?
  public var link: String?
  public var description: String?

  public init(title: String? = nil, start: String? = nil, end: String? = nil, timezone: String? = nil,
              location: String? = nil, link: String? = nil, description: String? = nil) {
    self.title = title; self.start = start; self.end = end; self.timezone = timezone
    self.location = location; self.link = link; self.description = description
  }
}

/// The surrounding approval/outbox kind selects the fields relevant to the action.
public struct WhatsAppAction: Codable, Sendable, Equatable {
  public var name: String?
  public var group: String?
  public var groupName: String?
  public var ownerRole: String?
  public var members: [WhatsAppMember]?
  public var verifiedMembers: [WhatsAppMember]?
  public var member: WhatsAppMember?
  public var question: String?
  public var options: [String]?
  public var multiple: Bool?
  public var selectableCount: Int?
  public var messageId: String?
  public var title: String?
  public var start: String?
  public var end: String?
  public var timezone: String?
  public var location: String?
  public var link: String?
  public var description: String?
  public var poll: PollFields?
  public var event: EventFields?
  public var before: EventFields?
  public var after: EventFields?
  public var previous: EventFields?
  public var old: EventFields?
  public var new: EventFields?

  public var eventFields: EventFields {
    let requested = after ?? new ?? event ?? EventFields(title: title, start: start, end: end, timezone: timezone,
                                                          location: location, link: link, description: description)
    guard let previous = previousEvent else { return requested }
    return EventFields(title: requested.title ?? previous.title, start: requested.start ?? previous.start,
                       end: requested.end ?? previous.end, timezone: requested.timezone ?? previous.timezone,
                       location: requested.location ?? previous.location, link: requested.link ?? previous.link,
                       description: requested.description ?? previous.description)
  }
  public var previousEvent: EventFields? { before ?? previous ?? old }
  public var pollFields: PollFields {
    poll ?? PollFields(question: question, options: options, multiple: multiple, selectableCount: selectableCount)
  }
}

public struct PollFields: Codable, Sendable, Equatable {
  public var question: String?
  public var options: [String]?
  public var multiple: Bool?
  public var selectableCount: Int?
}

public struct PollRead: Codable, Sendable, Equatable {
  public var type: String?
  public var messageId: String?
  public var chat: String?
  public var question: String
  public var multiple: Bool?
  public var selectableCount: Int?
  public var options: [Option]
  public var totalVoters: Int?
  public var votersAvailable: Bool?
  public var countsComplete: Bool?
  public var note: String?

  public struct Option: Codable, Sendable, Equatable {
    public var name: String
    public var votes: Int?
    public var voters: [WhatsAppMember]?
  }
}

public struct EventRead: Codable, Sendable, Equatable {
  public var type: String?
  public var messageId: String?
  public var chat: String?
  public var title: String
  public var start: String
  public var end: String?
  public var timezone: String?
  public var timezoneSource: String?
  public var location: String?
  public var link: String?
  public var description: String?
  public var canceled: Bool?
  public var rsvps: RSVPs?
  public var rsvpsAvailable: Bool?
  public var note: String?

  public var fields: EventFields {
    EventFields(title: title, start: start, end: end, timezone: timezone, location: location, link: link, description: description)
  }

  public struct RSVPs: Codable, Sendable, Equatable {
    public var going: [WhatsAppMember]?
    public var notGoing: [WhatsAppMember]?
    public var maybe: [WhatsAppMember]?
  }
}

public struct GroupMembersResponse: Codable, Sendable, Equatable {
  public var group: Group
  public var source: String?
  public var fetchedAt: String?
  /// The engine reports `source` inside `group` (contract §2); older shapes put it at the top level.
  public var membersSource: String? { group.source ?? source }

  public struct Group: Codable, Sendable, Equatable {
    public var id: String
    public var name: String
    public var ownerRole: String?
    public var memberCount: Int?
    public var members: [WhatsAppMember]
    public var source: String?
    public var fetchedAt: String?
  }
}

public struct OwnerAuthorization: Codable, Sendable, Equatable {
  public var accepted: Bool?
  public var reason: String?
  public var optinId: String?
  public var kid: String?
  public var verifiedAt: String?
  public var label: String?
}

public struct FirstContactOptin: Codable, Identifiable, Sendable, Equatable {
  public var id: String
  public var agentId: String
  public var accountJid: String
  public var keyId: String
  public var publicKey: String?
  public var label: String?
  public var createdAt: String
  public var revokedAt: String?

  public var displayLabel: String { label.flatMap { $0.isEmpty ? nil : $0 } ?? keyId }
}

public struct FirstContactOptinsResponse: Codable, Sendable {
  public var optins: [FirstContactOptin]
  public var accountJid: String?

  public init(optins: [FirstContactOptin], accountJid: String? = nil) {
    self.optins = optins
    self.accountJid = accountJid
  }

  public init(from decoder: Decoder) throws {
    if let values = try? decoder.singleValueContainer().decode([FirstContactOptin].self) {
      self.init(optins: values)
    } else {
      let c = try decoder.container(keyedBy: CodingKeys.self)
      self.init(optins: try c.decode([FirstContactOptin].self, forKey: .optins),
                accountJid: try c.decodeIfPresent(String.self, forKey: .accountJid))
    }
  }
}

public struct NewFirstContactOptin: Codable, Sendable {
  public var agentId: String
  public var keyId: String
  public var publicKey: String
  public var label: String?

  public init(agentId: String, keyId: String, publicKey: String, label: String?) {
    self.agentId = agentId; self.keyId = keyId; self.publicKey = publicKey; self.label = label
  }
}

public struct OutboxItem: Codable, Identifiable, Sendable, Equatable {
  public var id: String
  public var kind: String
  public var lifecycle: SendLifecycle
  public var agentId: String
  public var agentName: String?
  public var chatJid: String?
  public var chatName: String?
  public var summary: String?
  public var createdAt: String?
  public var expiresAt: String?
  public var updatedAt: String?
  public var failure: SendFailure?
  public var approvalId: String?
  public var approval: ApprovalLocator?
  public var firstContact: Bool?
  public var firstContactPerson: ContactPerson?
  public var ownerAuthorization: OwnerAuthorization?
  public var action: WhatsAppAction?
  public var memberResults: [WhatsAppMember]?
  public var deduplicated: Bool?
  public var canceledBy: String?

  public init(id: String, kind: String, lifecycle: SendLifecycle, agentId: String) {
    self.id = id; self.kind = kind; self.lifecycle = lifecycle; self.agentId = agentId
  }

  public var approvalID: String? { approvalId ?? approval?.id }
}

public struct OutboxResponse: Codable, Sendable {
  public var items: [OutboxItem]
}

public struct OutboxCounts: Codable, Sendable, Equatable {
  public var pendingApproval: Int
  public var failed24h: Int?
  public var expired24h: Int?

  private enum CodingKeys: String, CodingKey {
    case pendingApproval
    // Foundation capitalizes the letter in the second component of "failed_24h".
    case failed24h = "failed24H", expired24h = "expired24H"
    case failedWire = "failed_24h", expiredWire = "expired_24h"
  }

  public init(pendingApproval: Int, failed24h: Int? = nil, expired24h: Int? = nil) {
    self.pendingApproval = pendingApproval
    self.failed24h = failed24h
    self.expired24h = expired24h
  }

  public init(from decoder: Decoder) throws {
    let c = try decoder.container(keyedBy: CodingKeys.self)
    pendingApproval = try c.decode(Int.self, forKey: .pendingApproval)
    failed24h = try c.decodeIfPresent(Int.self, forKey: .failed24h) ?? c.decodeIfPresent(Int.self, forKey: .failedWire)
    expired24h = try c.decodeIfPresent(Int.self, forKey: .expired24h) ?? c.decodeIfPresent(Int.self, forKey: .expiredWire)
  }

  public func encode(to encoder: Encoder) throws {
    var c = encoder.container(keyedBy: CodingKeys.self)
    try c.encode(pendingApproval, forKey: .pendingApproval)
    try c.encodeIfPresent(failed24h, forKey: .failedWire)
    try c.encodeIfPresent(expired24h, forKey: .expiredWire)
  }
}

/// Additive MCP send/send_status fields. Legacy fields retain their original values.
public struct SendDraftStatus: Codable, Sendable, Equatable {
  public var id: String?
  public var draftId: String?
  public var kind: String?
  public var state: String?
  public var status: String?
  public var lifecycle: SendLifecycle?
  public var failure: SendFailure?
  public var approval: ApprovalLocator?
  public var action: WhatsAppAction?
  public var verifiedMembers: [WhatsAppMember]?
  public var memberResults: [WhatsAppMember]?
  public var deduplicated: Bool?
  public var firstContact: Bool?
  public var confirmedVia: String?
  public var ownerAuthorization: OwnerAuthorization?
}

public extension Backend {
  func outbox(lifecycles: [SendLifecycle] = []) async throws -> [OutboxItem] {
    let filter = lifecycles.map(\.rawValue).joined(separator: ",")
    return try await get("/v1/outbox?limit=50" + (filter.isEmpty ? "" : "&lifecycle=" + filter), as: OutboxResponse.self).items
  }

  func outboxCounts() async throws -> OutboxCounts {
    try await get("/v1/outbox/counts")
  }

  func cancelOutbox(id: String) async throws -> OutboxItem {
    let path = try "/v1/outbox/\(Self.waPathSegment(id))/cancel"
    return try Wire.decode(OutboxItem.self, from: await request(path, method: "POST", body: nil), route: path)
  }

  func approval(id: String) async throws -> Approval {
    try await get("/v1/approvals/\(Self.waPathSegment(id))")
  }

  func decideApproval(id: String, approve: Bool, text: String?) async throws -> Approval? {
    let path = try "/v1/approvals/\(Self.waPathSegment(id))/\(approve ? "approve" : "deny")"
    let body = try Wire.data(text.map { ["text": $0] } ?? [:])
    let result = try await request(path, method: "POST", body: body)
    return try? Wire.decode(Approval.self, from: result, route: path)
  }

  func groupMembers(id: String) async throws -> GroupMembersResponse {
    try await get("/v1/groups/\(Self.waPathSegment(id))/members")
  }

  func firstContactOptins() async throws -> FirstContactOptinsResponse {
    try await get("/v1/first-contact/optins")
  }

  func createFirstContactOptin(_ input: NewFirstContactOptin) async throws {
    try await post("/v1/first-contact/optins", input)
  }

  func revokeFirstContactOptin(id: String) async throws {
    try await post("/v1/first-contact/optins/\(Self.waPathSegment(id))/revoke")
  }

  private static func waPathSegment(_ id: String) throws -> String {
    let allowed = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "-._~@"))
    guard !id.isEmpty, id != ".", id != "..", let encoded = id.addingPercentEncoding(withAllowedCharacters: allowed) else {
      throw BackendError.invalidResponse
    }
    return encoded
  }
}
