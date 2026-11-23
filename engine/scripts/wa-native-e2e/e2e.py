"""Process-level end-to-end check of the WhatsApp-native features.

Runs against a demo engine (fake WhatsApp client, invented data, throwaway home)
on 127.0.0.1:18850. Prints PASS/FAIL per step; never prints tokens or keys.

    cd engine && go build -o /tmp/x/limmr-engine ./cmd/limmr-engine
    go build -o scripts/wa-native-e2e/signer/signer scripts/wa-native-e2e/signer/main.go
    H=$(mktemp -d); /tmp/x/limmr-engine --demo --home $H --port 18850 --remote-port 18851 < /dev/null &
    LIMMR_E2E_HOME=$H python3 -I scripts/wa-native-e2e/e2e.py
"""
import hashlib, json, os, subprocess, sys, urllib.request, urllib.error

BASE = "http://127.0.0.1:18850"
HERE = os.path.dirname(os.path.abspath(__file__))
HOME_DIR = os.environ.get("LIMMR_E2E_HOME", os.path.join(HERE, "home"))
CONTROL = open(os.path.join(HOME_DIR, "control-token")).read().strip()
EPOCH = 1792238400  # demo clock: 2026-10-17T12:00:00Z
DM = lambda i: "1555010%04d@s.whatsapp.net" % i
GROUP = lambda i: "120363000%03d@g.us" % i
results = []


def http(method, path, body=None, token=CONTROL):
    req = urllib.request.Request(BASE + path, method=method, data=None if body is None else json.dumps(body).encode())
    req.add_header("Authorization", "Bearer " + token)
    req.add_header("Content-Type", "application/json")
    req.add_header("Accept", "application/json, text/event-stream")
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            return r.status, json.loads(r.read() or b"null")
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw)
        except Exception:
            return e.code, raw.decode()


def check(name, ok, detail=""):
    ok = bool(ok); results.append(ok)
    print(("PASS " if ok else "FAIL ") + name + ("" if ok and not name.endswith("send") and "refused" not in name and "rejected" not in name and "no MCP" not in name else "  -> " + str(detail)[:220]))


# Agent with a real per-agent token, own preset.
_, out = http("POST", "/v1/agents", {"name": "E2E Assistant", "kind": "custom", "transport": "local"})
agent, AGENT = out["agent"], out["token"]
http("POST", "/v1/agents/%s/preset" % agent["id"], {"preset": "own"})
rpc_id = [0]


def mcp(tool, args):
    rpc_id[0] += 1
    status, out = http("POST", "/mcp", {"jsonrpc": "2.0", "id": rpc_id[0], "method": "tools/call", "params": {"name": tool, "arguments": args}}, AGENT)
    res = out.get("result", {}) if isinstance(out, dict) else {}
    text = "".join(c.get("text", "") for c in res.get("content", []))
    if res.get("isError"):
        return False, text
    data = (res.get("structuredContent") or {}).get("data")
    return True, data if data is not None else text


def approve(id):
    return http("POST", "/v1/approvals/%s/approve" % id, {})


def deny(id):
    return http("POST", "/v1/approvals/%s/deny" % id, {})


ok, who = mcp("whoami", {})
check("whoami over MCP with agent token", ok, who)

# Groups -------------------------------------------------------------------
ok, info = mcp("group", {"action": "info", "group": GROUP(1)})
check("group info returns members with roles", ok and info["group"]["owner_role"] == "admin" and all(m.get("role") for m in info["group"]["members"]), info)

ok, bad = mcp("group", {"action": "create", "name": "E2E Club", "members": ["person-04", "+1 555 0199 999"]})
check("create with a number not on WhatsApp is refused, nothing queued", not ok and "not_on_whatsapp" in str(bad), bad)

ok, d = mcp("group", {"action": "create", "name": "E2E Club", "members": ["person-04", "person-12"]})
check("create with verified members waits for approval", ok and d.get("lifecycle") == "pending_approval" and d.get("approval", {}).get("url", "").startswith("limmr://approvals/"), d)
status, ap = approve(d["approval"]["id"])
results_by = {m.get("person_id"): m.get("status") for m in (ap.get("member_results") or [])} if isinstance(ap, dict) else {}
check("approved create: Maya added, Robin needs a private invite", status == 200 and results_by.get("person-04") == "added" and results_by.get("person-12") == "invite_required", ap)
new_group = (ap.get("action") or {}).get("group") or ap.get("chat_jid") if isinstance(ap, dict) else None

ok, inv = mcp("group", {"action": "invite", "group": new_group, "member": "person-12"})
check("private invite is a separate pending action", ok and inv.get("kind") == "group_invite" and inv.get("lifecycle") == "pending_approval", inv)
if ok:
    status, dn = deny(inv["approval"]["id"])
    check("denied invite ends as denied", status == 200 and dn.get("lifecycle") == "denied", dn)

ok, add = mcp("group", {"action": "add", "group": GROUP(1), "members": ["person-02"]})
if ok:
    status, ap = approve(add["approval"]["id"])
    st = [m.get("status") for m in ap.get("member_results") or []]
check("adding an existing member reports already_member", ok and st == ["already_member"], add if not ok else ap)

ok, na = mcp("group", {"action": "add", "group": GROUP(2), "members": ["person-03"]})
check("add where the owner is not admin is refused (not_admin)", not ok and "not_admin" in str(na), na)

ok, wild = mcp("group", {"action": "remove", "group": GROUP(1), "members": ["everyone"]})
check("remove needs explicitly named members (no wildcard)", not ok, wild)

# Polls ---------------------------------------------------------------------
ok, poll = mcp("send", {"recipient": GROUP(1), "poll": {"question": "Which day?", "options": ["Friday", "Saturday"], "multiple": True}, "owner_instruction": "Send a poll asking which day"})
if ok and poll.get("lifecycle") == "pending_approval":
    _, poll = approve(poll["approval"]["id"])
check("native poll is delivered", ok and poll.get("lifecycle") == "sent" and poll.get("message_id"), poll)
if ok and poll.get("message_id"):
    ok2, pr = mcp("get", {"id": poll["message_id"], "chat": GROUP(1)})
    p = pr.get("poll", pr) if isinstance(pr, dict) else {}
    check("poll reads back with options and counts", ok2 and [o.get("name") for o in p.get("options", [])] == ["Friday", "Saturday"] and p.get("multiple") is True, pr)

ok, badpoll = mcp("send", {"recipient": GROUP(1), "poll": {"question": "Q", "options": ["Only one"], "multiple": False}})
check("poll with one option is rejected", not ok, badpoll)

# Events --------------------------------------------------------------------
ev = {"title": "Studio night", "start": "2026-11-28T18:00:00+05:30", "end": "2026-11-28T20:00:00+05:30", "timezone": "Asia/Kolkata", "location": "Room 204", "link": "https://example.com/studio", "description": "Bring sketches."}
ok, e = mcp("send", {"recipient": GROUP(1), "event": ev, "owner_instruction": "Create the studio night event"})
if ok and e.get("lifecycle") == "pending_approval":
    _, e = approve(e["approval"]["id"])
check("native event is delivered", ok and e.get("lifecycle") == "sent", e)
if ok and e.get("message_id"):
    ok2, er = mcp("get", {"id": e["message_id"], "chat": GROUP(1)})
    x = er.get("event", er) if isinstance(er, dict) else {}
    check("event reads back with title, timezone, place, link", ok2 and x.get("title") == "Studio night" and x.get("timezone") == "Asia/Kolkata" and x.get("location") == "Room 204" and "rsvps" in x, er)
    ok3, c = mcp("send", {"recipient": GROUP(1), "event_cancel": {"message_id": e["message_id"]}, "owner_instruction": "Cancel studio night"})
    check("event cancel always waits for approval, card names the event", ok3 and c.get("lifecycle") == "pending_approval" and (c.get("action") or {}).get("before", {}).get("title") == "Studio night", c)
    if ok3:
        approve(c["approval"]["id"])
        _, er2 = mcp("get", {"id": e["message_id"], "chat": GROUP(1)})
        x2 = er2.get("event", er2) if isinstance(er2, dict) else {}
        check("approved cancel marks the event canceled", x2.get("canceled") is True, er2)

ok, badev = mcp("send", {"recipient": GROUP(1), "event": {"title": "No zone", "start": "2026-11-28T18:00:00Z"}})
check("event without a timezone is rejected", not ok, badev)

# Lifecycle: dedup, cancel, approval after cancel ----------------------------
args = {"recipient": GROUP(1), "text": "E2E dedup check", "queue_for_approval": True}
ok, a1 = mcp("send", args)
ok2, a2 = mcp("send", args)
check("a retried identical send is deduplicated", ok and ok2 and a2.get("deduplicated") is True and a2.get("draft_id", a2.get("id")) == a1.get("draft_id", a1.get("id")), [a1, a2])
ok, cz = mcp("send", {"cancel": a1.get("draft_id", a1.get("id"))})
check("agent cancels its pending send", ok and cz.get("lifecycle") == "canceled", cz)
status, late = approve(a1["approval"]["id"])
check("approving a canceled send is refused (409)", status == 409, [status, late])
status, out = http("GET", "/v1/outbox?lifecycle=canceled,sent,denied,pending_approval&limit=50")
lifes = {i["lifecycle"] for i in out.get("items", [])} if isinstance(out, dict) else set()
check("outbox lists sent, canceled, denied items", {"sent", "canceled", "denied"} <= lifes, out)
status, counts = http("GET", "/v1/outbox/counts")
check("outbox counts respond", status == 200 and "pending_approval" in counts, counts)

# First contact ---------------------------------------------------------------
signer = os.path.join(HERE, "signer", "signer")
keydir = os.path.join(HOME_DIR, "e2e-keys"); os.makedirs(keydir, exist_ok=True)
pub = subprocess.run([signer, "keygen", keydir], capture_output=True, text=True).stdout
status, opt = http("POST", "/v1/first-contact/optins", {"agent_id": agent["id"], "key_id": "e2e-laptop", "public_key": pub, "label": "E2E laptop"})
check("owner registers an opt-in key from the Mac", status == 200 and opt.get("account_jid") == DM(1), opt)
status, lst = http("GET", "/v1/first-contact/optins")
check("opt-in list reports the linked account", lst.get("account_jid") == DM(1), lst)
ok, mcp_opt = mcp("first_contact_optin", {"agent_id": agent["id"]})
check("no MCP route can create an opt-in", not ok, mcp_opt)

NEW = "15550177321@s.whatsapp.net"
text = "Hi, this is Alex. Saw your note about the sketch club."


def token(**over):
    p = {"v": 1, "kid": "e2e-laptop", "agent_id": agent["id"], "account": DM(1), "recipient": NEW, "kind": "message",
         "text_sha256": hashlib.sha256(text.encode()).hexdigest(), "nonce": os.urandom(12).hex(), "iat": EPOCH, "exp": EPOCH + 300}
    p.update(over)
    return subprocess.run([signer, "sign", keydir], input=json.dumps(p), capture_output=True, text=True).stdout


ok, q = mcp("send", {"recipient": "+1 555 0177 321", "text": text, "owner_instruction": "Message +1 555 0177 321 about the sketch club"})
check("own quote alone no longer skips approval for a first contact", ok and q.get("lifecycle") == "pending_approval", q)
if ok:
    mcp("send", {"cancel": q.get("draft_id", q.get("id"))})

good = token()
ok, fc = mcp("send", {"recipient": "+1 555 0177 321", "text": text, "owner_authorization": good})
check("valid owner authorization sends with no Limmr approval", ok and fc.get("lifecycle") == "sent" and (fc.get("owner_authorization") or {}).get("accepted") is True, fc)
ok, rp = mcp("send", {"recipient": "+1 555 0177 321", "text": text, "owner_authorization": good, "allow_repeat": True})
check("replayed token does not send", not (ok and rp.get("lifecycle") == "sent"), rp)
ok, wt = mcp("send", {"recipient": "+1 555 0177 999", "text": text, "owner_authorization": token(recipient="15550177999@s.whatsapp.net", text_sha256=hashlib.sha256(b"other").hexdigest())})
check("token for different text does not send", not (ok and wt.get("lifecycle") == "sent"), wt)
http("POST", "/v1/first-contact/optins/%s/revoke" % opt["id"], {})
ok, rv = mcp("send", {"recipient": "+1 555 0177 444", "text": text, "owner_authorization": token(recipient="15550177444@s.whatsapp.net")})
check("revoked opt-in does not send", not (ok and rv.get("lifecycle") == "sent"), rv)
status, acts = http("GET", "/v1/activity?limit=200")
kinds = {a.get("kind") for a in (acts.get("activity") or acts.get("items") or [])} if isinstance(acts, dict) else set()
check("audit trail records opt-in and authorization outcomes", {"first_contact_optin_created", "first_contact_optin_revoked", "owner_authorization_accepted", "owner_authorization_rejected"} <= kinds, sorted(k for k in kinds if k))

print("\n%d/%d passed" % (sum(results), len(results)))
sys.exit(0 if all(results) else 1)
