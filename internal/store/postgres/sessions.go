package postgres

import (
	"context"
	"encoding/json"
	goerrors "errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"unsafe"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgtype/zeronull"
	ua "github.com/mileusna/useragent"

	"github.com/webitel/im-account-service/infra/postgres"
	"github.com/webitel/im-account-service/internal/errors"
	"github.com/webitel/im-account-service/internal/model"
	"github.com/webitel/im-account-service/internal/store"
	"github.com/webitel/im-account-service/internal/store/postgres/pgtypex"
	v1 "github.com/webitel/im-account-service/proto/gen/im/service/auth/v1"
)

type SessionStore struct {
	dbo *postgres.DB
}

func NewSessionStore(dbo *postgres.DB) *SessionStore {

	dbo.Init(postgres.OnAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
		// AfterConnect is called after a connection is established,
		// but before it is added to the pool.
		return RegisterDataTypes(ctx, conn)
	}))

	return &SessionStore{
		dbo: dbo,
	}
}

var _ store.SessionStore = (*SessionStore)(nil)

// sqlSearchSessionQuery lookup for IM user session(-s)
var sqlSearchSessionQuery = pgtypex.CompactSQL(`
	SELECT
	-----------------------------
		a.dc, a.id
	, a.name, a.app_id
	, a.ip, a.user_agent
	, a.device_id, a.push_token, a.push_voip
	, a.contact_id
	, a.metadata
	, a.created_at
	-----------------------------
	, v.auth_id, v.secret
	, v.issued_at, v.expires_at
	-----------------------------
	, z.type, z.token, z.refresh, z.scope
	, z.rotated_at, z.expires_at
	, z.revoked_at -- , z.revoked_by
	-----------------------------
	-- , c.push_token
	-----------------------------
	FROM im_account.session a
	LEFT JOIN im_account.session_token z ON a.id = z.id -- [1:1]
	LEFT JOIN im_account.session_voip v ON a.id = v.id -- [1:1] ; SIP credentials
	-- LEFT JOIN im_account.device c ON a.device_id = c.id -- [1:1]
`)

func (c *SessionStore) Search(req store.ListSessionRequest) (*model.SessionList, error) {

	var (
		contactId pgtype.UUID // filter: contact.id value
		isValidDc = pgtypex.IsValidOid[int64]
	)

	if req.ContactId != nil {
		if isValidDc(req.ContactId.Dc) {
			if isValidDc(req.Dc) && req.Dc != req.ContactId.Dc {
				// cross domain requests are NOT allowed ! NOT FOUND !
				return nil, nil
			}
			if !isValidDc(req.Dc) {
				// apply for whole request ...
				req.Dc = req.ContactId.Dc
			}
		}
		if vs := req.ContactId.Id; vs != "" {
			_ = contactId.Scan(vs) // check below ..
			if !contactId.Valid {
				// expect: valid UUID string !
				// NOT FOUND !
				return nil, nil
			}
		}
	}

	// return c.SearchV2(req)

	query, args := sqlSearchSessionQuery, pgx.NamedArgs{}

	// FILTER(s)
	var where []string
	if req.Dc > 0 {
		args["dc"] = req.Dc
		where = append(where, "a.dc = @dc")
	}
	if req.Id != "" {
		id, _ := uuid.Parse(req.Id)
		args["id"] = pgtype.UUID{Bytes: id, Valid: true} // even -if- not: to filter result to none with ZERO UUID
		where = append(where, "a.id = @id")
	}
	if req.Token != "" {
		args["token"] = req.Token
		where = append(where, "z.token = @token")
	}
	if req.AppId != "" {
		appId, _ := uuid.Parse(req.AppId)
		args["app_id"] = pgtype.UUID{Bytes: appId, Valid: true}
		where = append(where, "a.app_id = @app_id")
	}

	if req.DeviceId != "" {
		args["device_id"] = req.DeviceId
		where = append(where, "a.device_id = @device_id")
	}
	// if req.ContactId != nil {
	// 	args["contact_id"] = ((*ContactId)(req.ContactId))
	// 	where = append(where, "a.contact_id = @contact_id")
	// }
	if contact := req.ContactId; contact != nil {
		// if ref.Dc != 0 {
		// 	// applied above ..
		// }
		// if ref.Id != "" {
		// 	var uid pgtype.UUID
		// 	_ = uid.Scan(ref.Id) // string
		// 	uid.Valid = true // force: enable ; eve
		// 	args["contact_id"] = uid
		// 	where = append(where, "(a.contact_id).id = @contact_id")
		// }
		if contactId.Valid {
			args["contact_id"] = contactId // UUID
			where = append(where, "(a.contact_id).id = @contact_id")
		}
		if contact.Iss != "" {
			args["contact_iss"] = contact.Iss
			where = append(where, "(a.contact_id).iss = @contact_iss")
		}
		if contact.Sub != "" {
			args["contact_sub"] = contact.Sub
			where = append(where, "(a.contact_id).sub = @contact_sub")
		}
	}
	if req.PushToken != nil {
		cond := "NOTNULL"
		if !*req.PushToken {
			cond = "ISNULL"
		}
		where = append(where, ("a.push_token " + cond))
	}
	if req.VoipToken != nil {
		// VoIP PUSH reachable (can be woken up on the incoming call) ;
		// the same condition as the voip.Contact [push_originate] ; see sqlVoipCanPushOriginate.
		cond := sqlVoipCanPushOriginate("a", "z", "v")
		if !*req.VoipToken {
			cond = "NOT " + cond
		}
		where = append(where, cond)
	}

	// WHERE: APPLY
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}

	// ORDER: stable pages (OFFSET) ; [id] the tie-breaker
	query += " ORDER BY a.created_at, a.id"

	// OFFSET .. LIMIT
	if req.Page > 1 && req.Size > 0 {
		OFFSET := uint64((req.Page - 1) * req.Size)
		query += " OFFSET " + strconv.FormatUint(OFFSET, 10)
	}
	if req.Size > 0 {
		LIMIT := uint64(req.Size + 1)
		query += " LIMIT " + strconv.FormatUint(LIMIT, 10)
	}

	// PERFORM
	rows, err := c.dbo.Client().Query(
		req.Context, query, args,
	)

	if err != nil {
		return nil, err
	}

	defer rows.Close()

	// FETCH
	plan := pgtypex.DataScanPlan[model.Authorization]{
		Scan: []pgtypex.DataScanFunc[model.Authorization]{
			// dc
			func(row *model.Authorization) any { return &row.Dc },
			// id
			func(row *model.Authorization) any { return &row.Id },
			// name
			func(row *model.Authorization) any { return &row.Name },
			// app_id
			func(row *model.Authorization) any { return (*zeronull.Text)(&row.AppId) },
			// ip
			func(row *model.Authorization) any { return pgtypex.ScanNetIP(&row.IP) },
			// user_agent
			func(row *model.Authorization) any { return &row.Device.App.String },
			// device_id
			func(row *model.Authorization) any { return &row.Device.Id },
			// push_token
			func(row *model.Authorization) any { return scanPushSubscription(&row.Device.Push) },
			// push_voip
			func(row *model.Authorization) any { return scanPushSubscription(&row.Device.Voip) },
			// contact_id
			func(row *model.Authorization) any { return (**ContactId)(unsafe.Pointer(&row.Contact)) }, // { return &row.Contact }, // { return scanContactId(&row.Contact) },
			// metadata
			func(row *model.Authorization) any { return &row.Metadata }, // json.Unmarshal
			// created_at
			func(row *model.Authorization) any { return (*zeronull.Timestamptz)(&row.Date) },
			// func(row *model.Authorization) any { dst := &row.Date; return pgtypex.ScanTimestamptz(&dst) },
			// ------------------------------------------------------------------------------------ //
			// voip.auth_id
			func(row *model.Authorization) any { return (*zeronull.Text)(&row.Voip.AuthId) },
			// voip.secret
			func(row *model.Authorization) any { return (*zeronull.Text)(&row.Voip.Secret) },
			// voip.issued_at
			func(row *model.Authorization) any { return (*zeronull.Timestamptz)(&row.Voip.IssuedAt) },
			// voip.expires_at
			func(row *model.Authorization) any { return (*zeronull.Timestamptz)(&row.Voip.ExpiresAt) },
			// ------------------------------------------------------------------------------------ //
			// grant.type
			func(row *model.Authorization) any {
				// init: as a first, AccessToken *struct related, column to scan ..
				row.Grant = &model.AccessToken{
					// Id: uuid.MustParse(row.Id),
				}
				return (*zeronull.Text)(&row.Grant.Type)
			},
			// grant.token
			func(row *model.Authorization) any { return (*zeronull.Text)(&row.Grant.Token) }, // NOT NULL
			// grant.refresh
			func(row *model.Authorization) any { return (*zeronull.Text)(&row.Grant.Refresh) }, // NULL
			// grant.scope
			func(row *model.Authorization) any { return &row.Grant.Scope }, // NULL
			// grant.rotated_at
			func(row *model.Authorization) any { return (*zeronull.Timestamptz)(&row.Grant.Date) }, // NOT NULL
			// grant.expires_at
			func(row *model.Authorization) any { return pgtypex.ScanTimestamptz(&row.Grant.Expires) }, // NULL
			// grant.revoked_at
			func(row *model.Authorization) any { return pgtypex.ScanTimestamptz(&row.Grant.Revoked) }, // NULL
			// ------------------------------------------------------------------------------------ //
			// // device.Push
			// func(row *model.Authorization) any { // NULL
			// 	return pgtypex.ScanBytesFunc(func(src []byte) error {
			// 		if len(src) == 0 {
			// 			row.Device.Push = nil
			// 			return nil
			// 		}
			// 		codec := &protojsonCodec
			// 		var data v1.PUSHSubscription
			// 		err := codec.Unmarshal(src, &data)
			// 		if err != nil {
			// 			return err
			// 		}
			// 		row.Device.Push = &data
			// 		return nil
			// 	})
			// },
		},
		Calc: []pgtypex.DataCalcFunc[model.Authorization]{
			// [populate]: row.Device.IP == row.IP
			func(row *model.Authorization) (_ error) {
				if len(row.IP) > 0 && row.Device.Addr == nil {
					row.Device.Addr = &net.IPAddr{
						IP:   row.IP,
						Zone: "",
					}
				}
				return
			},
			// [parse]: row.Device.App.(UserAgent).String
			func(row *model.Authorization) (_ error) {
				if row.Device.App.String != "" {
					row.Device.App = ua.Parse(row.Device.App.String)
				}
				return
			},
			// [parse]: row.Grant.(*model.AccessToken)
			func(row *model.Authorization) (_ error) {
				// REQUIRED !
				if row.Grant.Token == "" {
					row.Grant = nil // sanitize
					return
				}
				// populate: session.id
				row.Grant.Id = uuid.MustParse(row.Id)
				return
			},
		},
	}

	list := pgtypex.DatasetScanner[model.Authorization]{
		Plan: plan,
		Page: &model.Dataset[model.Authorization]{
			Page: max(1, req.Page),
		},
		Size: req.Size,
	}

	err = list.ScanRows(rows)

	return list.Page, err

	// return &model.SessionList{}, nil // nothing
	// panic("not implemented")         // TODO: Implement
}

// sqlDeleteSessionQuery deletes the session ; returns deleted id(s).
var sqlDeleteSessionQuery = pgtypex.CompactSQL(`
WITH deleted AS
(
	DELETE
	FROM im_account.session
	WHERE id = @id
	RETURNING id
)
SELECT ARRAY
(
	SELECT id FROM deleted
)
`)

func (c *SessionStore) Delete(ctx context.Context, sessionId string) error {

	id, err := uuid.Parse(sessionId)
	if err != nil {
		// invalid [session.id] spec
		return nil
	}

	// PREPARE
	query, args := sqlDeleteSessionQuery, pgx.NamedArgs{
		"id": pgtype.UUID{Bytes: id, Valid: true},
	}

	// PERFORM
	var (
		deleteIds []string
	)
	err = c.dbo.Client().QueryRow(
		ctx, query, args,
	).Scan(
		&deleteIds,
	)

	if err != nil {
		return err
	}

	// defer rows.Close()

	// [ OK ]
	return nil // CREATED
}

// sqlCreateSessionQuery creates the session with its [access_token] grant, if any.
var sqlCreateSessionQuery = pgtypex.CompactSQL(`
WITH session AS
(
	INSERT INTO im_account.session AS w
	(
		dc, id, ip, "name"
	, app_id, device_id, user_agent
	, contact_id
	, metadata
	, created_at
	)
	VALUES
	(
		@dc, @id, @ip, @name
	, @app_id, @device_id, @user_agent
	, @contact_id
	, @metadata
	, @created_at
	)
	-- ON CONFLICT (device_id, contact_id) DO UPDATE SET --
	RETURNING *
)
, session_token AS
(
	INSERT INTO im_account.session_token AS w
	(
		id, "scope"
	, "type", "token", "refresh"
	, rotated_at, expires_at
	, revoked_at -- , revoked_by
	)
	SELECT
		c.id, @scope
	, @token_type, @access_token, @refresh_token
	, @rotated_at, @expires_at
	, @revoked_at -- , @revoked_by
	FROM session c
	WHERE @access_token::text NOTNULL
	ON CONFLICT (id) DO UPDATE SET --
	  scope = @scope
	, "type" = @token_type
	, "token" = @access_token
	, "refresh" = @refresh_token
	, rotated_at = @rotated_at
	, expires_at = @expires_at
	, revoked_at = @revoked_at
	-- , revoked_by = @revoked_by
	RETURNING *
)
SELECT true FROM session
`)

func (c *SessionStore) Create(ctx context.Context, session *model.Authorization) error {

	metadata := session.Metadata
	if metadata != nil {
		delete(metadata, "")
		if len(metadata) == 0 {
			metadata = nil
		}
	}

	query, args := sqlCreateSessionQuery, pgx.NamedArgs{
		"dc":         session.Dc,
		"id":         session.Id, // UUID
		"ip":         pgtypex.NetIPValue(session.IP),
		"name":       session.Name,
		"app_id":     session.AppId,
		"device_id":  session.Device.Id,
		"user_agent": session.Device.App.String,
		"contact_id": (*ContactId)(session.Contact),
		"metadata":   metadata, // json.Marshal
		"created_at": pgtypex.TimestamptzValue(&session.Date),

		"scope":         session.Grant.Scope, // pgtype.FlatArray[],
		"token_type":    zeronull.Text(session.Grant.Type),
		"access_token":  zeronull.Text(session.Grant.Token),
		"refresh_token": zeronull.Text(session.Grant.Refresh),
		"rotated_at":    pgtypex.TimestamptzValue(&session.Grant.Date),
		"expires_at":    pgtypex.TimestamptzValue(session.Grant.Expires),
		"revoked_at":    pgtypex.TimestamptzValue(session.Grant.Revoked),
		// "revoked_by":    nil,
	}

	var ok bool
	err := c.dbo.Client().QueryRow(
		ctx, query, args,
	).Scan(&ok)

	if err != nil {
		return err
	}

	// defer rows.Close()

	// [ OK ]
	return nil // CREATED
	// panic("not implemented") // TODO: Implement
}

// sqlUpdateSessionQuery updates the session on [re]login: last device info and the [access_token] grant (rotated).
var sqlUpdateSessionQuery = pgtypex.CompactSQL(`
WITH prev AS
(
	-- the session as it was, before the UPDATE below ; same statement snapshot
	SELECT id, contact_id
	FROM im_account.session
	WHERE id = @id AND device_id = @device_id
)
, session AS
(
	UPDATE im_account.session AS w SET
		ip = @ip
	, "name" = @name
	, user_agent = @user_agent
	, contact_id = @contact_id
	, metadata = NULLIF(COALESCE(w.metadata, '{}'::jsonb) || COALESCE(@metadata::jsonb, '{}'::jsonb), '{}'::jsonb)
	WHERE id = @id AND device_id = @device_id
	RETURNING *
)
, session_voip AS
(
	-- SIP credentials survive the [re]login only with the "voip" scope granted to the same contact ;
	-- otherwise revoked: the device gets the new ones with the next VoipAccount issued.
	DELETE FROM im_account.session_voip AS v
	USING prev
	WHERE v.id = prev.id
	  AND NOT coalesce( @voip::bool AND (prev.contact_id).id = (@contact_id::im_account.refcontact).id, false )
	RETURNING v.id
)
, session_token AS
(
	INSERT INTO im_account.session_token AS w
	(
		id, "scope"
	, "type", "token", "refresh"
	, rotated_at, expires_at
	, revoked_at -- , revoked_by
	)
	SELECT
		c.id, @scope
	, @token_type, @access_token, @refresh_token
	, @rotated_at, @expires_at
	, @revoked_at -- , @revoked_by
	FROM session c
	WHERE @access_token::text NOTNULL
	ON CONFLICT (id) DO UPDATE SET --
	  scope = @scope
	, "type" = @token_type
	, "token" = @access_token
	, "refresh" = @refresh_token
	, rotated_at = @rotated_at
	, expires_at = @expires_at
	, revoked_at = @revoked_at
	-- , revoked_by = @revoked_by
	RETURNING *
)
SELECT true FROM session
`)

func (c *SessionStore) Update(ctx context.Context, session *model.Authorization) error {

	metadata := session.Metadata
	if metadata != nil {
		delete(metadata, "")
		if len(metadata) == 0 {
			metadata = nil
		}
	}

	query, args := sqlUpdateSessionQuery, pgx.NamedArgs{
		// "dc":         session.Dc,
		"id":   session.Id, // UUID
		"ip":   pgtypex.NetIPValue(session.IP),
		"name": session.Name,
		// "app_id":     session.AppId,
		"device_id":  session.Device.Id,
		"user_agent": session.Device.App.String,
		"contact_id": (*ContactId)(session.Contact),
		"metadata":   metadata, // json.Marshal
		// "created_at": pgtypex.TimestamptzValue(&session.Date),
		// SIP credentials (VoipAccount) ; keep ?
		"voip": session.Grant != nil && model.HasScope(session.Grant.Scope, model.ScopeVoip),

		"scope":         session.Grant.Scope, // pgtype.FlatArray[],
		"token_type":    zeronull.Text(session.Grant.Type),
		"access_token":  zeronull.Text(session.Grant.Token),
		"refresh_token": zeronull.Text(session.Grant.Refresh),
		"rotated_at":    pgtypex.TimestamptzValue(&session.Grant.Date),
		"expires_at":    pgtypex.TimestamptzValue(session.Grant.Expires),
		"revoked_at":    pgtypex.TimestamptzValue(session.Grant.Revoked),
		// "revoked_by":    nil,
	}

	var ok bool
	err := c.dbo.Client().QueryRow(
		ctx, query, args,
	).Scan(&ok)

	if err != nil {
		if goerrors.Is(err, pgx.ErrNoRows) {
			return errors.NotFound(
				errors.Message("session: not found"),
			)
		}
		return err
	}

	// defer rows.Close()

	if !ok {
		return errors.NotFound(
			errors.Message("session: not found"),
		)
	}

	// [ OK ]
	return nil // ROTATED
}

func (c *SessionStore) SearchV2(req store.ListSessionRequest) (*model.SessionList, error) {

	// SELECT
	cte := pgtypex.Query{
		Schema: nil,
	}

	plan, err := schema.session.Select(&cte)
	if err != nil {
		return nil, err
	}

	// FILTER
	if req.Dc > 0 {
		cte.SELECT.Expr = cte.SELECT.Expr.Where(
			pgtypex.Ident(cte.Left, "dc") + " = @dc",
		)
		cte.Params.Set("dc", req.Dc)
	}
	if req.AppId != "" {
		appId, _ := uuid.Parse(req.AppId)
		cte.SELECT.Expr = cte.SELECT.Expr.Where(
			pgtypex.Ident(cte.Left, "app_id") + " = @app_id",
		)
		cte.Params.Set("app_id", pgtype.UUID{Bytes: appId, Valid: true})
	}
	if req.Token != "" {
		const left = dep_auth_token // im_account.session_token
		err = schema.session.JoinDeps(&cte, left)
		if err != nil {
			return nil, err
		}
		cte.SELECT.Expr = cte.SELECT.Expr.Where(
			pgtypex.Ident(left, "token") + " = @token",
		)
		cte.Params.Set("token", req.Token)
	}
	if req.DeviceId != "" {
		cte.SELECT.Expr = cte.SELECT.Expr.Where(
			pgtypex.Ident(cte.Left, "device_id") + " = @device_id",
		)
		cte.Params.Set("device_id", req.DeviceId)
	}
	if req.ContactId != nil {
		// TODO
	}

	// OFFSET .. LIMIT
	if req.Page > 1 {
		if req.Size > 0 {
			OFFSET := uint64((req.Page - 1) * req.Size)
			cte.SELECT.Expr = cte.SELECT.Expr.Offset(OFFSET)
		}
	}
	if req.Size > 0 {
		LIMIT := uint64(req.Size + 1)
		cte.SELECT.Expr = cte.SELECT.Expr.Limit(LIMIT)
	}

	// PREPARE
	query, args, err := cte.ToSql()

	if err != nil {
		return nil, err
	}

	// PERFORM
	rows, err := c.dbo.Client().Query(
		req.Context, query, args...,
	)

	if err != nil {
		return nil, err
	}

	defer rows.Close()

	// FETCH
	var (
		res model.SessionList
		dts = pgtypex.DatasetScanner[model.Authorization]{
			Page: &res,
			Plan: plan,
		}
	)

	err = dts.ScanRows(rows)

	if err != nil {
		return nil, err
	}

	return &res, nil
}

// sqlRegisterDeviceQuery registers the device PUSH / VoIP PUSH subscription(s) of the session ; creates the session if not yet persisted (JWT).
var sqlRegisterDeviceQuery = pgtypex.CompactSQL(`
WITH updated AS
(
	UPDATE im_account.session SET
	  ip = coalesce(@ip, ip)   -- last address
	, user_agent = @user_agent -- last descriptor
	, push_token = coalesce(@push_token::jsonb, push_token) -- register ; NULL - keep
	, push_voip = coalesce(@push_voip::jsonb, push_voip) -- register ; NULL - keep
	WHERE id = @id -- authorized by internal session.id
	RETURNING id -- true
)
, created AS
(
	INSERT INTO im_account.session AS w
	(
		dc, ip, "name"
	, app_id, device_id, user_agent, push_token, push_voip
	, contact_id
	-- , metadata
	, created_at
	)
	SELECT
		@dc, @ip, @name
	, @app_id, @device_id, @user_agent, @push_token, @push_voip
	, @contact_id
	-- , @metadata
	, @created_at
	WHERE @id ISNULL
	ON CONFLICT (device_id, ((contact_id).id))
	DO NOTHING -- No @session_id is given -but- such ( device + contact ) exists ; hacking ?
	-- DO UPDATE SET --
	RETURNING id -- generated
)
SELECT
	(SELECT true FROM updated)
, (SELECT id FROM created)
`)

// RegisterDevice PUSH [req.Token] for given session [req.Authorization.Id]
// If not specified try to create NEW session for ( device + contact ) authorization
// without [session.token] access grant and register device PUSH [req.Token] for it
func (c *SessionStore) RegisterDevice(req store.RegisterDeviceRequest) error {

	if req.Push == nil && req.Voip == nil {
		return errors.BadRequest(
			errors.Message("device: PUSH subscription required"),
		)
	}

	jsonbPush, err := pushSubscriptionValue(req.Push)
	if err != nil {
		return err
	}
	jsonbVoip, err := pushSubscriptionValue(req.Voip)
	if err != nil {
		return err
	}

	session := req.Authorization
	// var (
	// 	createId string
	// 	updateId = session.Id
	// )
	// if updateId == "" {
	// 	// [NOTE]: Not an internal session -but- RPC authorization succeed
	// 	// - Webitel ; end-User session [access_token]
	// 	// - JWT ; app::contact issued
	// 	createId = uuid.NewString()
	// }

	// WITH device_others AS
	// (
	// 	SELECT
	// 	FROM im_account.session
	// 	LEFT JOIN UNNEST(other_uids)
	// 	WHERE device_id = @device_id
	// )
	// , others AS
	// (
	// 	UPDATE im_account.session
	// 	SET push_token = @push_token
	// 	WHERE device_id = @device_id
	// 	  AND contact_id
	// 	RETURNING true
	// )

	query, args := sqlRegisterDeviceQuery, pgx.NamedArgs{
		"dc":         session.Dc,
		"id":         zeronull.Text(session.Id), // UUID ; NULL
		"ip":         pgtypex.NetIPValue(session.IP),
		"name":       model.Coalesce(session.Name, model.SessionName(&session.Device)),
		"app_id":     zeronull.Text(session.AppId), // UUID ; NULL
		"device_id":  session.Device.Id,
		"user_agent": session.Device.App.String,
		"contact_id": (*ContactId)(session.Contact),
		// "metadata":   metadata, // json.Marshal
		"created_at": pgtypex.TimestamptzValue(&session.Date),

		"push_token": jsonbPush, // protojson.Marshal ; NULL - keep
		"push_voip":  jsonbVoip, // protojson.Marshal ; NULL - keep
		// "other_uids": ((pgtype.FlatArray[*ContactId])(req.OtherUids)),
	}

	// PERFORM
	var ok pgtype.Bool
	err = c.dbo.Client().QueryRow(
		req.Context, query, args,
	).Scan(
		// here we expect ONLY one condition to be met
		// - UPDATE: ( true, NULL )
		// - CREATE: ( false, UUID )
		&ok, pgtypex.ScanTextFunc(func(src pgtype.Text) error {
			// NULL ?
			if src.String == "" { // ~= !src.Valid // MAY {"",true}
				// NOT CREATED
				return nil
			}
			// CHECK: We must NOT reassign session.id
			if session.Id != "" {
				return fmt.Errorf("device.register(): something went wrong")
			}
			// CREATED ; bind generated id
			session.Id = src.String
			return nil
		}),
	)

	if err != nil {
		return err
	}

	// defer rows.Close()

	// if !ok {
	// 	// NOT Affected !
	// 	return pgx.ErrNoRows
	// }

	// Apply changes ..
	if req.Push != nil {
		session.Device.Push = req.Push
	}
	if req.Voip != nil {
		session.Device.Voip = req.Voip
	}

	// [ OK ]
	return nil
}

// sqlUnregisterDeviceQuery unregisters the device PUSH / VoIP PUSH subscription(s) of the session, if they match the registered ones.
var sqlUnregisterDeviceQuery = pgtypex.CompactSQL(`
WITH auth AS
(
	SELECT
	  ( @push_token::jsonb ISNULL OR NULLIF(push_token, @push_token::jsonb) ISNULL )
	  AND
	  ( @push_voip::jsonb ISNULL OR NULLIF(push_voip, @push_voip::jsonb) ISNULL )
	  AS ok
	FROM im_account.session
	WHERE id = @session_id
)
, done AS
(
	UPDATE im_account.session SET
	  push_token = CASE WHEN @push_token::jsonb NOTNULL THEN NULL ELSE push_token END
	, push_voip = CASE WHEN @push_voip::jsonb NOTNULL THEN NULL ELSE push_voip END
	WHERE id = @session_id AND (SELECT ok FROM auth)
	-- RETURNING true
)
SELECT
  (SELECT ok FROM auth)
-- , (SELECT count(*) FROM done)
`)

func (c *SessionStore) UnregisterDevice(req store.UnregisterDeviceRequest) error {

	session := req.Authorization
	if session == nil {
		// Authorization (session) required
		return nil
	}

	var sessionId pgtype.UUID
	_ = sessionId.Scan(req.Authorization.Id)
	if !sessionId.Valid {
		// Invalid Authorization (session) identifier
		return nil
	}

	if req.Push == nil && req.Voip == nil {
		return errors.BadRequest(
			errors.Message("device: PUSH subscription required"),
		)
	}

	jsonbPush, err := pushSubscriptionValue(req.Push)
	if err != nil {
		return err
	}
	jsonbVoip, err := pushSubscriptionValue(req.Voip)
	if err != nil {
		return err
	}

	// Each given (NOT NULL) subscription MUST match the current registration ;
	// unregistered (NULL) one is OK (idempotent). Not given (NULL) - keep current.
	query, args := sqlUnregisterDeviceQuery, pgx.NamedArgs{
		"session_id": sessionId, // UUID
		"push_token": jsonbPush, // protojson.Marshal ; NULL - keep
		"push_voip":  jsonbVoip, // protojson.Marshal ; NULL - keep
	}

	// PERFORM
	var (
		ok pgtype.Bool // NULL - session not found
		// rows int64
	)

	err = c.dbo.Client().QueryRow(
		req.Context, query, args,
	).Scan(
		&ok, // &rows,
	)

	if err != nil {
		return err
	}

	// defer rows.Close()

	if !ok.Bool {
		// NOT Affected !
		return errors.BadRequest(
			errors.Message("device: invalid PUSH token"),
		)
	}

	// [NOTE]: Need for publishing as a token data that was deregistered !
	// session.Device.Push = nil

	// [ OK ]
	return nil
}

// sqlSetVoipCredentialsQuery sets the SIP credentials of the session (device) ; creates the session if not yet persisted (JWT).
var sqlSetVoipCredentialsQuery = pgtypex.CompactSQL(`
WITH found AS
(
	SELECT id FROM im_account.session
	WHERE id = @id -- authorized by internal session.id
)
, created AS
(
	INSERT INTO im_account.session AS w
	(
		dc, ip, "name"
	, app_id, device_id, user_agent
	, contact_id
	, created_at
	)
	SELECT
		@dc, @ip, @name
	, @app_id, @device_id, @user_agent
	, @contact_id
	, @created_at
	WHERE @id ISNULL
	ON CONFLICT (device_id, ((contact_id).id))
	DO UPDATE SET -- same ( device + contact ) ; concurrent init ; RETURNING the existing one
	  device_id = EXCLUDED.device_id
	RETURNING id
)
, session_voip AS
(
	-- [1:1] ; issue -or- rotate
	INSERT INTO im_account.session_voip AS v
	(
		id, auth_id, secret
	, issued_at, expires_at
	)
	SELECT
		e.id, @auth_id, @secret
	, coalesce(@issued_at, now()), @expires_at
	FROM (
		SELECT id FROM found
		UNION ALL
		SELECT id FROM created
	) e
	ON CONFLICT (id) DO UPDATE SET
	  auth_id = EXCLUDED.auth_id
	, secret = EXCLUDED.secret
	, issued_at = EXCLUDED.issued_at
	, expires_at = EXCLUDED.expires_at
	RETURNING v.id
)
SELECT (SELECT id FROM session_voip)
`)

// SetVoipCredentials persists the [session.Voip] SIP credentials.
// Creates the session (device + contact) if not yet persisted.
func (c *SessionStore) SetVoipCredentials(ctx context.Context, session *model.Authorization) error {

	if session == nil || session.Device.Id == "" || session.Contact == nil {
		return errors.BadRequest(
			errors.Message("session: device and contact required"),
		)
	}

	query, args := sqlSetVoipCredentialsQuery, pgx.NamedArgs{
		"dc":         session.Dc,
		"id":         zeronull.Text(session.Id), // UUID ; NULL
		"ip":         pgtypex.NetIPValue(session.IP),
		"name":       model.Coalesce(session.Name, model.SessionName(&session.Device)),
		"app_id":     zeronull.Text(session.AppId), // UUID ; NULL
		"device_id":  session.Device.Id,
		"user_agent": session.Device.App.String,
		"contact_id": (*ContactId)(session.Contact),
		"created_at": pgtypex.TimestamptzValue(&session.Date),

		"auth_id":    session.Voip.AuthId,
		"secret":     session.Voip.Secret,
		"issued_at":  pgtypex.TimestamptzValue(&session.Voip.IssuedAt),
		"expires_at": session.Voip.ExpiresAt,
	}

	var id pgtype.Text
	err := c.dbo.Client().QueryRow(
		ctx, query, args,
	).Scan(&id)

	if err != nil {
		return err
	}

	if !id.Valid {
		// [id] given, but NOT found
		return errors.NotFound(
			errors.Message("session: not found"),
		)
	}

	// CREATED ; bind generated id
	session.Id = id.String

	// [ OK ]
	return nil
}

// pushSubscriptionValue encodes PUSH subscription as a jsonb query argument.
// nil - NULL
func pushSubscriptionValue(sub *v1.PUSHSubscription) (any, error) {
	if sub == nil {
		return nil, nil // NULL
	}
	jsonbCodec := &protojsonCodec
	data, err := jsonbCodec.Marshal(sub)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(data), nil
}

// scanPushSubscription decodes jsonb PUSH subscription column into [dst].
func scanPushSubscription(dst **v1.PUSHSubscription) any {
	return pgtypex.ScanBytesFunc(func(src []byte) error {

		if len(src) == 0 {
			*dst = nil
			return nil
		}

		data := *dst
		*dst = nil
		if data == nil {
			data = &v1.PUSHSubscription{}
		}

		jsonbCodec := &protojsonCodec
		err := jsonbCodec.Unmarshal(src, data)
		if err != nil {
			return err
		}

		*dst = data
		return nil
	})
}
