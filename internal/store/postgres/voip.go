package postgres

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgtype/zeronull"
	"google.golang.org/genproto/googleapis/rpc/status"

	"github.com/webitel/im-account-service/infra/postgres"
	"github.com/webitel/im-account-service/internal/errors"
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

// sqlVoipCanPushOriginate is the SQL condition: the IM session (device) can be woken up
// by the VoIP PUSH on the incoming call, i.e. has the VoIP PUSH registration and
// the SIP credentials issued, so it can (re-)REGISTER once woken up:
//   - [access_token] session: active (NOT revoked, NOT expired) with the "voip" scope granted ;
//     the SIP credentials may be expired: the device woken up gets the new ones (Inspect) ;
//   - external (JWT) session: SIP credentials NOT expired ; renewed on each authorization.
//
// NOT im_account.sip_subscriber: the [access_token] session SIP credentials may be expired.
// Either session_voip / session_token join may be LEFT ; NULL (unknown) - false.
// Aliases: [s]ession, session_[t]oken, session_[v]oip.
//
// Shared by the [push_originate] (GetContact) and the [voip] (GetAuthorizations) filter,
// so the Contact reported to be woken up and the devices to PUSH to never differ.
func sqlVoipCanPushOriginate(s, t, v string) string {
	return pgtypex.CompactSQL(fmt.Sprintf(`coalesce((
	nullif(%[1]s.push_voip, 'null'::jsonb) NOTNULL
	AND %[3]s.id NOTNULL -- SIP credentials issued
	AND CASE WHEN %[2]s.id NOTNULL -- [access_token] active ?
	         THEN %[2]s.revoked_at ISNULL AND (%[2]s.expires_at ISNULL OR %[2]s.expires_at > now())
	          AND '%[4]s'::name = ANY(%[2]s.scope) -- case-sensitive (RFC 6749)
	         ELSE %[3]s.expires_at > now() -- [JWT] ; renewed on each authorization
	     END
	), false)`, s, t, v, model.ScopeVoip))
}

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
, coalesce(c.is_bot, false)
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
    -- [im] user ; active session (device) with VoIP PUSH registration and SIP credentials issued ;
    -- see sqlVoipCanPushOriginate ; the same as GetAuthorizations(voip=true) devices to PUSH to
    SELECT 1 FROM im_account.session s
      JOIN im_account.session_voip v USING (id) -- [1:1] ; SIP credentials issued
      LEFT JOIN im_account.session_token t ON t.id = s.id -- [1:1] ; NULL - external (JWT) authorization
     WHERE (s.contact_id).id = c.id
       AND s.dc = c.domain_id
       AND (@app::uuid ISNULL OR s.app_id = @app::uuid) -- [VIA] the App requested, if any
       AND ` + sqlVoipCanPushOriginate("s", "t", "v") + `
  )
  ELSE false
  END
  -- [from] caller party ; call policy --
, (caller.id NOTNULL)
, coalesce(cs.alive, false)
, (caller.id NOTNULL AND caller.id = c.id)
, coalesce(caller.is_bot, false)
, coalesce(caller.issuer_id, '')
, (caller.id NOTNULL AND caller.id != c.id AND EXISTS(
    -- [direct] chat with each other ; NOT deleted (left) by either side ;
    -- as im-thread-service resolves the direct thread [ToPeerID] does
    SELECT 1 FROM im_thread.thread t
      JOIN im_thread.thread_dialog a ON a.thread_id = t.id AND a.member_id = caller.id AND a.deleted_at ISNULL
      JOIN im_thread.thread_dialog b ON b.thread_id = t.id AND b.member_id = c.id AND b.deleted_at ISNULL
     WHERE t.domain_id = c.domain_id
       AND t.kind = 1 -- direct
       AND NOT EXISTS( -- absorbed by the contact merge ; read-only
         SELECT 1 FROM im_thread.thread_merge m WHERE m.absorbed_thread_id = t.id
       )
  ))
FROM im_contact.contact c
JOIN directory.wbt_domain d ON d.dc = c.domain_id
LEFT JOIN LATERAL ( -- convert relative value(s) ; valid ?
  SELECT
    ( CASE WHEN c.issuer_id = '` + model.IssuerWebitel + `' AND c.subject_id ~ '^\d{1,18}$'
           THEN c.subject_id END
    )::int8 AS user_id
  , ( CASE WHEN c.is_bot AND c.metadata->>'` + botVoipFlowIdOption + `' ~ '^\d{1,18}$'
           THEN c.metadata->>'` + botVoipFlowIdOption + `' END
    )::int8 AS bot_voip_id
) ref ON true
LEFT JOIN directory.wbt_user usr ON usr.id = ref.user_id AND usr.dc = c.domain_id
LEFT JOIN directory.wbt_user_status uss ON uss.user_id = usr.id
LEFT JOIN flow.acr_routing_scheme bot_voip ON bot_voip.id = ref.bot_voip_id AND bot_voip.domain_id = c.domain_id AND bot_voip.type = 'voice'
LEFT JOIN LATERAL ( -- [from] caller session ; IM end-User device
  SELECT (s.contact_id).id AS contact_id
       , EXISTS( -- alive: SIP credentials issued and NOT expired, token NOT revoked, "voip" scope ..
           SELECT 1 FROM im_account.sip_subscriber v WHERE v.session_id = s.id
         ) AS alive
    FROM im_account.session s
   WHERE s.id = @from_session::uuid
     AND s.dc = c.domain_id
) cs ON true
LEFT JOIN im_contact.contact caller ON caller.domain_id = c.domain_id
  AND caller.id = CASE WHEN @from_session::uuid NOTNULL THEN cs.contact_id ELSE @from_contact::uuid END
`)

// voipPeer is the [store.InputPeer] identity, parsed ; either [sessionId] -or- [contactId].
type voipPeer struct {
	contactId uuid.UUID // contact.id
	sessionId uuid.UUID // session.id ; IM end-User device
}

// isZero reports whether the peer is NOT given.
func (c voipPeer) isZero() bool {
	return c.sessionId == uuid.Nil && c.contactId == uuid.Nil
}

// voipPeerOf parses the [store.InputPeer] identifiers of the request [field] ; nil - NOT given:
//   - session : UUID ;
//   - contact : UUID -or- base64url(UUID), the SIP AOR user ; see [model.ParseVoipUserId] ;
//   - user    : the contact ; [store.InputPeerUser.App] NOT resolved (yet).
//
// Invalid - (400) Bad Request: "voip: {field}.{option} invalid".
func voipPeerOf(field string, input store.InputPeer) (caller voipPeer, err error) {
	invalid := func(option string) error {
		return errors.BadRequest(
			errors.Status("BAD_REQUEST"),
			errors.Message("voip: %s.%s invalid", field, option),
		)
	}
	var ok bool
	switch peer := input.(type) {
	case nil:
		// NOT given
	case store.InputPeerSessionId:
		caller.sessionId, err = uuid.Parse(strings.TrimSpace(string(peer)))
		if err != nil || caller.sessionId == uuid.Nil {
			return voipPeer{}, invalid("session_id")
		}
	case store.InputPeerContactId:
		if caller.contactId, ok = model.ParseVoipUserId(string(peer)); !ok {
			return voipPeer{}, invalid("id")
		}
	case store.InputPeerUser:
		// the contact ; TODO: [App]
		if caller.contactId, ok = model.ParseVoipUserId(peer.Id); !ok {
			return voipPeer{}, invalid("user.id")
		}
	default:
		return voipPeer{}, errors.Internal(
			errors.Message("voip: %s %T not supported", field, input),
		)
	}
	return caller, nil
}

// voipContactIds parses the requested [To] contact identifiers:
// UUID -or- base64url(UUID), the SIP AOR user ; see [model.ParseVoipUserId].
// Invalid are skipped (never found) ; duplicates removed, order kept.
func voipContactIds(input []string) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(input))
	seen := make(map[uuid.UUID]bool, len(input))
	for _, user := range input {
		id, ok := model.ParseVoipUserId(user)
		if !ok || seen[id] {
			continue // invalid AOR user ; never found
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

// SearchVoipContacts implements [store.VoipContactStore].
func (c *VoipContactStore) SearchVoipContacts(req store.SearchVoipContactRequest) (*model.Dataset[model.VoipContact], error) {

	var (
		where []string
		args  = pgx.NamedArgs{}
		limit = req.Size
	)

	// [from] caller ; either session -or- contact ; nil - lookup only ;
	// the options supported and the call policy: see [voipContactRow.callPolicy]
	from, err := voipPeerOf("contact.from", req.From)
	if err != nil {
		return nil, err
	}
	args["from_session"] = zeronull.UUID(from.sessionId) // uuid.Nil - NULL
	args["from_contact"] = zeronull.UUID(from.contactId) // uuid.Nil - NULL

	// [app] scope of the [VIA] sessions (devices) to wake up ; see push_originate.
	// NOT the contact.application_id filter: it is the App the Contact was created VIA,
	// while the same Contact may sign-in VIA the other App(s) of the same issuer.
	var app uuid.UUID
	if req.App = strings.TrimSpace(req.App); req.App != "" {
		if app, err = uuid.Parse(req.App); err != nil || app == uuid.Nil {
			return nil, errors.BadRequest(
				errors.Status("BAD_REQUEST"),
				errors.Message("voip: contact.app invalid"),
			)
		}
	}
	args["app"] = zeronull.UUID(app) // uuid.Nil - NULL ; any App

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
		ids := voipContactIds(req.Id)
		if len(ids) == 0 {
			// nothing to be found
			return &model.Dataset[model.VoipContact]{Page: max(1, req.Page)}, nil
		}
		where = append(where, "c.id = ANY(@id::uuid[])")
		// pgtype, NOT []uuid.UUID: pgx has no encode plan for the latter
		// in the exec -or- simple_protocol query modes (e.g. behind pgbouncer)
		arg := make(pgtype.FlatArray[pgtype.UUID], len(ids))
		for i, id := range ids {
			arg[i] = pgtype.UUID{Bytes: id, Valid: true}
		}
		args["id"] = arg
		if limit <= 0 || len(ids) < limit {
			limit = len(ids)
		}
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
		row := &voipContactRow{
			CallerUnset:   from.isZero(),
			CallerSession: (from.sessionId != uuid.Nil),
		}
		err = rows.Scan(
			&row.Dc, &row.Realm,
			&row.Id, &row.Iss, &row.Sub, &row.Type,
			&row.Name, &row.Username, &row.IsBot,
			&row.UserId, &row.UserFound, &row.UserDeleted, &row.UserDND,
			&row.UserExtension, &row.UserContactId,
			&row.BotVoipId, &row.BotVoipFound,
			&row.PushOriginate,
			&row.CallerFound, &row.CallerAlive, &row.CallerSelf, &row.CallerIsBot, &row.CallerIss,
			&row.DirectChat,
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
	IsBot    bool      // contact.is_bot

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

	// [from] caller party ; call policy
	CallerUnset   bool   // caller NOT requested ; lookup only
	CallerSession bool   // caller requested by the session ; IM end-User device
	CallerFound   bool   // caller contact (of the session) found, within the same domain
	CallerAlive   bool   // caller session is alive ; see im_account.sip_subscriber
	CallerSelf    bool   // caller is this contact itself
	CallerIsBot   bool   // caller contact.is_bot
	CallerIss     string // caller contact.issuer_id
	DirectChat    bool   // direct chat with each other, NOT deleted by either side
}

// callPolicy resolves whether the [from] caller party is allowed to call this Contact ;
// returns the SIP (403) Forbidden decline, if NOT allowed ; nil - allowed:
//   - caller MUST be requested and found, within the same domain ;
//   - caller session, if requested, MUST be alive ;
//   - NO calls to self ;
//   - NO [bot] to [bot] calls, ever ;
//   - [webitel] caller (e.g. operator) is NOT restricted ;
//   - IM end-User caller MUST be identified by the session (device) ;
//   - otherwise, a direct chat with each other is required, NOT deleted by either side.
//
// TODO: group chat (thread) calls ; contact settings (do_not_call, block list) ..
func (e *voipContactRow) callPolicy() *voipDecline {
	switch {
	case e.CallerUnset:
		return &voipDecline{model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_UNAUTHENTICATED, "Caller required"}
	case !e.CallerFound:
		return &voipDecline{model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_UNAUTHENTICATED, "Caller not found"}
	case e.CallerSession && !e.CallerAlive:
		return &voipDecline{model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_UNAUTHENTICATED, "Caller session expired"}
	case e.CallerSelf:
		return &voipDecline{model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_NOT_PERMITTED, "Calling yourself is not supported"}
	case e.CallerIsBot && e.IsBot:
		return &voipDecline{model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_NOT_PERMITTED, "Bot to bot calls not allowed"}
	case e.CallerIss == model.IssuerWebitel:
		return nil // [webitel] -> IM ; e.g. operator call
	case !e.CallerIsBot && !e.CallerSession:
		return &voipDecline{model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_UNAUTHENTICATED, "Caller session required"}
	case !e.DirectChat:
		return &voipDecline{model.SipStatusForbidden, voippb.DeclineCode_DECLINE_FROM_NOT_PERMITTED, "Not permitted to call this contact"}
	}
	return nil
}

// voipDecline is the SIP origination decline [To] the Contact ;
// see [voippb.Contact.status] and [voippb.Contact.decline].
type voipDecline struct {
	Code    int32              // SIP response status code ; NOT the gRPC code
	Reason  voippb.DeclineCode // machine-readable reason ; details - [Message]
	Message string             // SIP reason phrase ; for humans (logs)
}

// apply sets the decline [status] and [decline] reason of the Contact ; nil - OK.
func (d *voipDecline) apply(c *model.VoipContact) {
	if d == nil {
		c.Status, c.Decline = nil, voippb.DeclineCode_NO_DECLINE
		return
	}
	c.Status = &status.Status{Code: d.Code, Message: d.Message}
	c.Decline = d.Reason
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

	var deny *voipDecline // Contact availability ; nil - OK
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
			deny = &voipDecline{model.SipStatusNotFound, voippb.DeclineCode_DECLINE_TO_NO_ROUTE, "Webitel: user not found"}
		case e.UserDeleted:
			deny = &voipDecline{model.SipStatusNotFound, voippb.DeclineCode_DECLINE_TO_NO_ROUTE, "Webitel: user deleted"}
		case e.UserExtension == "":
			deny = &voipDecline{model.SipStatusNotFound, voippb.DeclineCode_DECLINE_TO_NO_ROUTE, "Webitel: user has no extension"}
		case e.UserDND:
			deny = &voipDecline{model.SipStatusTemporarilyUnavailable, voippb.DeclineCode_DECLINE_TO_DO_NOT_DISTURB, "Do Not Disturb"}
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
			deny = &voipDecline{model.SipStatusDecline, voippb.DeclineCode_DECLINE_TO_NOT_SUPPORTED, "Bot does not accept VoIP calls"}
		case !e.BotVoipFound:
			deny = &voipDecline{model.SipStatusNotFound, voippb.DeclineCode_DECLINE_TO_NO_ROUTE, "Bot voice flow not found"}
		}
		bot.DoNotCall = (deny != nil)

	default:
		// IM end-User ; signed-in VIA the [app]
		res.Identity = &voippb.Contact_User{User: &voippb.UserIdentity{
			Id:   e.Id.String(),
			Iss:  e.Iss,
			Sub:  e.Sub,
			Type: e.Type,
			// DoNotCall: false, // TODO: contact settings
			PushOriginate: e.PushOriginate,
		}}
		switch {
		case model.IsGateContactType(e.Type):
			deny = &voipDecline{model.SipStatusDecline, voippb.DeclineCode_DECLINE_TO_NOT_SUPPORTED, "Contact does not support VoIP calls"}
		}
	}

	// call policy prevails over the Contact availability (status) ;
	// do NOT disclose the callee details to the caller who is NOT allowed to call
	if policy := e.callPolicy(); policy != nil {
		deny = policy
	}
	deny.apply(res)

	return res
}
