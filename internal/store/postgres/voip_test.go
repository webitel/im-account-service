package postgres

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/webitel/im-account-service/internal/model"
	"github.com/webitel/im-account-service/internal/store"
	voippb "github.com/webitel/im-account-service/proto/gen/im/service/voip/v1"
)

// Well-known IM Contact types (issuer protocols).
const (
	ContactTypeBot = "bot"
)

func TestVoipContactRow_Contact(t *testing.T) {
	id := uuid.MustParse("019fcc4c-b239-7cbc-a57a-1c60ee13cad4")
	aor := model.VoipUserId(id.String())
	base := voipContactRow{Dc: 1, Realm: "demo.webitel.com", Id: id, Name: "Name", Username: "username"}
	base.allowCall() // call policy ; see TestVoipContactRow_CallPolicy

	with := func(fn func(*voipContactRow)) *voipContactRow {
		rec := base
		fn(&rec)
		return &rec
	}

	for _, tc := range []struct {
		name  string
		rec   *voipContactRow
		id    string
		code  int32 // zero - OK
		check func(t *testing.T, c *voippb.Contact)
		// reason is derived from the [code] ; see codeReason
	}{
		{"webitel", with(func(e *voipContactRow) {
			e.Iss, e.UserId, e.UserFound, e.UserExtension, e.UserContactId = model.IssuerWebitel, 7, true, "1000", 9
			e.PushOriginate = true
		}), "1000", 0, func(t *testing.T, c *voippb.Contact) {
			w := c.GetWebitel()
			if w.GetUserId() != 7 || w.GetContactId() != 9 || w.GetId() != id.String() || !w.GetPushOriginate() {
				t.Errorf("webitel identity: %v", w)
			}
		}},
		{"webitel dnd", with(func(e *voipContactRow) {
			e.Iss, e.UserFound, e.UserExtension, e.UserDND = model.IssuerWebitel, true, "1000", true
		}), "1000", model.SipStatusTemporarilyUnavailable, nil},
		{"webitel no ext", with(func(e *voipContactRow) {
			e.Iss, e.UserFound = model.IssuerWebitel, true
		}), "", model.SipStatusNotFound, nil},
		{"webitel deleted", with(func(e *voipContactRow) {
			e.Iss, e.UserFound, e.UserExtension, e.UserDeleted = model.IssuerWebitel, true, "1000", true
		}), "1000", model.SipStatusNotFound, nil},
		{"webitel not found", with(func(e *voipContactRow) {
			e.Iss = model.IssuerWebitel
		}), "", model.SipStatusNotFound, nil},
		{"bot", with(func(e *voipContactRow) {
			e.Type, e.IsBot, e.BotVoipId, e.BotVoipFound = ContactTypeBot, true, 5, true
		}), aor, 0, func(t *testing.T, c *voippb.Contact) {
			b := c.GetBot()
			if b.GetVoipFlowId() != 5 || b.GetDoNotCall() || b.GetId() != id.String() {
				t.Errorf("bot identity: %v", b)
			}
		}},
		{"bot no voip", with(func(e *voipContactRow) {
			e.Type, e.IsBot = ContactTypeBot, true
		}), aor, model.SipStatusDecline, func(t *testing.T, c *voippb.Contact) {
			if !c.GetBot().GetDoNotCall() {
				t.Error("bot: want do_not_call")
			}
		}},
		{"bot voip not found", with(func(e *voipContactRow) {
			e.Type, e.IsBot, e.BotVoipId = ContactTypeBot, true, 5
		}), aor, model.SipStatusNotFound, nil},
		{"bot chat flow ignored", with(func(e *voipContactRow) {
			// chat flow schema (contact.subject_id) is NOT validated ; calls only
			e.Type, e.IsBot, e.Sub, e.BotVoipId, e.BotVoipFound = ContactTypeBot, true, "not-a-flow", 5, true
		}), aor, 0, nil},
		{"user", with(func(e *voipContactRow) {
			e.Type, e.Iss, e.Sub = "custom_app", "iss", "sub"
			e.PushOriginate = true
		}), aor, 0, func(t *testing.T, c *voippb.Contact) {
			u := c.GetUser()
			if u.GetIss() != "iss" || u.GetSub() != "sub" || u.GetId() != id.String() || u.GetDoNotCall() || !u.GetPushOriginate() {
				t.Errorf("user identity: %v", u)
			}
		}},
		{"gate", with(func(e *voipContactRow) {
			e.Type = "telegram_bot"
		}), aor, model.SipStatusDecline, nil},
		{"name fallback", with(func(e *voipContactRow) {
			e.Type, e.Name = "custom_app", ""
		}), aor, 0, func(t *testing.T, c *voippb.Contact) {
			if c.GetName() != "username" {
				t.Errorf("name = %q", c.GetName())
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.rec.contact()
			if c.GetDc() != 1 || c.GetRealm() != "demo.webitel.com" {
				t.Errorf("dc/realm = %d/%q", c.GetDc(), c.GetRealm())
			}
			if c.GetId() != tc.id {
				t.Errorf("id = %q, want %q", c.GetId(), tc.id)
			}
			checkDecline(t, c, tc.code, availReason(tc.name, tc.code))
			if tc.check != nil {
				tc.check(t, c)
			}
		})
	}
}

func TestVoipContactRow_Contact_IsBotOnly(t *testing.T) {
	// [is_bot] is the ONLY source of truth ; type "bot" is just a Contact
	rec := &voipContactRow{Id: uuid.New(), Type: ContactTypeBot, Iss: "bot"}
	rec.allowCall()
	c := rec.contact()
	if c.GetUser() == nil || c.GetStatus() != nil {
		t.Errorf("type=bot, is_bot=false: want user OK ; got %v", c)
	}
}

func TestVoipContactRow_Contact_WebitelByIssuer(t *testing.T) {
	// [webitel] user is resolved by the Contact issuer, NOT by its (friendly) type
	rec := &voipContactRow{Id: uuid.New(), Iss: "https://example.com", Type: "webitel"}
	rec.allowCall()
	if c := rec.contact(); c.GetUser() == nil || c.GetStatus() != nil {
		t.Errorf("iss!=webitel, type=webitel: want user OK ; got %v", c)
	}
	rec = &voipContactRow{Id: uuid.New(), Iss: model.IssuerWebitel, Type: "internal", UserFound: true, UserExtension: "1000"}
	if c := rec.contact(); c.GetWebitel() == nil || c.GetId() != "1000" {
		t.Errorf("iss=webitel, type=internal: want webitel ; got %v", c)
	}
}

// allowCall sets the [from] caller party allowed to call: IM user's alive session with a direct chat.
func (e *voipContactRow) allowCall() {
	e.CallerUnset, e.CallerSession, e.CallerFound, e.CallerAlive = false, true, true, true
	e.CallerSelf, e.CallerIsBot, e.CallerIss, e.DirectChat = false, false, "https://example.com", true
}

// byContact sets the [from] caller party requested by the contact, NOT the session.
func byContact(e *voipContactRow) {
	e.CallerSession, e.CallerAlive = false, false
}

func TestVoipContactRow_CallPolicy(t *testing.T) {
	// callee: available IM user -or- bot ; NO decline status, unless the call policy
	user := voipContactRow{Id: uuid.New(), Type: "custom_app", Iss: "iss"}
	bot := voipContactRow{Id: uuid.New(), Type: ContactTypeBot, IsBot: true, BotVoipId: 5, BotVoipFound: true}
	dnd := voipContactRow{Id: uuid.New(), Iss: model.IssuerWebitel, UserFound: true, UserExtension: "1000", UserDND: true}

	for _, tc := range []struct {
		name   string
		callee voipContactRow
		caller func(e *voipContactRow)
		code   int32              // zero - OK
		reason voippb.DeclineCode // NO_DECLINE - OK
		msg    string             // details ; status text
	}{
		{"user: direct chat", user, func(e *voipContactRow) {}, 0, voippb.DeclineCode_NO_DECLINE, ""},
		{"user: no direct chat", user, func(e *voipContactRow) { e.DirectChat = false }, model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_NOT_PERMITTED, "Not permitted to call this contact"},
		{"user: caller not found", user, func(e *voipContactRow) { e.CallerFound = false }, model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_UNAUTHENTICATED, "Caller not found"},
		{"user: session expired", user, func(e *voipContactRow) { e.CallerAlive = false }, model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_UNAUTHENTICATED, "Caller session expired"},
		{"user: session not found", user, func(e *voipContactRow) { e.CallerFound, e.CallerAlive = false, false }, model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_UNAUTHENTICATED, "Caller not found"},
		{"user: from user by contact", user, byContact, model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_UNAUTHENTICATED, "Caller session required"},
		{"user: from bot by contact", user, func(e *voipContactRow) { byContact(e); e.CallerIsBot = true }, 0, voippb.DeclineCode_NO_DECLINE, ""},
		{"user: from webitel by contact", user, func(e *voipContactRow) { byContact(e); e.CallerIss, e.DirectChat = model.IssuerWebitel, false }, 0, voippb.DeclineCode_NO_DECLINE, ""},
		{"bot: from bot by contact", bot, func(e *voipContactRow) { byContact(e); e.CallerIsBot = true }, model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_NOT_PERMITTED, "Bot to bot calls not allowed"},
		{"user: self, session expired", user, func(e *voipContactRow) { e.CallerSelf, e.CallerAlive = true, false }, model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_UNAUTHENTICATED, "Caller session expired"},
		{"user: caller unset", user, func(e *voipContactRow) { e.CallerUnset, e.CallerFound = true, false }, model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_UNAUTHENTICATED, "Caller required"},
		{"user: caller unset, webitel", user, func(e *voipContactRow) { e.CallerUnset, e.CallerFound, e.CallerIss = true, false, "" }, model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_UNAUTHENTICATED, "Caller required"},
		{"user: self", user, func(e *voipContactRow) { e.CallerSelf = true }, model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_NOT_PERMITTED, "Calling yourself is not supported"},
		{"bot: from user, direct chat", bot, func(e *voipContactRow) {}, 0, voippb.DeclineCode_NO_DECLINE, ""},
		{"bot: from user, no direct chat", bot, func(e *voipContactRow) { e.DirectChat = false }, model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_NOT_PERMITTED, "Not permitted to call this contact"},
		{"bot: from bot, direct chat", bot, func(e *voipContactRow) { e.CallerIsBot = true }, model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_NOT_PERMITTED, "Bot to bot calls not allowed"},
		{"user: from bot, direct chat", user, func(e *voipContactRow) { e.CallerIsBot = true }, 0, voippb.DeclineCode_NO_DECLINE, ""},
		{"user: from bot, no direct chat", user, func(e *voipContactRow) { e.CallerIsBot, e.DirectChat = true, false }, model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_NOT_PERMITTED, "Not permitted to call this contact"},
		{"user: from webitel, no direct chat", user, func(e *voipContactRow) { e.CallerIss, e.DirectChat = model.IssuerWebitel, false }, 0, voippb.DeclineCode_NO_DECLINE, ""},
		{"bot: from webitel, no direct chat", bot, func(e *voipContactRow) { e.CallerIss, e.DirectChat = model.IssuerWebitel, false }, 0, voippb.DeclineCode_NO_DECLINE, ""},
		{"user: from webitel-like issuer", user, func(e *voipContactRow) { e.CallerIss, e.DirectChat = "WEBITEL", false }, model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_NOT_PERMITTED, "Not permitted to call this contact"},
		// call policy prevails over the availability ; do NOT disclose (480) DND to the forbidden caller
		{"dnd: no direct chat", dnd, func(e *voipContactRow) { e.DirectChat = false }, model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_NOT_PERMITTED, "Not permitted to call this contact"},
		{"dnd: direct chat", dnd, func(e *voipContactRow) {}, model.SipStatusTemporarilyUnavailable, voippb.DeclineCode_DECLINE_TO_DO_NOT_DISTURB, "Do Not Disturb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := tc.callee
			rec.allowCall()
			tc.caller(&rec)
			c := rec.contact()
			checkDecline(t, c, tc.code, tc.reason)
			if msg := c.GetStatus().GetMessage(); msg != tc.msg {
				t.Errorf("status.message = %q ; want %q", msg, tc.msg)
			}
		})
	}
}

// checkDecline asserts the [status] and [decline] reason are set together, as wanted.
func checkDecline(t *testing.T, c *voippb.Contact, code int32, reason voippb.DeclineCode) {
	t.Helper()
	if c.GetStatus().GetCode() != code || c.GetDecline() != reason {
		t.Errorf("status = %v, decline = %v ; want code %d, decline %v", c.GetStatus(), c.GetDecline(), code, reason)
	}
	if (c.GetStatus() == nil) != (c.GetDecline() == voippb.DeclineCode_NO_DECLINE) {
		t.Errorf("status = %v, decline = %v ; must be set together", c.GetStatus(), c.GetDecline())
	}
}

// availReason is the wanted [decline] reason of the Contact availability test case.
func availReason(name string, code int32) voippb.DeclineCode {
	switch code {
	case 0:
		return voippb.DeclineCode_NO_DECLINE
	case model.SipStatusNotFound:
		return voippb.DeclineCode_DECLINE_TO_NO_ROUTE
	case model.SipStatusTemporarilyUnavailable:
		return voippb.DeclineCode_DECLINE_TO_DO_NOT_DISTURB
	case model.SipStatusDecline:
		return voippb.DeclineCode_DECLINE_TO_NOT_SUPPORTED
	}
	panic("unexpected code: " + name)
}

// unknownPeer is the [store.InputPeer] kind NOT supported by the store.
type unknownPeer struct{ store.InputPeerUser }

func TestVoipCallerOf(t *testing.T) {
	id := uuid.MustParse("019fcc4c-b239-7cbc-a57a-1c60ee13cad4")
	aor := model.VoipUserId(id.String())

	for _, tc := range []struct {
		name string
		from store.InputPeer
		want voipPeer
		fail bool
	}{
		{"unset", nil, voipPeer{}, false},
		{"session", store.InputPeerSessionId(id.String()), voipPeer{sessionId: id}, false},
		{"session spaces", store.InputPeerSessionId(" " + id.String() + " "), voipPeer{sessionId: id}, false},
		{"session aor", store.InputPeerSessionId(aor), voipPeer{}, true},
		{"session nil", store.InputPeerSessionId(uuid.Nil.String()), voipPeer{}, true},
		{"session invalid", store.InputPeerSessionId("1000"), voipPeer{}, true},
		{"contact uuid", store.InputPeerContactId(id.String()), voipPeer{contactId: id}, false},
		{"contact aor", store.InputPeerContactId(aor), voipPeer{contactId: id}, false},
		{"contact nil", store.InputPeerContactId(uuid.Nil.String()), voipPeer{}, true},
		{"contact invalid", store.InputPeerContactId("1000"), voipPeer{}, true},
		{"user aor", store.InputPeerUser{Id: aor}, voipPeer{contactId: id}, false},
		{"user uuid", store.InputPeerUser{Id: id.String()}, voipPeer{contactId: id}, false},
		{"user invalid", store.InputPeerUser{Id: "1000"}, voipPeer{}, true},
		{"kind not supported", unknownPeer{}, voipPeer{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := voipPeerOf("to", tc.from) // any field ; NOT [from] only
			if err != nil && !strings.Contains(err.Error(), "voip: to") {
				t.Errorf("err = %v ; want the field path", err)
			}
			if (err != nil) != tc.fail {
				t.Fatalf("err = %v, want fail %v", err, tc.fail)
			}
			if got != tc.want {
				t.Errorf("caller = %+v, want %+v", got, tc.want)
			}
			if got.isZero() != (tc.from == nil || tc.fail) {
				t.Errorf("isZero = %v", got.isZero())
			}
		})
	}
}

func TestVoipContactIds(t *testing.T) {
	a := uuid.MustParse("019fcc4c-b239-7cbc-a57a-1c60ee13cad4")
	b := uuid.MustParse("019fcc4c-b239-7cbc-a57a-1c60ee13cad5")
	got := voipContactIds([]string{
		model.VoipUserId(b.String()),  // AOR
		" " + a.String() + " ",        // UUID
		b.String(),                    // duplicate
		uuid.Nil.String(), "1000", "", // invalid ; never found
	})
	if want := []uuid.UUID{b, a}; !slices.Equal(got, want) {
		t.Errorf("ids = %v, want %v", got, want)
	}
	if got := voipContactIds([]string{"1000"}); len(got) != 0 {
		t.Errorf("ids = %v, want none", got)
	}
}
