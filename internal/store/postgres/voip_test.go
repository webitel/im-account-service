package postgres

import (
	"testing"

	"github.com/google/uuid"

	"github.com/webitel/im-account-service/internal/model"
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
			e.Type, e.Iss, e.Sub, e.App, e.AppFound = "custom_app", "iss", "sub", "app", true
			e.PushOriginate = true
		}), aor, 0, func(t *testing.T, c *voippb.Contact) {
			u := c.GetUser()
			if u.GetIss() != "iss" || u.GetSub() != "sub" || u.GetApp() != "app" || u.GetId() != id.String() || u.GetDoNotCall() || !u.GetPushOriginate() {
				t.Errorf("user identity: %v", u)
			}
		}},
		{"user app not found", with(func(e *voipContactRow) {
			e.Type, e.App = "custom_app", "app"
		}), aor, model.SipStatusNotFound, nil},
		{"user no app", with(func(e *voipContactRow) {
			e.Type = "custom_app"
		}), aor, model.SipStatusNotFound, nil},
		{"gate", with(func(e *voipContactRow) {
			e.Type, e.App, e.AppFound = "telegram_bot", "app", true
		}), aor, model.SipStatusDecline, nil},
		{"name fallback", with(func(e *voipContactRow) {
			e.Type, e.App, e.AppFound, e.Name = "custom_app", "app", true, ""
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
			if c.GetStatus().GetCode() != tc.code {
				t.Errorf("status = %v, want code %d", c.GetStatus(), tc.code)
			}
			if tc.check != nil {
				tc.check(t, c)
			}
		})
	}
}

func TestVoipContactRow_Contact_IsBotOnly(t *testing.T) {
	// [is_bot] is the ONLY source of truth ; type "bot" is just a Contact
	rec := &voipContactRow{Id: uuid.New(), Type: ContactTypeBot, Iss: "bot", App: "app", AppFound: true}
	c := rec.contact()
	if c.GetUser() == nil || c.GetStatus() != nil {
		t.Errorf("type=bot, is_bot=false: want user OK ; got %v", c)
	}
}

func TestVoipContactRow_Contact_WebitelByIssuer(t *testing.T) {
	// [webitel] user is resolved by the Contact issuer, NOT by its (friendly) type
	rec := &voipContactRow{Id: uuid.New(), Iss: "https://example.com", Type: "webitel", App: "app", AppFound: true}
	if c := rec.contact(); c.GetUser() == nil || c.GetStatus() != nil {
		t.Errorf("iss!=webitel, type=webitel: want user OK ; got %v", c)
	}
	rec = &voipContactRow{Id: uuid.New(), Iss: model.IssuerWebitel, Type: "internal", UserFound: true, UserExtension: "1000"}
	if c := rec.contact(); c.GetWebitel() == nil || c.GetId() != "1000" {
		t.Errorf("iss=webitel, type=internal: want webitel ; got %v", c)
	}
}
