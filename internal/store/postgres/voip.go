package postgres

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/genproto/googleapis/rpc/status"

	"github.com/webitel/im-account-service/infra/postgres"
	"github.com/webitel/im-account-service/internal/model"
	"github.com/webitel/im-account-service/internal/store"
	"github.com/webitel/im-account-service/internal/store/postgres/pgtypex"
	voippb "github.com/webitel/im-account-service/proto/gen/im/service/voip/v1"
)

// VoipContactStore resolves the IM Contacts VoIP / SIP identity,
// reading the related services (im_contact, directory, flow) schemas.
type VoipContactStore struct {
	dbo *postgres.DB
}

func NewVoipContactStore(dbo *postgres.DB) *VoipContactStore {
	return &VoipContactStore{dbo: dbo}
}

var _ store.VoipContactStore = (*VoipContactStore)(nil)

// botVoipFlowIdOption is the bot Contact [metadata] key of the assigned voice flow schema id.
// FIXME: interim storage ; the bots settings storage is yet to be decided.
const botVoipFlowIdOption = "__voip_flow_id__"

// NOTE: no foreign keys between the related schemas,
// so each reference is validated (resolved) separately: [ref] -> found ?
var sqlSearchVoipContactQuery = pgtypex.CompactSQL(`
SELECT
  c.domain_id
, lower(d.name)::text
, c.id
, c.issuer_id
, c.subject_id
, c.type
, coalesce(c.name, '')
, c.username
, coalesce(c.application_id, '')
, coalesce(c.is_bot, false)
, (app.id NOTNULL)
  -- [webitel] user --
, coalesce(ref.user_id, 0)
, (usr.id NOTNULL)
, (usr.deleted_at NOTNULL)
, coalesce(uss.dnd, false) -- as flow_manager [endpoint=user] does
, coalesce(usr.extension::text, '')
, coalesce(usr.contact_id, 0)
  -- [bot] voice flow schema ; incoming calls --
, coalesce(ref.bot_voip_id, 0)
, (bot_voip.id NOTNULL)
  -- [VoIP] PUSH origination available ? --
, CASE
  WHEN usr.id NOTNULL THEN EXISTS(
    -- [webitel] user ; active session with PUSH registration ; see flow_manager [endpoint=user]
    SELECT 1 FROM directory.wbt_session s
     WHERE s.user_id = usr.id
       AND s.access NOTNULL
       AND nullif(s.props->>'pn-rpid', '') NOTNULL
       AND now() at time zone 'UTC' < s.expires
  )
  WHEN NOT coalesce(c.is_bot, false) AND c.issuer_id != '` + model.IssuerWebitel + `' THEN EXISTS(
    -- [im] user ; active session (device) with VoIP PUSH registration and SIP credentials issued
    SELECT 1 FROM im_account.session s
      LEFT JOIN im_account.session_token t ON t.id = s.id -- [1:1] ; NULL - external (JWT) authorization
     WHERE (s.contact_id).id = c.id
       AND s.dc = c.domain_id
       AND s.push_voip NOTNULL AND s.push_voip != 'null'::jsonb
       AND s.sip_secret NOTNULL
       AND CASE WHEN t.id NOTNULL -- [access_token] active ?
                THEN t.revoked_at ISNULL AND (t.expires_at ISNULL OR t.expires_at > now())
                 AND '` + model.ScopeVoip + `'::name = ANY(t.scope) -- case-sensitive (RFC 6749)
                ELSE s.sip_expires_at > now() -- [JWT] ; renewed on each authorization
            END
  )
  ELSE false
  END
FROM im_contact.contact c
JOIN directory.wbt_domain d ON d.dc = c.domain_id
LEFT JOIN LATERAL ( -- convert relative value(s) ; valid ?
  SELECT
    ( CASE WHEN c.application_id ~* '^[\da-f]{8}(-?[\da-f]{4}){3}-?[\da-f]{12}$'
           THEN c.application_id END
    )::uuid AS app_id
  , ( CASE WHEN c.issuer_id = '` + model.IssuerWebitel + `' AND c.subject_id ~ '^\d{1,18}$'
           THEN c.subject_id END
    )::int8 AS user_id
  , ( CASE WHEN c.is_bot AND c.metadata->>'` + botVoipFlowIdOption + `' ~ '^\d{1,18}$'
           THEN c.metadata->>'` + botVoipFlowIdOption + `' END
    )::int8 AS bot_voip_id
) ref ON true
LEFT JOIN im_account.app app ON app.id = ref.app_id AND app.dc = c.domain_id
LEFT JOIN directory.wbt_user usr ON usr.id = ref.user_id AND usr.dc = c.domain_id
LEFT JOIN directory.wbt_user_status uss ON uss.user_id = usr.id
LEFT JOIN flow.acr_routing_scheme bot_voip ON bot_voip.id = ref.bot_voip_id AND bot_voip.domain_id = c.domain_id AND bot_voip.type = 'voice'
`)

// SearchVoipContacts implements [store.VoipContactStore].
func (c *VoipContactStore) SearchVoipContacts(req store.SearchVoipContactRequest) (*model.Dataset[model.VoipContact], error) {

	var (
		where []string
		args  = pgx.NamedArgs{}
		limit = req.Size
	)

	// region: filter(s)
	if req.Dc > 0 {
		where = append(where, "c.domain_id = @dc")
		args["dc"] = req.Dc
	}
	if req.Realm != "" {
		where = append(where, "lower(d.name) = lower(@realm)")
		args["realm"] = req.Realm
	}
	if len(req.Id) > 0 {
		ids := make([]string, len(req.Id))
		for i, id := range req.Id {
			ids[i] = id.String()
		}
		where = append(where, "c.id = ANY(@id::uuid[])")
		args["id"] = ids
		if limit <= 0 || len(ids) < limit {
			limit = len(ids)
		}
	}
	if req.App != "" {
		where = append(where, "c.application_id = @app")
		args["app"] = req.App
	}
	if req.Q != "" {
		where = append(where, "(c.name ILIKE @q OR c.username ILIKE @q)")
		args["q"] = "%" + likeEscape(req.Q) + "%"
	}
	// endregion: filter(s)

	query := sqlSearchVoipContactQuery
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY c.id"
	if limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", limit+1)
		if req.Page > 1 {
			query += fmt.Sprintf(" OFFSET %d", (req.Page-1)*limit)
		}
	}

	rows, err := c.dbo.Client().Query(req.Context, query, args)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := &model.Dataset[model.VoipContact]{
		Page: max(1, req.Page),
	}

	for rows.Next() {
		if 0 < limit && limit == len(res.Data) {
			res.Next = res.Page.(int) + 1
			break
		}
		row := &voipContactRow{}
		err = rows.Scan(
			&row.Dc, &row.Realm,
			&row.Id, &row.Iss, &row.Sub, &row.Type,
			&row.Name, &row.Username, &row.App, &row.IsBot,
			&row.AppFound,
			&row.UserId, &row.UserFound, &row.UserDeleted, &row.UserDND,
			&row.UserExtension, &row.UserContactId,
			&row.BotVoipId, &row.BotVoipFound,
			&row.PushOriginate,
		)
		if err != nil {
			return nil, err
		}
		res.Data = append(res.Data, row.contact())
	}

	return res, rows.Err()
}

// likeEscape escapes the LIKE pattern special characters.
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// voipContactRow is the IM Contact with its related (resolved) references,
// as selected to describe the VoIP / SIP Contact identity ; see [voipContactRow.contact].
type voipContactRow struct {
	Dc    int64  // contact.domain_id
	Realm string // lower(domain.name)

	Id       uuid.UUID // contact.id
	Iss      string    // contact.issuer_id
	Sub      string    // contact.subject_id
	Type     string    // contact.type
	Name     string    // contact.name
	Username string    // contact.username
	App      string    // contact.application_id
	IsBot    bool      // contact.is_bot

	AppFound bool // [app] application_id found

	// [webitel] user ; contact.subject_id
	UserId        int64  // contact.subject_id::int8 ; zero - invalid
	UserFound     bool   // directory.wbt_user found
	UserDeleted   bool   // directory.wbt_user.deleted_at NOTNULL
	UserDND       bool   // directory.wbt_user_status.dnd
	UserExtension string // directory.wbt_user.extension
	UserContactId int64  // directory.wbt_user.contact_id

	// [bot] voice flow schema ; incoming calls
	BotVoipId    int64 // assigned voice flow schema ; zero - not assigned
	BotVoipFound bool  // flow.acr_routing_scheme(type:voice) found

	// [user], [webitel] has an active session (device) with the [VoIP] PUSH registration ;
	// the device may be woken up to receive the incoming call.
	PushOriginate bool
}

func sipStatus(code int32, reason string) *status.Status {
	return &status.Status{Code: code, Message: reason}
}

// contact transforms the row into the VoIP / SIP Contact identity:
// classifies the Contact kind and resolves the SIP decline status, if any.
func (e *voipContactRow) contact() *model.VoipContact {
	if e == nil {
		return nil
	}

	aor := base64.RawURLEncoding.EncodeToString(e.Id[:])
	res := &model.VoipContact{
		Dc:    e.Dc,
		Id:    aor,
		Name:  e.Name,
		Realm: e.Realm,
	}
	if res.Name == "" {
		res.Name = e.Username
	}

	switch {
	case e.Iss == model.IssuerWebitel:
		// Webitel user ; routed by the extension
		res.Id = e.UserExtension
		res.Identity = &voippb.Contact_Webitel{Webitel: &voippb.WebitelIdentity{
			UserId:        e.UserId,
			ContactId:     e.UserContactId,
			PushOriginate: e.PushOriginate,
			Id:            e.Id.String(),
		}}
		switch {
		case !e.UserFound:
			res.Status = sipStatus(model.SipStatusNotFound, "Webitel: user not found")
		case e.UserDeleted:
			res.Status = sipStatus(model.SipStatusNotFound, "Webitel: user deleted")
		case e.UserExtension == "":
			res.Status = sipStatus(model.SipStatusNotFound, "Webitel: user has no extension")
		case e.UserDND:
			res.Status = sipStatus(model.SipStatusTemporarilyUnavailable, "Do Not Disturb")
		}

	case e.IsBot:
		bot := &voippb.BotIdentity{
			Id:         e.Id.String(),
			VoipFlowId: e.BotVoipId,
			DoNotCall:  (e.BotVoipId <= 0), // NULL
		}
		res.Identity = &voippb.Contact_Bot{Bot: bot}
		switch {
		case e.BotVoipId == 0:
			res.Status = sipStatus(model.SipStatusDecline, "Bot does not accept VoIP calls")
		case !e.BotVoipFound:
			res.Status = sipStatus(model.SipStatusNotFound, "Bot voice flow not found")
		}
		bot.DoNotCall = (res.Status != nil)

	default:
		// IM end-User ; signed-in VIA the [app]
		res.Identity = &voippb.Contact_User{User: &voippb.UserIdentity{
			Id:   e.Id.String(),
			Iss:  e.Iss,
			Sub:  e.Sub,
			App:  e.App,
			Type: e.Type,
			// DoNotCall: false, // TODO: contact settings
			PushOriginate: e.PushOriginate,
		}}
		switch {
		case model.IsGateContactType(e.Type):
			res.Status = sipStatus(model.SipStatusDecline, "Contact does not support VoIP calls")
		case e.App == "":
			res.Status = sipStatus(model.SipStatusNotFound, "Bad contact")
		case !e.AppFound:
			res.Status = sipStatus(model.SipStatusNotFound, "Application not found")
		}
	}

	return res
}
