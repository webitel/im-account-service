-- +goose Up
-- +goose StatementBegin

ALTER TABLE im_account.session
  -- VoIP PUSH (incoming calls) subscription of the device (session) ;
  -- independent of the [push_token] (notifications) registration ;
  -- device bound: survives the SIP credentials revocation (session_voip).
  ADD COLUMN push_voip jsonb NULL
;

COMMENT ON COLUMN im_account.session.push_token IS 'Device PUSH (notifications) subscription';
COMMENT ON COLUMN im_account.session.push_voip IS 'Device VoIP PUSH (incoming calls) subscription';

-- SIP (calls) credentials of the device (session) ; [1:1] session.
--
-- Issued with the VoipAccount, rotated by the service ; NOT the [access_token].
-- Kept apart from the session, as the session_token is, so the frequent rotation
-- (UPDATE) and revocation (DELETE) never touch (copy) the wider session row.
-- No row - no SIP credentials ; VoIP PUSH (session.push_voip) is then useless.
CREATE TABLE im_account.session_voip
(
  id uuid NOT NULL -- session.id
, auth_id text NOT NULL -- SIP authorization username ; random ; rotated with the secret
, secret text NOT NULL -- SIP authorization password ; random
, issued_at timestamptz NOT NULL DEFAULT now()
, expires_at timestamptz NOT NULL
, CONSTRAINT session_voip_pk PRIMARY KEY (id)
, CONSTRAINT session_voip_session_fk FOREIGN KEY (id)
    REFERENCES im_account.session (id) ON DELETE CASCADE
, CONSTRAINT session_voip_auth_id UNIQUE (auth_id)
);

COMMENT ON TABLE im_account.session_voip IS 'Device (session) SIP (calls) credentials ; VoipAccount';
COMMENT ON COLUMN im_account.session_voip.id IS 'Session (device) ; session.id';
COMMENT ON COLUMN im_account.session_voip.auth_id IS 'SIP authorization username ; VoipAccount.auth_id';
COMMENT ON COLUMN im_account.session_voip.secret IS 'SIP authorization password ; VoipAccount.secret';
COMMENT ON COLUMN im_account.session_voip.expires_at IS 'SIP credentials expiration';

-- SIP subscribers (devices) of the IM external Contacts, for OpenSIPS (auth_db, usrloc).
--
-- One SIP user (AOR) per Contact and a separate SIP auth per device (session),
-- so all of the Contact devices are registered under the same AOR (parallel forking).
--
-- Lists sessions of the external Contacts, authorized either by the [access_token]
-- issued by THIS service or by the external (App) JWT, having the SIP credentials issued.
-- Webitel users and gateway (provider) contacts never get one.
-- Row exists while the SIP credentials are not expired and,
-- if the session holds an [access_token], while it is active (not revoked, not expired)
-- and has the "voip" scope granted. The external (JWT) authorization has no scope:
-- the App calls configuration decides (VoipAccount).
CREATE VIEW im_account.sip_subscriber AS
SELECT
  -- domain.id
  s.dc
  -- domain.name
, lower(d.name)::text AS realm
  -- SIP AOR: sip:{user_id}@{realm}
, rtrim(translate(encode(uuid_send((s.contact_id).id), 'base64'), '+/', '-_'), '=') AS user_id
  -- SIP auth: {auth_id} ; device (session) credentials
, v.auth_id
, md5(v.auth_id || ':' || lower(d.name) || ':' || v.secret) AS digest_ha1
  -- References
, s.id AS session_id -- im:contact@device
, (s.contact_id).id AS contact_id
, s.app_id
  -- VoIP PUSH subscription ; NULL - device does not wake up on incoming call
, s.push_voip
, v.expires_at
  -- NOT a Webitel user !
, NULL::int8 uid
FROM im_account.session s
JOIN im_account.session_voip v USING (id) -- [1:1] ; SIP credentials issued
JOIN directory.wbt_domain d ON d.dc = s.dc
LEFT JOIN im_account.session_token t ON t.id = s.id -- [1:1] ; NULL - external (JWT) authorization
WHERE (s.contact_id).id NOTNULL
  AND v.expires_at > now()
  AND (t.id ISNULL OR (
        t.revoked_at ISNULL AND (t.expires_at ISNULL OR t.expires_at > now())
        -- [access_token] "voip" scope granted ; case-sensitive (RFC 6749 §3.3)
    AND 'voip'::name = ANY(t.scope)
  ))
;

COMMENT ON VIEW im_account.sip_subscriber IS 'SIP subscribers (devices) of the IM external Contacts ; OpenSIPS auth_db';

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP VIEW IF EXISTS im_account.sip_subscriber ;

DROP TABLE IF EXISTS im_account.session_voip ;

ALTER TABLE im_account.session
  DROP COLUMN IF EXISTS push_voip
;

-- +goose StatementEnd
