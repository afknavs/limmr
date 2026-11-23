import LimmrKit
import SwiftUI

struct WhatsAppActionSummary: View {
  let kind: String
  let action: WhatsAppAction?
  let chatName: String
  var verifiedMembers: [WhatsAppMember]?
  var results: [WhatsAppMember]?

  var body: some View {
    VStack(alignment: .leading, spacing: 8) {
      if WANativePresentation.isNative(kind) {
        Text(WANativePresentation.title(kind: kind, action: action, chatName: chatName))
          .font(LimmrTheme.TypeScale.card)
          .foregroundStyle(kind == "event_cancel" ? LimmrTheme.needsYou : LimmrTheme.ink)
      }
      if let action {
        switch kind {
        case "group_create", "group_add", "group_remove":
          if let role = action.ownerRole {
            Text("Your role · \(WANativePresentation.role(role))").foregroundStyle(LimmrTheme.ink2)
          }
          ForEach(Array((verifiedMembers ?? action.verifiedMembers ?? action.members ?? []).enumerated()), id: \.offset) { _, member in
            HStack(spacing: 8) {
              Text(member.displayName)
              if let phone = member.phoneMasked, phone != member.displayName { Text(phone).foregroundStyle(LimmrTheme.ink2) }
            }
          }
        case "poll":
          let poll = action.pollFields
          if let question = poll.question { Text(question).font(LimmrTheme.TypeScale.section) }
          if let line = WANativePresentation.choices(multiple: poll.multiple, selectableCount: poll.selectableCount) {
            Text(line).foregroundStyle(LimmrTheme.ink2)
          }
          ForEach(Array((poll.options ?? []).enumerated()), id: \.offset) { index, option in
            Text("\(index + 1). \(option)")
          }
        case "event_update":
          if let previous = action.previousEvent {
            ViewThatFits(in: .horizontal) {
              HStack(alignment: .top, spacing: 12) {
                version("Before", event: previous)
                Image(systemName: "arrow.right").accessibilityHidden(true)
                version("After", event: action.eventFields)
              }
              VStack(alignment: .leading, spacing: 12) {
                version("Before", event: previous)
                version("After", event: action.eventFields)
              }
            }
          } else {
            Text("Previous event details are unavailable.").foregroundStyle(LimmrTheme.ink2)
            version("Requested changes", event: action.eventFields)
          }
        case "event", "event_cancel":
          EventFieldsView(fields: action.eventFields)
        default: EmptyView()
        }
      } else if WANativePresentation.isNative(kind) {
        Text("Details are unavailable for this request.").foregroundStyle(LimmrTheme.ink2)
      }
      if let results, !results.isEmpty {
        Text("Member results").font(LimmrTheme.TypeScale.section)
        ForEach(Array(results.enumerated()), id: \.offset) { _, member in
          Text("\(member.displayName) · \(WANativePresentation.memberStatus(member.status ?? ""))")
          if let detail = member.detail, !detail.isEmpty { Text(detail).foregroundStyle(LimmrTheme.ink2) }
        }
      }
    }
    .font(LimmrTheme.TypeScale.body)
  }

  private func version(_ label: String, event: EventFields) -> some View {
    VStack(alignment: .leading, spacing: 4) {
      Text(label).font(LimmrTheme.TypeScale.meta).foregroundStyle(LimmrTheme.ink2)
      EventFieldsView(fields: event)
    }
  }
}

private struct EventFieldsView: View {
  let fields: EventFields
  var body: some View {
    VStack(alignment: .leading, spacing: 4) {
      if let title = fields.title { Text(title).font(LimmrTheme.TypeScale.section) }
      ForEach(WANativePresentation.eventTimes(fields), id: \.self) { Text($0) }
      if let location = fields.location, !location.isEmpty { Label(location, systemImage: "mappin") }
      if let link = fields.link, let url = URL(string: link), url.scheme == "https", url.host != nil {
        Link(destination: url) { Label(link, systemImage: "link") }
      }
      if let description = fields.description, !description.isEmpty {
        Text(description).foregroundStyle(LimmrTheme.ink2).textSelection(.enabled)
      }
    }.fixedSize(horizontal: false, vertical: true)
  }
}

struct WhatsAppMessageContent: View {
  let message: Message
  var body: some View {
    if let poll = message.poll { PollResultsView(poll: poll) }
    else if let event = message.event { WhatsAppEventView(event: event) }
    else { Text(message.displayText).font(.callout).textSelection(.enabled) }
  }
}

struct PollResultsView: View {
  let poll: PollRead
  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      Text(poll.question).font(LimmrTheme.TypeScale.card)
      if let mode = WANativePresentation.choices(multiple: poll.multiple, selectableCount: poll.selectableCount) {
        Text(mode).foregroundStyle(LimmrTheme.ink2)
      }
      ForEach(Array(poll.options.enumerated()), id: \.offset) { _, option in
        VStack(alignment: .leading, spacing: 4) {
          HStack {
            Text(option.name).font(LimmrTheme.TypeScale.section)
            Spacer()
            if poll.votersAvailable != false, let votes = option.votes {
              Text(votes == 1 ? "1 vote" : "\(votes) votes").monospacedDigit()
            }
          }
          if poll.votersAvailable != false, let voters = option.voters, !voters.isEmpty {
            Text(voters.map(\.displayName).joined(separator: ", ")).foregroundStyle(LimmrTheme.ink2)
          }
        }
        Divider()
      }
      if poll.votersAvailable != false, let total = poll.totalVoters {
        Text(total == 1 ? "1 voter" : "\(total) voters")
      }
      if let note = poll.note { Text(note).foregroundStyle(LimmrTheme.ink2) }
      else if poll.votersAvailable == false { Text("Votes are unavailable for this poll.").foregroundStyle(LimmrTheme.ink2) }
      else if poll.countsComplete == false {
        Text("Votes cast before this Mac was linked aren’t visible.").foregroundStyle(LimmrTheme.ink2)
      }
    }.font(LimmrTheme.TypeScale.body).padding(16).n1Card()
  }
}

struct WhatsAppEventView: View {
  let event: EventRead
  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      if event.canceled == true { Text("Event canceled").foregroundStyle(LimmrTheme.needsYou) }
      EventFieldsView(fields: event.fields)
      if event.rsvpsAvailable != false, let rsvps = event.rsvps {
        Text("RSVPs").font(LimmrTheme.TypeScale.section)
        response("Going", rsvps.going)
        response("Maybe", rsvps.maybe)
        response("Not going", rsvps.notGoing)
      } else if event.rsvpsAvailable == false && event.note == nil {
        Text("RSVPs are unavailable.").foregroundStyle(LimmrTheme.ink2)
      }
      if let note = event.note { Text(note).foregroundStyle(LimmrTheme.ink2) }
    }.font(LimmrTheme.TypeScale.body).frame(maxWidth: .infinity, alignment: .leading).padding(16).n1Card()
  }

  private func response(_ title: String, _ members: [WhatsAppMember]?) -> some View {
    HStack(alignment: .firstTextBaseline, spacing: 8) {
      Text(title).font(LimmrTheme.TypeScale.section)
      if let members {
        Text(members.isEmpty ? "No responses" : members.map(\.displayName).joined(separator: ", ")).foregroundStyle(LimmrTheme.ink2)
      }
    }
  }
}

struct WhatsAppGroupMembersView: View {
  @Bindable var store: AppStore
  let data: GroupMembersResponse

  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      BlockHeading(title: "Members")
      if let role = data.group.ownerRole {
        Text("Your role · \(WANativePresentation.role(role))").foregroundStyle(LimmrTheme.ink2)
      }
      if data.membersSource == "stored" {
        Text("From the last saved group membership").foregroundStyle(LimmrTheme.ink2)
      }
      ForEach(Array(data.group.members.enumerated()), id: \.offset) { _, member in
        if let id = member.personId {
          Button { store.openPeopleRoute(.person(id)) } label: { memberRow(member) }.peopleQuietButton()
        } else { memberRow(member) }
      }
    }
  }

  private func memberRow(_ member: WhatsAppMember) -> some View {
    HStack(spacing: 12) {
      Text(member.displayName).font(LimmrTheme.TypeScale.section)
      if let phone = member.phoneMasked, phone != member.displayName { Text(phone).foregroundStyle(LimmrTheme.ink2) }
      Spacer()
      if let role = member.role {
        Text(WANativePresentation.role(role)).foregroundStyle(LimmrTheme.ink2)
      }
    }.padding(12).n1Card().contentShape(Rectangle())
  }
}
