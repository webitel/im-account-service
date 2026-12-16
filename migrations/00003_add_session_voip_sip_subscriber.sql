-- +goose Up
-- +goose StatementBegin

ALTER TABLE im_account.session
  -- VoIP PUSH (incoming calls) subscription of the device (session) ;
  -- independent of the [push_token] (notifications) registration.
  ADD COLUMN push_voip jsonb NULL
  -- SIP (calls) credentials of the device (session) ;
  -- issued with the VoipAccount, rotated by the service ; NOT the [access_token].
, ADD COLUMN sip_secret text NULL
, ADD COLUMN sip_expires_at timestamptz NULL
;

COMMENT ON COLUMN im_account.session.push_token IS 'Device PUSH (notifications) subscription';
COMMENT ON COLUMN im_account.session.push_voip IS 'Device VoIP PUSH (incoming calls) subscription';
COMMENT ON COLUMN im_account.session.sip_secret IS 'Device SIP (calls) password ; VoipAccount.secret';
COMMENT ON COLUMN im_account.session.sip_expires_at IS 'Device SIP (calls) password expiration';

-- SIP subscribers (devices) of the IM external Contacts, for OpenSIPS (auth_db, usrloc).
--
-- One SIP user (AOR) per Contact and a separate SIP auth per device (session),
-- so all of the Contact devices are registered under the same AOR (parallel forking).
--
-- Lists sessions of the external Contacts, authorized either by the [access_token]
-- issued by THIS service or by the external (App) JWT, having the SIP secret issued.
-- Webitel users and gateway (provider) contacts never get one.
-- Row exists while the SIP secret is not expired and,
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
  -- SIP auth: {auth_id} ; device
, s.device_id AS auth_id
, md5(s.device_id || ':' || lower(d.name) || ':' || s.sip_secret) AS digest_ha1
  -- References
, s.id AS session_id -- im:contact@device
, (s.contact_id).id AS contact_id
, s.app_id
  -- VoIP PUSH subscription ; NULL - device does not wake up on incoming call
, s.push_voip
, s.sip_expires_at AS expires_at
FROM im_account.session s
JOIN directory.wbt_domain d ON d.dc = s.dc
LEFT JOIN im_account.session_token t ON t.id = s.id -- [1:1] ; NULL - external (JWT) authorization
WHERE (s.contact_id).id NOTNULL
  AND s.sip_secret NOTNULL
  AND s.sip_expires_at > now()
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

ALTER TABLE im_account.session
  DROP COLUMN IF EXISTS sip_expires_at
, DROP COLUMN IF EXISTS sip_secret
, DROP COLUMN IF EXISTS push_voip
;

-- +goose StatementEnd
