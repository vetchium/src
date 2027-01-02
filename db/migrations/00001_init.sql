-- +goose Up

-- Application connections give up on a runaway statement, a lock wait, or a
-- transaction left open. The settings are per database: role settings are
-- cluster-wide, and parallel migrations of different databases would collide.
-- The owner role that runs migrations, db-seed, and the Playwright fixtures is
-- unaffected.
-- +goose StatementBegin
DO $$
BEGIN
    EXECUTE format('ALTER ROLE vetchium_app IN DATABASE %I SET statement_timeout = ''30s''',
        current_database());
    EXECUTE format('ALTER ROLE vetchium_app IN DATABASE %I SET lock_timeout = ''10s''',
        current_database());
    EXECUTE format('ALTER ROLE vetchium_app IN DATABASE %I SET idle_in_transaction_session_timeout = ''60s''',
        current_database());
END
$$;
-- +goose StatementEnd

-- The bootstrap creates this schema and establishes its privileges before
-- Goose runs. Keeping the idempotent declaration here also makes the migration
-- a complete schema source for tools such as sqlc.
CREATE SCHEMA IF NOT EXISTS vetchium;

CREATE DOMAIN vetchium.hub_frontend_locale AS text
CHECK (VALUE IN ('en-US', 'ta', 'de-DE'));

CREATE DOMAIN vetchium.admin_frontend_locale AS text
CHECK (VALUE IN ('en-US', 'ta', 'de-DE'));

CREATE DOMAIN vetchium.org_frontend_locale AS text
CHECK (VALUE IN ('en-US', 'ta', 'de-DE'));

-- An exact, normalized domain an Org can claim: DNS syntax with a lettered
-- last label, so an IP address or numeric name can never be claimed.
CREATE DOMAIN vetchium.org_domain AS text
CHECK (
    VALUE = lower(btrim(VALUE)) AND
    char_length(VALUE) BETWEEN 3 AND 253 AND
    VALUE ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$' AND
    VALUE ~ '\.[a-z0-9-]*[a-z][a-z0-9-]*$'
);

CREATE DOMAIN vetchium.profile_domain AS text
CHECK (
    VALUE = lower(btrim(VALUE)) AND
    char_length(VALUE) BETWEEN 3 AND 253 AND
    VALUE ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$' AND
    VALUE !~ '^[0-9]+(\.[0-9]+){3}$'
);

-- A CHECK constraint may not contain a subquery, so set-returning checks are
-- wrapped in an immutable function instead. Immutability is what lets the
-- planner use it in a constraint at all.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION vetchium.array_is_distinct(elements text[])
RETURNS boolean
LANGUAGE sql
IMMUTABLE
PARALLEL SAFE
STRICT
AS $$
    SELECT cardinality(elements) = (
        SELECT count(DISTINCT element) FROM unnest(elements) AS element
    );
$$;
-- +goose StatementEnd

-- Names the country_shard that the rest of the transaction writes
-- (CS-WRT-001). A transaction names one: a second is refused (CS-WRT-004).
-- +goose StatementBegin
CREATE FUNCTION vetchium.use_country_shard(country_shard_id integer)
RETURNS void
LANGUAGE plpgsql
AS $$
DECLARE
    -- What this transaction named. A default of the session, which a test
    -- gives its seeding connections, names nothing.
    named text := NULLIF(pg_catalog.current_setting(
        'vetchium.named_country_shard_id', true
    ), '');
BEGIN
    IF named::integer <> country_shard_id THEN
        RAISE EXCEPTION 'transaction names country_shard % and then %',
            named, country_shard_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    PERFORM pg_catalog.set_config(
        'vetchium.named_country_shard_id', country_shard_id::text, true
    ), pg_catalog.set_config(
        'vetchium.country_shard_id', country_shard_id::text, true
    );
END;
$$;
-- +goose StatementEnd

-- The default of every country_shard_id column. A pooled connection holds ''
-- after a transaction that set it, not NULL.
-- +goose StatementBegin
CREATE FUNCTION vetchium.current_country_shard_id()
RETURNS integer
LANGUAGE sql
STABLE
AS $$
    SELECT NULLIF(pg_catalog.current_setting(
        'vetchium.country_shard_id', true
    ), '')::integer;
$$;
-- +goose StatementEnd

-- Partitioned by month on created_at so retention drops whole partitions
-- (vetchium.drop_expired_partitions). The primary key leads with the
-- partition key, which it must contain; nothing references an event.
-- audit_events_default takes a row that no monthly partition holds, so an
-- audit write never fails for a missed ensure-partitions run or a backdated
-- fixture; retention never drops it.
CREATE TABLE vetchium.audit_events (
    audit_event_id uuid NOT NULL DEFAULT uuidv7(),
    tenant_id text NOT NULL,
    action text NOT NULL,
    entity_type text NOT NULL,
    entity_id text NOT NULL,
    actor_type text NOT NULL,
    actor_id text,
    -- Historical subjects survive deletion of temporary and application rows.
    subject_hub_user_did uuid,
    subject_org_did uuid,
    subject_org_user_ids uuid[] NOT NULL DEFAULT '{}',
    source text NOT NULL,
    idempotency_key text,
    payload jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT audit_events_names_not_blank CHECK (
        length(btrim(tenant_id)) > 0 AND
        length(btrim(action)) > 0 AND
        length(btrim(entity_type)) > 0 AND
        length(btrim(entity_id)) > 0 AND
        length(btrim(actor_type)) > 0 AND
        length(btrim(source)) > 0
    ),
    PRIMARY KEY (created_at, audit_event_id, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id >= 0)
) PARTITION BY RANGE (created_at);

CREATE TABLE vetchium.audit_events_default
    PARTITION OF vetchium.audit_events DEFAULT;

REVOKE UPDATE, DELETE, TRUNCATE ON vetchium.audit_events_default
    FROM vetchium_app;

CREATE TYPE vetchium.hub_user_state AS ENUM (
	'provisioning',
    'active',
    'disabled'
);

-- Plan OIDs, identical in every tenant. Ranks live only in the TypeSpec
-- contract so there is one authority for ordering.
CREATE TABLE vetchium.hub_plans (
    hub_plan_oid text PRIMARY KEY
        CHECK (hub_plan_oid ~ '^hub-[a-z0-9]+(-[a-z0-9]+)*$')
);

INSERT INTO vetchium.hub_plans (hub_plan_oid)
VALUES ('hub-free-tier'), ('hub-silver-tier');

CREATE TYPE vetchium.hub_billing_interval AS ENUM ('month', 'year');
CREATE TYPE vetchium.hub_subscription_source AS ENUM ('simulated');

CREATE TABLE vetchium.hub_users (
    hub_user_did uuid NOT NULL,
    handle text NOT NULL,
    email_address text NOT NULL,
    -- Keyed digest of email_address (GU-SIG-001), the same one the global
    -- directory holds a claim for; the key never reaches this database.
    email_digest bytea NOT NULL CHECK (octet_length(email_digest) = 32),
    display_name text NOT NULL,
    biography text,
    profile_alias text,
    alias_last_changed_at timestamptz,
    profile_version bigint NOT NULL DEFAULT 1,
    password_hash text NOT NULL,
    hub_user_state vetchium.hub_user_state NOT NULL DEFAULT 'active',
    preferred_language vetchium.hub_frontend_locale NOT NULL DEFAULT 'en-US',
    resident_country text NOT NULL,
    preferred_job_countries text[] NOT NULL DEFAULT '{}',
    CONSTRAINT hub_users_job_countries_check CHECK (
        cardinality(preferred_job_countries) <= 10 AND
        array_position(preferred_job_countries, NULL) IS NULL AND
        vetchium.array_is_distinct(preferred_job_countries)
    ),
    -- Job-search preferences (PROF-JOB-001); never part of a profile view.
    ideal_job text,
    looking_for_job boolean NOT NULL DEFAULT false,
    job_search_prompt_dismissed_at timestamptz,
    CONSTRAINT hub_users_ideal_job_check CHECK (
        ideal_job IS NULL OR (
            ideal_job = btrim(ideal_job) AND
            char_length(ideal_job) BETWEEN 1 AND 2000
        )
    ),
    totp_secret_ciphertext bytea,
    totp_enabled boolean NOT NULL DEFAULT false,
    totp_last_timestep bigint,
    last_login_at timestamptz,
    hub_plan_oid text NOT NULL REFERENCES vetchium.hub_plans (hub_plan_oid),
    subscription_billing_interval vetchium.hub_billing_interval,
    subscription_anchor_at timestamptz,
    subscription_period_start timestamptz,
    subscription_period_end timestamptz,
    scheduled_hub_plan_oid text REFERENCES vetchium.hub_plans (hub_plan_oid),
    scheduled_billing_interval vetchium.hub_billing_interval,
    -- "Agencies may send me chat requests" (MKT-REQ-008). Its version orders the state
    -- the agency tenants keep on their Contacts (MKT-DAT-006).
    agencies_may_message boolean NOT NULL DEFAULT true,
    agencies_may_message_version bigint NOT NULL DEFAULT 1
        CHECK (agencies_may_message_version >= 1),
    subscription_cancels_at_period_end boolean NOT NULL GENERATED ALWAYS AS (
        COALESCE(scheduled_hub_plan_oid = 'hub-free-tier', false)
    ) STORED,
    subscription_source vetchium.hub_subscription_source NOT NULL
        DEFAULT 'simulated',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT hub_users_handle_key UNIQUE (handle),
    CONSTRAINT hub_users_email_address_key UNIQUE (email_address),
    CONSTRAINT hub_users_email_digest_key UNIQUE (email_digest),
    CONSTRAINT hub_users_did_uuidv7_check CHECK (
        substring(hub_user_did::text FROM 15 FOR 1) = '7'
    ),
    CONSTRAINT hub_users_handle_check CHECK (
        handle ~ '^[a-z0-9]{8}-[0-9a-hjkmnp-tv-z]{11}$'
    ),
    CONSTRAINT hub_users_email_address_normalized CHECK (
        email_address = lower(btrim(email_address)) AND
        length(email_address) > 0
    ),
    CONSTRAINT hub_users_display_name_check CHECK (
        display_name = btrim(display_name) AND
        length(btrim(display_name)) BETWEEN 1 AND 200
    ),
    CONSTRAINT hub_users_biography_check CHECK (
        biography IS NULL OR (
            biography = btrim(biography) AND
            char_length(biography) BETWEEN 1 AND 2000
        )
    ),
    CONSTRAINT hub_users_profile_alias_key UNIQUE (profile_alias),
    CONSTRAINT hub_users_profile_alias_check CHECK (
        profile_alias IS NULL OR (
            char_length(profile_alias) BETWEEN 3 AND 30 AND
            profile_alias ~ '^[a-z][a-z0-9-]*[a-z0-9]$' AND
            profile_alias !~ '--' AND
            profile_alias !~ '^[a-z0-9]{8}-[0-9a-hjkmnp-tv-z]{11}$' AND
            profile_alias NOT IN (
                'api', 'admin', 'auth', 'help', 'jobs', 'login', 'logout',
                'media', 'org', 'privacy', 'settings', 'signup', 'support',
                'terms', 'u'
            )
        )
    ),
    CONSTRAINT hub_users_profile_version_check CHECK (profile_version > 0),
    CONSTRAINT hub_users_password_hash_not_blank CHECK (
        length(password_hash) > 0
    ),
    CONSTRAINT hub_users_resident_country_check CHECK (
        resident_country ~ '^[A-Z]{2}$'
    ),
    CONSTRAINT hub_users_totp_consistent CHECK (
        totp_enabled = (totp_secret_ciphertext IS NOT NULL)
    ),
    CONSTRAINT hub_users_timestamps_ordered CHECK (
        updated_at >= created_at
    ),
    -- Two explicit branches, so a partially null row cannot pass as SQL
    -- UNKNOWN.
    CONSTRAINT hub_users_free_plan_has_no_period CHECK (
        (hub_plan_oid = 'hub-free-tier'
            AND subscription_billing_interval IS NULL
            AND subscription_anchor_at IS NULL
            AND subscription_period_start IS NULL
            AND subscription_period_end IS NULL)
        OR (hub_plan_oid <> 'hub-free-tier'
            AND subscription_billing_interval IS NOT NULL
            AND subscription_anchor_at IS NOT NULL
            AND subscription_period_start IS NOT NULL
            AND subscription_period_end IS NOT NULL)
    ),
    -- On a free row every operand is null, so the expression is UNKNOWN and
    -- the row passes; the presence constraint above governs free rows. On a
    -- paid row that constraint makes every operand non-null, so this
    -- comparison is always determined.
    CONSTRAINT hub_users_subscription_period_ordered CHECK (
        subscription_anchor_at <= subscription_period_start
        AND subscription_period_start < subscription_period_end
    ),
    -- Three explicit, null-determined branches: no schedule; a scheduled
    -- cancellation on a paid plan; a scheduled paid change on a paid plan
    -- that differs from the current plan and interval.
    CONSTRAINT hub_users_scheduled_plan_consistent CHECK (
        (scheduled_hub_plan_oid IS NULL
            AND scheduled_billing_interval IS NULL)
        OR (scheduled_hub_plan_oid IS NOT NULL
            AND scheduled_hub_plan_oid = 'hub-free-tier'
            AND scheduled_billing_interval IS NULL
            AND hub_plan_oid <> 'hub-free-tier')
        OR (scheduled_hub_plan_oid IS NOT NULL
            AND scheduled_hub_plan_oid <> 'hub-free-tier'
            AND scheduled_billing_interval IS NOT NULL
            AND hub_plan_oid <> 'hub-free-tier'
            AND (scheduled_hub_plan_oid, scheduled_billing_interval)
                IS DISTINCT FROM (hub_plan_oid, subscription_billing_interval))
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (hub_user_did, country_shard_id),
    UNIQUE (hub_user_did)
);

-- The scan of the subscription-ending warning.
CREATE INDEX hub_users_ending_subscription_idx
    ON vetchium.hub_users (
        country_shard_id, subscription_period_end, hub_user_did
    )
    WHERE hub_user_state = 'active'
        AND hub_plan_oid <> 'hub-free-tier'
        AND scheduled_hub_plan_oid IS NOT NULL;

CREATE TYPE vetchium.hub_subscription_notice_lead AS ENUM ('seven_day', 'one_day');

-- One row per (user, period end, lead time) ever warned. The unique
-- constraint is what makes a warning idempotent under a retried or repeated
-- worker tick: the insert is attempted with ON CONFLICT DO NOTHING rather
-- than guarded by a preceding read.
CREATE TABLE vetchium.hub_subscription_expiry_notices (
    hub_subscription_expiry_notice_id uuid NOT NULL
        DEFAULT gen_random_uuid(),
    hub_user_did uuid NOT NULL,
    period_end timestamptz NOT NULL,
    lead_time vetchium.hub_subscription_notice_lead NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT hub_subscription_expiry_notices_key UNIQUE (
        hub_user_did, period_end, lead_time
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (hub_subscription_expiry_notice_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);

CREATE TYPE vetchium.hub_profile_picture_format AS ENUM ('jpeg', 'png');
CREATE TYPE vetchium.hub_profile_picture_state AS ENUM (
    'uploading',
    'active',
    'pending_delete'
);

CREATE TABLE vetchium.hub_profile_picture_objects (
    object_id uuid NOT NULL DEFAULT gen_random_uuid(),
    hub_user_did uuid NOT NULL,
    format vetchium.hub_profile_picture_format NOT NULL,
    byte_size integer NOT NULL CHECK (byte_size BETWEEN 1 AND 8388608),
    width integer NOT NULL CHECK (width BETWEEN 400 AND 7680),
    height integer NOT NULL CHECK (height BETWEEN 400 AND 7680),
    content_sha256 bytea NOT NULL CHECK (octet_length(content_sha256) = 32),
    state vetchium.hub_profile_picture_state NOT NULL DEFAULT 'uploading',
    attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    lease_token uuid,
    leased_until timestamptz,
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now(),
    upload_expires_at timestamptz,
    delete_requested_at timestamptz,
    CONSTRAINT hub_profile_picture_objects_dimensions_check CHECK (
        LEAST(width, height) <= 4320 AND
        width::bigint * height::bigint <= 33177600
    ),
    CONSTRAINT hub_profile_picture_objects_state_check CHECK (
        (state = 'uploading' AND upload_expires_at IS NOT NULL AND
            delete_requested_at IS NULL) OR
        (state = 'active' AND upload_expires_at IS NULL AND
            delete_requested_at IS NULL) OR
        (state = 'pending_delete' AND upload_expires_at IS NULL AND
            delete_requested_at IS NOT NULL)
    ),
    CONSTRAINT hub_profile_picture_objects_lease_check CHECK (
        (lease_token IS NULL) = (leased_until IS NULL)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (object_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);

CREATE UNIQUE INDEX hub_profile_picture_objects_active_user_idx
    ON vetchium.hub_profile_picture_objects (hub_user_did)
    WHERE state = 'active';

CREATE UNIQUE INDEX hub_profile_picture_objects_uploading_user_idx
    ON vetchium.hub_profile_picture_objects (hub_user_did)
    WHERE state = 'uploading';

CREATE TABLE vetchium.hub_professional_emails (
    professional_email_id uuid NOT NULL DEFAULT gen_random_uuid(),
    hub_user_did uuid NOT NULL,
    email_address text NOT NULL,
    domain vetchium.profile_domain NOT NULL,
    first_verified_at timestamptz,
    last_verified_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT hub_professional_emails_user_domain_key UNIQUE (
        hub_user_did, domain
    ),
    CONSTRAINT hub_professional_emails_user_address_key UNIQUE (
        hub_user_did, email_address
    ),
    CONSTRAINT hub_professional_emails_address_check CHECK (
        email_address = lower(btrim(email_address)) AND
        email_address LIKE '%@' || domain AND
        char_length(email_address) <= 320
    ),
    CONSTRAINT hub_professional_emails_verification_check CHECK (
        (first_verified_at IS NULL AND last_verified_at IS NULL) OR
        (first_verified_at IS NOT NULL AND
            last_verified_at >= first_verified_at)
    ),
    CONSTRAINT hub_professional_emails_timestamps_check CHECK (
        updated_at >= created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (professional_email_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);

CREATE TABLE vetchium.hub_professional_email_challenges (
    challenge_id uuid NOT NULL DEFAULT gen_random_uuid(),
    professional_email_id uuid NOT NULL,
    code_hash bytea NOT NULL CHECK (octet_length(code_hash) = 32),
    attempt_count integer NOT NULL DEFAULT 0
        CHECK (attempt_count BETWEEN 0 AND 5),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    superseded_at timestamptz,
    CONSTRAINT hub_professional_email_challenges_expiry_check CHECK (
        expires_at > created_at
    ),
    CONSTRAINT hub_professional_email_challenges_result_check CHECK (
        NOT (consumed_at IS NOT NULL AND superseded_at IS NOT NULL)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (challenge_id, country_shard_id),
    FOREIGN KEY (professional_email_id, country_shard_id)
        REFERENCES vetchium.hub_professional_emails
            (professional_email_id, country_shard_id)
        ON DELETE CASCADE
);

CREATE UNIQUE INDEX hub_professional_email_challenges_active_email_idx
    ON vetchium.hub_professional_email_challenges (professional_email_id)
    WHERE consumed_at IS NULL AND superseded_at IS NULL AND attempt_count < 5;

CREATE TABLE vetchium.hub_work_experiences (
    work_experience_id uuid NOT NULL DEFAULT gen_random_uuid(),
    hub_user_did uuid NOT NULL,
    employer_domain vetchium.profile_domain NOT NULL,
    job_title text NOT NULL,
    start_month date NOT NULL,
    end_month date,
    location text,
    description text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT hub_work_experiences_title_check CHECK (
        job_title = btrim(job_title) AND char_length(job_title) BETWEEN 1 AND 200
    ),
    CONSTRAINT hub_work_experiences_location_check CHECK (
        location IS NULL OR (
            location = btrim(location) AND char_length(location) BETWEEN 1 AND 200
        )
    ),
    CONSTRAINT hub_work_experiences_description_check CHECK (
        description IS NULL OR (
            description = btrim(description) AND
            char_length(description) BETWEEN 1 AND 2000
        )
    ),
    CONSTRAINT hub_work_experiences_months_check CHECK (
        start_month >= DATE '1900-01-01' AND
        start_month = date_trunc('month', start_month)::date AND
        (end_month IS NULL OR (
            end_month >= start_month AND
            end_month = date_trunc('month', end_month)::date
        ))
    ),
    CONSTRAINT hub_work_experiences_timestamps_check CHECK (
        updated_at >= created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (work_experience_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);

CREATE INDEX hub_work_experiences_user_idx
    ON vetchium.hub_work_experiences (hub_user_did);

CREATE TABLE vetchium.hub_certifications (
    certification_id uuid NOT NULL DEFAULT gen_random_uuid(),
    hub_user_did uuid NOT NULL,
    title text NOT NULL,
    credential_url text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT hub_certifications_title_check CHECK (
        title = btrim(title) AND char_length(title) BETWEEN 1 AND 200
    ),
    CONSTRAINT hub_certifications_url_check CHECK (
        char_length(credential_url) BETWEEN 9 AND 2048 AND
        credential_url ~ '^https://[^/?#@[:space:]]+(/[^#[:space:]]*)?$' AND
        credential_url !~ '[^ -~]'
    ),
    CONSTRAINT hub_certifications_timestamps_check CHECK (
        updated_at >= created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (certification_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);

CREATE INDEX hub_certifications_user_idx
    ON vetchium.hub_certifications (hub_user_did);

CREATE TABLE vetchium.hub_websites (
    website_id uuid NOT NULL DEFAULT gen_random_uuid(),
    hub_user_did uuid NOT NULL,
    website_url text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    -- The API stores the normalized form (lowercase scheme and host, no
    -- trailing slash without a query), so this uniqueness is per profile link.
    CONSTRAINT hub_websites_user_url_key UNIQUE (hub_user_did, website_url),
    CONSTRAINT hub_websites_url_check CHECK (
        char_length(website_url) BETWEEN 11 AND 2048 AND
        website_url ~ (
            '^https://[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?' ||
            '(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+' ||
            '(:[0-9]{1,5})?(/[^#[:space:]]*)?$'
        ) AND
        website_url !~ '[^ -~]' AND
        website_url !~ '^[^?]*/$' AND
        website_url !~ '^https://[0-9]+(\.[0-9]+){3}(:[0-9]{1,5})?(/|$)'
    ),
    CONSTRAINT hub_websites_timestamps_check CHECK (
        updated_at >= created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (website_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);

CREATE TYPE vetchium.hub_language_ability_kind AS ENUM (
    'speaking',
    'reading',
    'writing'
);

CREATE TABLE vetchium.hub_language_abilities (
    hub_user_did uuid NOT NULL,
    ability vetchium.hub_language_ability_kind NOT NULL,
    language_tag text NOT NULL CHECK (language_tag ~ '^[a-z]{2,3}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (hub_user_did, ability, language_tag, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);

CREATE TABLE vetchium.hub_educational_qualifications (
    educational_qualification_id uuid NOT NULL DEFAULT gen_random_uuid(),
    hub_user_did uuid NOT NULL,
    institution_domain vetchium.profile_domain NOT NULL,
    degree text NOT NULL,
    title text,
    supporting_text text,
    start_month date,
    end_month date,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT hub_educational_qualifications_degree_check CHECK (
        degree = btrim(degree) AND char_length(degree) BETWEEN 1 AND 200
    ),
    CONSTRAINT hub_educational_qualifications_title_check CHECK (
        title IS NULL OR (
            title = btrim(title) AND char_length(title) BETWEEN 1 AND 200
        )
    ),
    CONSTRAINT hub_educational_qualifications_supporting_text_check CHECK (
        supporting_text IS NULL OR (
            supporting_text = btrim(supporting_text) AND
            char_length(supporting_text) BETWEEN 1 AND 249
        )
    ),
    CONSTRAINT hub_educational_qualifications_months_check CHECK (
        (start_month IS NULL OR (
            start_month >= DATE '1900-01-01' AND
            start_month = date_trunc('month', start_month)::date
        )) AND
        (end_month IS NULL OR (
            end_month >= DATE '1900-01-01' AND
            end_month = date_trunc('month', end_month)::date
        )) AND
        (start_month IS NULL OR end_month IS NULL OR end_month >= start_month)
    ),
    CONSTRAINT hub_educational_qualifications_timestamps_check CHECK (
        updated_at >= created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (educational_qualification_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);

CREATE INDEX hub_educational_qualifications_user_idx
    ON vetchium.hub_educational_qualifications (hub_user_did);

-- Serialize bounded profile-entry inserts through the owner row. The API also
-- checks limits to return a useful problem, while these triggers preserve the
-- invariant under concurrent requests and non-HTTP maintenance paths.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION vetchium.enforce_hub_profile_entry_limit()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
    existing_count integer;
    maximum_count integer := TG_ARGV[0]::integer;
BEGIN
    PERFORM 1
    FROM vetchium.hub_users
    WHERE hub_user_did = NEW.hub_user_did
    FOR NO KEY UPDATE;

    IF TG_NARGS = 2 AND TG_ARGV[1] = 'ability' THEN
        EXECUTE format(
            'SELECT count(*) FROM %I.%I WHERE hub_user_did = $1 AND ability = $2',
            TG_TABLE_SCHEMA,
            TG_TABLE_NAME
        ) INTO existing_count USING NEW.hub_user_did, NEW.ability;
    ELSE
        EXECUTE format(
            'SELECT count(*) FROM %I.%I WHERE hub_user_did = $1',
            TG_TABLE_SCHEMA,
            TG_TABLE_NAME
        ) INTO existing_count USING NEW.hub_user_did;
    END IF;

    IF existing_count >= maximum_count THEN
        RAISE EXCEPTION '% profile entry limit is %', TG_TABLE_NAME, maximum_count
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER hub_professional_emails_limit
BEFORE INSERT ON vetchium.hub_professional_emails
FOR EACH ROW EXECUTE FUNCTION vetchium.enforce_hub_profile_entry_limit('10');

CREATE TRIGGER hub_work_experiences_limit
BEFORE INSERT ON vetchium.hub_work_experiences
FOR EACH ROW EXECUTE FUNCTION vetchium.enforce_hub_profile_entry_limit('50');

CREATE TRIGGER hub_certifications_limit
BEFORE INSERT ON vetchium.hub_certifications
FOR EACH ROW EXECUTE FUNCTION vetchium.enforce_hub_profile_entry_limit('50');

CREATE TRIGGER hub_websites_limit
BEFORE INSERT ON vetchium.hub_websites
FOR EACH ROW EXECUTE FUNCTION vetchium.enforce_hub_profile_entry_limit('10');

CREATE TRIGGER hub_language_abilities_limit
BEFORE INSERT ON vetchium.hub_language_abilities
FOR EACH ROW EXECUTE FUNCTION
    vetchium.enforce_hub_profile_entry_limit('25', 'ability');

CREATE TRIGGER hub_educational_qualifications_limit
BEFORE INSERT ON vetchium.hub_educational_qualifications
FOR EACH ROW EXECUTE FUNCTION vetchium.enforce_hub_profile_entry_limit('30');

CREATE TYPE vetchium.federation_operation_state AS ENUM (
    'pending',
    'succeeded',
    'failed'
);

CREATE TABLE vetchium.federation_operations (
    operation_id uuid NOT NULL,
    command_id uuid NOT NULL UNIQUE,
    kind text NOT NULL CHECK (length(btrim(kind)) BETWEEN 1 AND 100),
    -- 'tenant' commands go to the home tenant of the authority principal,
    -- re-resolved on every attempt, so no tenant id is stored.
    target_authority text NOT NULL CHECK (
        target_authority IN ('global-directory', 'tenant')
    ),
    aggregate_id text NOT NULL CHECK (length(btrim(aggregate_id)) > 0),
    owner_principal_type text NOT NULL CHECK (
        owner_principal_type IN ('hub_user', 'org_user', 'admin', 'system')
    ),
    owner_principal_id text NOT NULL CHECK (
        length(btrim(owner_principal_id)) BETWEEN 1 AND 100
    ),
    idempotency_key text NOT NULL,
    request_digest bytea NOT NULL CHECK (octet_length(request_digest) = 32),
    payload_bytes bytea NOT NULL,
    state vetchium.federation_operation_state NOT NULL DEFAULT 'pending',
    response_status integer,
    response_ciphertext bytea,
    attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    expires_at timestamptz NOT NULL,
    authority_principal_type text CHECK (
        authority_principal_type IN ('hub_user', 'org')
    ),
    authority_principal_did uuid,
    CONSTRAINT federation_operations_authority_check CHECK (
        (target_authority = 'tenant' AND authority_principal_type IS NOT NULL
            AND authority_principal_did IS NOT NULL) OR
        (target_authority = 'global-directory'
            AND authority_principal_type IS NULL
            AND authority_principal_did IS NULL)
    ),
    CONSTRAINT federation_operations_idempotency_key UNIQUE (
        kind, aggregate_id, idempotency_key
    ),
    CONSTRAINT federation_operations_result_check CHECK (
        (state = 'pending' AND response_status IS NULL AND
            response_ciphertext IS NULL AND completed_at IS NULL) OR
        (state IN ('succeeded', 'failed') AND response_status IS NOT NULL AND
            response_ciphertext IS NOT NULL AND completed_at IS NOT NULL)
    ),
    CONSTRAINT federation_operations_timestamps_check CHECK (
        updated_at >= created_at AND expires_at > created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (operation_id, country_shard_id),
    UNIQUE (operation_id)
);

CREATE INDEX federation_operations_recoverable_commands_idx
    ON vetchium.federation_operations (
        country_shard_id, next_attempt_at, created_at, operation_id
    )
    WHERE state = 'pending' AND target_authority = 'tenant';

-- The retention job prunes resolved operations once they expire.
CREATE INDEX federation_operations_expired_idx
    ON vetchium.federation_operations (expires_at)
    WHERE state IN ('succeeded', 'failed');

CREATE TABLE vetchium.federation_command_ledger (
    command_id uuid NOT NULL,
    source_country_shard_id integer NOT NULL
        CHECK (source_country_shard_id > 0),
    kind text NOT NULL CHECK (length(btrim(kind)) BETWEEN 1 AND 100),
    aggregate_id text NOT NULL CHECK (length(btrim(aggregate_id)) > 0),
    request_digest bytea NOT NULL CHECK (octet_length(request_digest) = 32),
    response_status integer NOT NULL CHECK (response_status BETWEEN 200 AND 599),
    response_body bytea NOT NULL,
    completed_at timestamptz NOT NULL DEFAULT now(),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (command_id, country_shard_id)
);

-- Effects of committed authoritative changes, delivered at least once to the
-- home tenant of the destination principal, re-resolved on every attempt.
-- payload_bytes keeps the enqueued JSON byte for byte; jsonb would rewrite
-- it. A delivered row leaves for federation_outbox_history, so the table
-- holds only pending and failed rows.
CREATE TABLE vetchium.federation_outbox (
    event_id uuid NOT NULL,
    kind text NOT NULL CHECK (length(btrim(kind)) BETWEEN 1 AND 100),
    destination_principal_type text NOT NULL CHECK (
        destination_principal_type IN ('hub_user', 'org', 'country_shard')
    ),
    destination_principal_did uuid,
    -- Set for a country_shard destination: one event of a post for each
    -- number (hub-timeline-post-added) names the number, not a principal.
    destination_country_shard_id integer
        CHECK (destination_country_shard_id > 0),
    aggregate_type text NOT NULL CHECK (
        length(btrim(aggregate_type)) BETWEEN 1 AND 100
    ),
    aggregate_id text NOT NULL CHECK (
        length(btrim(aggregate_id)) BETWEEN 1 AND 200
    ),
    aggregate_version bigint NOT NULL CHECK (aggregate_version > 0),
    payload_bytes bytea NOT NULL,
    attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    lease_token uuid,
    leased_until timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    failed_at timestamptz,
    last_error text,
    CONSTRAINT federation_outbox_lease_check CHECK (
        (lease_token IS NULL) = (leased_until IS NULL)
    ),
    CONSTRAINT federation_outbox_destination_check CHECK (
        (destination_principal_type = 'country_shard')
            = (destination_country_shard_id IS NOT NULL)
        AND (destination_principal_type = 'country_shard')
            = (destination_principal_did IS NULL)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (event_id, country_shard_id)
);

CREATE INDEX federation_outbox_due_idx
    ON vetchium.federation_outbox
        (country_shard_id, next_attempt_at, created_at, event_id)
    WHERE failed_at IS NULL;

-- The retention job prunes failed rows by the time they failed, and pending
-- rows that no deliverer settled by their age.
CREATE INDEX federation_outbox_failed_idx
    ON vetchium.federation_outbox (failed_at)
    WHERE failed_at IS NOT NULL;
CREATE INDEX federation_outbox_stalled_idx
    ON vetchium.federation_outbox (created_at)
    WHERE failed_at IS NULL;

-- The reap-hub-relationships job asks whether an event for a pair is still
-- undelivered (PST-REL-015).
CREATE INDEX federation_outbox_undelivered_aggregate_idx
    ON vetchium.federation_outbox (kind, destination_principal_did, aggregate_id)
    WHERE failed_at IS NULL;

-- What an operator needs to trace a delivered event: no payload, which may
-- carry personal data and which nothing reads once the event is delivered.
-- The primary key leads with event_id for lookups; the partition key
-- delivered_at must be part of it.
CREATE TABLE vetchium.federation_outbox_history (
    event_id uuid NOT NULL,
    kind text NOT NULL,
    destination_principal_type text NOT NULL,
    destination_principal_did uuid,
    destination_country_shard_id integer,
    aggregate_type text NOT NULL,
    aggregate_id text NOT NULL,
    aggregate_version bigint NOT NULL,
    attempt_count integer NOT NULL,
    enqueued_at timestamptz NOT NULL,
    delivered_at timestamptz NOT NULL,
    -- The receiver's answer.
    outcome text NOT NULL CHECK (
        outcome IN ('applied', 'superseded', 'duplicate')
    ),
    PRIMARY KEY (event_id, delivered_at, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0)
) PARTITION BY RANGE (delivered_at);

REVOKE UPDATE, DELETE, TRUNCATE ON vetchium.federation_outbox_history
    FROM vetchium_app;

-- Takes a row that no monthly partition holds, so a lapsed ensure-partitions
-- job never stops delivery; retention never drops it.
CREATE TABLE vetchium.federation_outbox_history_default
    PARTITION OF vetchium.federation_outbox_history DEFAULT;

REVOKE UPDATE, DELETE, TRUNCATE ON vetchium.federation_outbox_history_default
    FROM vetchium_app;

-- The application role has no DDL rights, so a job asks this function, which
-- runs as the table owner, to create the partitions of a monthly-partitioned
-- table. Months are UTC calendar months. The allowlist is the only table list
-- (vetchium.drop_expired_partitions repeats it); add a table to both when it
-- becomes partitioned by month. Default privileges would let the application
-- role update and delete rows of a new partition directly, so the function
-- revokes them.
--
-- A partition is built as a standalone table and then attached: ATTACH takes
-- a lighter lock on the parent than CREATE ... PARTITION OF, and the 1 s lock
-- timeout makes a busy parent fail the job fast instead of queueing every
-- audited write behind it; the job retries on its next run. A month whose
-- range already holds rows in the default partition cannot be attached; it is
-- skipped with a warning, and the job reports the default partition's rows.
-- +goose StatementBegin
CREATE FUNCTION vetchium.ensure_monthly_partitions(
    parent regclass, months_ahead integer
)
RETURNS integer
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
SET lock_timeout = '1s'
AS $$
DECLARE
    month_start timestamp;
    range_start timestamptz;
    range_end timestamptz;
    parent_name text;
    key_column text;
    partition_name text;
    stranded boolean;
    created integer := 0;
BEGIN
    IF parent NOT IN (
        'vetchium.federation_outbox_history'::regclass,
        'vetchium.audit_events'::regclass
    ) THEN
        RAISE EXCEPTION '% is not partitioned by month', parent
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    IF months_ahead IS NULL OR months_ahead NOT BETWEEN 0 AND 12 THEN
        RAISE EXCEPTION 'months_ahead must be between 0 and 12'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    SELECT relname INTO parent_name FROM pg_class WHERE oid = parent;
    key_column := CASE parent_name
        WHEN 'audit_events' THEN 'created_at'
        ELSE 'delivered_at'
    END;
    FOR offset_months IN 0..months_ahead LOOP
        month_start := date_trunc('month', now() AT TIME ZONE 'UTC')
            + make_interval(months => offset_months);
        range_start := month_start AT TIME ZONE 'UTC';
        range_end := (month_start + interval '1 month') AT TIME ZONE 'UTC';
        partition_name := pg_catalog.format(
            '%s_%s', parent_name, to_char(month_start, 'YYYY_MM')
        );
        CONTINUE WHEN to_regclass(
            pg_catalog.format('vetchium.%I', partition_name)
        ) IS NOT NULL;
        EXECUTE pg_catalog.format(
            'SELECT EXISTS (SELECT 1 FROM vetchium.%I '
            'WHERE %I >= %L AND %I < %L)',
            parent_name || '_default', key_column, range_start,
            key_column, range_end
        ) INTO stranded;
        IF stranded THEN
            RAISE WARNING '%_default holds rows of %; skipping the partition',
                parent_name, to_char(month_start, 'YYYY-MM');
            CONTINUE;
        END IF;
        EXECUTE pg_catalog.format(
            'CREATE TABLE vetchium.%I (LIKE %s INCLUDING ALL)',
            partition_name, parent
        );
        EXECUTE pg_catalog.format(
            'REVOKE UPDATE, DELETE, TRUNCATE ON vetchium.%I FROM vetchium_app',
            partition_name
        );
        EXECUTE pg_catalog.format(
            'ALTER TABLE %s ATTACH PARTITION vetchium.%I '
            'FOR VALUES FROM (%L) TO (%L)',
            parent, partition_name, range_start, range_end
        );
        created := created + 1;
    END LOOP;
    RETURN created;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION vetchium.ensure_monthly_partitions(regclass, integer)
    FROM PUBLIC;
GRANT EXECUTE ON FUNCTION vetchium.ensure_monthly_partitions(regclass, integer)
    TO vetchium_app;

-- Drops the monthly partitions of an allowlisted table whose whole range ends
-- at or before older_than, which is how retention removes rows the application
-- role cannot delete. Each drop writes one audit event for audited_tenant in
-- the same transaction, naming the partition and its range. A partition that
-- holds the present never qualifies, and the default partition has no range.
-- older_than must be at least 90 days in the past, so a misconfigured
-- retention cannot drop recent history; the 1 s lock timeout makes a busy
-- parent fail the job fast, and it retries on its next run.
-- +goose StatementBegin
CREATE FUNCTION vetchium.drop_expired_partitions(
    parent regclass, older_than timestamptz, audited_tenant text
)
RETURNS integer
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
SET lock_timeout = '1s'
AS $$
DECLARE
    expired record;
    range_start timestamptz;
    range_end timestamptz;
    dropped integer := 0;
BEGIN
    IF parent NOT IN (
        'vetchium.federation_outbox_history'::regclass,
        'vetchium.audit_events'::regclass
    ) THEN
        RAISE EXCEPTION '% is not partitioned by month', parent
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    IF older_than IS NULL OR older_than > now() - interval '90 days' THEN
        RAISE EXCEPTION 'older_than must be at least 90 days in the past'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    -- The database stores no tenant identity to compare with, so the check is
    -- the tenant id syntax; the caller passes its configured tenant.
    IF audited_tenant IS NULL OR audited_tenant !~ '^[a-z][a-z0-9]{2,15}$' THEN
        RAISE EXCEPTION 'audited_tenant must be a tenant id'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    FOR expired IN
        SELECT child.oid::regclass AS partition, child.relname AS name,
            pg_catalog.pg_get_expr(child.relpartbound, child.oid) AS bound
        FROM pg_catalog.pg_inherits AS link
        JOIN pg_catalog.pg_class AS child ON child.oid = link.inhrelid
        WHERE link.inhparent = parent
        ORDER BY child.relname
    LOOP
        range_start := substring(
            expired.bound FROM 'FROM \(''([^'']+)''\)'
        )::timestamptz;
        range_end := substring(
            expired.bound FROM 'TO \(''([^'']+)''\)'
        )::timestamptz;
        CONTINUE WHEN range_end IS NULL OR range_end > older_than;
        -- A dropped partition belongs to no account (CS-TBL-002).
        INSERT INTO vetchium.audit_events (
            tenant_id, action, entity_type, entity_id, actor_type, actor_id,
            source, payload, country_shard_id
        ) VALUES (
            audited_tenant, 'database.partition.dropped', 'database_partition',
            expired.name, 'worker', 'workers', 'workers',
            pg_catalog.jsonb_build_object(
                'schema_version', 1,
                'parent', (SELECT relname FROM pg_catalog.pg_class
                    WHERE oid = parent),
                'partition', expired.name,
                'range_start', range_start, 'range_end', range_end
            ), 0
        );
        EXECUTE pg_catalog.format('DROP TABLE %s', expired.partition);
        dropped := dropped + 1;
    END LOOP;
    RETURN dropped;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION vetchium.drop_expired_partitions(
    regclass, timestamptz, text
) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION vetchium.drop_expired_partitions(
    regclass, timestamptz, text
) TO vetchium_app;

SELECT vetchium.ensure_monthly_partitions(
    'vetchium.federation_outbox_history', 3
);
SELECT vetchium.ensure_monthly_partitions('vetchium.audit_events', 3);

-- One receipt per event ever received, so a redelivery is a no-op.
CREATE TABLE vetchium.federation_inbox (
    event_id uuid NOT NULL,
    source_country_shard_id integer NOT NULL
        CHECK (source_country_shard_id > 0),
    kind text NOT NULL CHECK (length(btrim(kind)) BETWEEN 1 AND 100),
    aggregate_type text NOT NULL CHECK (length(btrim(aggregate_type)) > 0),
    aggregate_id text NOT NULL CHECK (length(btrim(aggregate_id)) > 0),
    aggregate_version bigint NOT NULL CHECK (aggregate_version > 0),
    payload_digest bytea NOT NULL CHECK (octet_length(payload_digest) = 32),
    -- false when a newer version of the aggregate had already been applied.
    applied boolean NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now(),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (event_id, country_shard_id)
);

-- The retention job prunes receipts by age.
CREATE INDEX federation_inbox_received_idx
    ON vetchium.federation_inbox (received_at);

-- The newest aggregate version applied per event kind, destination principal,
-- and origin account, so an older event never overwrites newer state. Kind and
-- destination are part of the key because one aggregate change may feed
-- several projections. The origin is part of it so that one account's version
-- never supersedes another account's later event.
CREATE TABLE vetchium.federation_event_watermarks (
    kind text NOT NULL CHECK (length(btrim(kind)) BETWEEN 1 AND 100),
    destination_principal_did uuid NOT NULL,
    origin_principal_did uuid NOT NULL,
    aggregate_type text NOT NULL CHECK (length(btrim(aggregate_type)) > 0),
    aggregate_id text NOT NULL CHECK (length(btrim(aggregate_id)) > 0),
    aggregate_version bigint NOT NULL CHECK (aggregate_version > 0),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, destination_principal_did, origin_principal_did,
        aggregate_type, aggregate_id, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0)
);

-- The retention job prunes watermarks by the time they last advanced.
CREATE INDEX federation_event_watermarks_updated_idx
    ON vetchium.federation_event_watermarks (updated_at);

-- The same watermark for an event addressed to a country_shard, which is the
-- row's own: one row for each kind, origin account, aggregate, and number,
-- not for each reader.
CREATE TABLE vetchium.federation_shard_event_watermarks (
    kind text NOT NULL CHECK (length(btrim(kind)) BETWEEN 1 AND 100),
    origin_principal_did uuid NOT NULL,
    aggregate_type text NOT NULL CHECK (length(btrim(aggregate_type)) > 0),
    aggregate_id text NOT NULL CHECK (length(btrim(aggregate_id)) > 0),
    aggregate_version bigint NOT NULL CHECK (aggregate_version > 0),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, origin_principal_did, aggregate_type, aggregate_id,
        country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0)
);

CREATE INDEX federation_shard_event_watermarks_updated_idx
    ON vetchium.federation_shard_event_watermarks (updated_at);

-- This tenant's copy of the directory's country_shards (CS-CPY-001). The
-- directory enforces what makes a row unique.
CREATE TABLE vetchium.country_shards (
    country_shard_id integer PRIMARY KEY CHECK (country_shard_id > 0),
    data_country text NOT NULL CHECK (data_country ~ '^[A-Z]{2}$'),
    tenant_id text NOT NULL CHECK (tenant_id ~ '^[a-z][a-z0-9]{2,15}$'),
    version bigint NOT NULL CHECK (version >= 1)
);

-- The number of each account of another tenant that this tenant looked up in
-- the directory (CS-CPY-002). A cache: it holds no email hash, handle, or
-- domain, and only a directory answer creates a row.
CREATE TABLE vetchium.account_country_shards (
    account_did uuid PRIMARY KEY,
    principal_type text NOT NULL CHECK (principal_type IN ('hub_user', 'org')),
    country_shard_id integer NOT NULL REFERENCES vetchium.country_shards
);

-- The random key of each number and portal (CS-KEY-001), sealed by that
-- portal's root key of this tenant with the portal and number bound to it. A
-- row is created once and never changed.
CREATE TABLE vetchium.country_shard_keys (
    portal text NOT NULL CHECK (portal IN ('hub', 'orgs')),
    sealed_key bytea NOT NULL CHECK (octet_length(sealed_key) = 61),
    created_at timestamptz NOT NULL DEFAULT now(),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (portal, country_shard_id)
);

CREATE TABLE vetchium.hub_sessions (
    hub_session_id uuid NOT NULL DEFAULT uuidv7(),
    hub_user_did uuid NOT NULL,
    session_token_hash bytea NOT NULL UNIQUE
        CHECK (octet_length(session_token_hash) = 32),
    authenticated_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    remembered boolean NOT NULL DEFAULT false,
    CONSTRAINT hub_sessions_expiry_check CHECK (expires_at > created_at),
    CONSTRAINT hub_sessions_authentication_check CHECK (
        authenticated_at >= created_at AND authenticated_at <= expires_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (hub_session_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);

CREATE INDEX hub_sessions_user_idx
    ON vetchium.hub_sessions (hub_user_did);

CREATE TABLE vetchium.hub_login_challenges (
    hub_login_challenge_id uuid NOT NULL DEFAULT gen_random_uuid(),
    hub_user_did uuid NOT NULL,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    remembered boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    active boolean NOT NULL DEFAULT true,
    CONSTRAINT hub_login_challenges_expiry_check CHECK (
        expires_at > created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (hub_login_challenge_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);

CREATE UNIQUE INDEX hub_login_challenges_active_user_idx
    ON vetchium.hub_login_challenges (hub_user_did) WHERE active;

CREATE TABLE vetchium.hub_totp_enrollments (
    hub_totp_enrollment_id uuid NOT NULL DEFAULT gen_random_uuid(),
    hub_user_did uuid NOT NULL,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    secret_ciphertext bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    active boolean NOT NULL DEFAULT true,
    CONSTRAINT hub_totp_enrollments_expiry_check CHECK (
        expires_at > created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (hub_totp_enrollment_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);

CREATE UNIQUE INDEX hub_totp_enrollments_active_user_idx
    ON vetchium.hub_totp_enrollments (hub_user_did) WHERE active;

CREATE TABLE vetchium.hub_totp_recovery_codes (
    hub_user_did uuid NOT NULL,
    code_hash bytea NOT NULL CHECK (octet_length(code_hash) = 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    consumed_at timestamptz,
    PRIMARY KEY (hub_user_did, code_hash, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);

CREATE TABLE vetchium.hub_signup_requests (
    hub_signup_request_id uuid NOT NULL DEFAULT gen_random_uuid(),
    email_address text NOT NULL,
    display_name text NOT NULL,
    preferred_language vetchium.hub_frontend_locale NOT NULL,
    data_country text NOT NULL,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    active boolean NOT NULL DEFAULT true,
    CONSTRAINT hub_signup_requests_email_check CHECK (
        email_address = lower(btrim(email_address)) AND
        length(email_address) > 0
    ),
    CONSTRAINT hub_signup_requests_display_name_check CHECK (
        display_name = btrim(display_name) AND
        length(btrim(display_name)) BETWEEN 1 AND 200
    ),
    CONSTRAINT hub_signup_requests_country_check CHECK (
        data_country ~ '^[A-Z]{2}$'
    ),
    CONSTRAINT hub_signup_requests_expiry_check CHECK (
        expires_at > created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (hub_signup_request_id, country_shard_id)
);

CREATE UNIQUE INDEX hub_signup_requests_active_email_idx
    ON vetchium.hub_signup_requests (email_address) WHERE active;

CREATE TYPE vetchium.hub_signup_completion_state AS ENUM (
    'prepared',
    'reserved',
    'local_created',
    'completed',
    'failed'
);

-- This is the origin-side durable operation for the global directory signup
-- saga. The encrypted payload contains the data needed to finish creating the
-- local account after a process restart; command IDs never change once sent.
CREATE TABLE vetchium.hub_signup_completions (
    operation_id uuid NOT NULL,
    hub_signup_request_id uuid NOT NULL UNIQUE,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    idempotency_key text NOT NULL,
    request_digest bytea NOT NULL CHECK (octet_length(request_digest) = 32),
    -- Computed once at prepare time; also written to hub_users.email_digest
    -- when the local account is created (GU-SIG-004).
    account_email_digest bytea NOT NULL CHECK (
        octet_length(account_email_digest) = 32
    ),
    hub_user_did uuid NOT NULL UNIQUE,
    handle text NOT NULL,
    reserve_command_id uuid NOT NULL UNIQUE,
    activate_command_id uuid NOT NULL UNIQUE,
    payload_ciphertext bytea NOT NULL,
    state vetchium.hub_signup_completion_state NOT NULL DEFAULT 'prepared',
    failure_reason text CHECK (
        failure_reason IN ('expired', 'email_registered_elsewhere')
    ),
    -- Set only for the email_registered_elsewhere failure, and only when the
    -- coordinator's resolve-hub-account-email lookup itself succeeded.
    conflicting_country_shard_id integer CHECK (
        conflicting_country_shard_id > 0
    ),
    provisioning_expires_at timestamptz NOT NULL,
    attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    expires_at timestamptz NOT NULL,
    CONSTRAINT hub_signup_completions_did_uuidv7_check CHECK (
        substring(hub_user_did::text FROM 15 FOR 1) = '7'
    ),
    CONSTRAINT hub_signup_completions_handle_check CHECK (
        handle ~ '^[a-z0-9]{8}-[0-9a-hjkmnp-tv-z]{11}$'
    ),
    CONSTRAINT hub_signup_completions_failure_check CHECK (
        (state = 'failed') = (failure_reason IS NOT NULL)
    ),
    CONSTRAINT hub_signup_completions_conflicting_shard_check CHECK (
        conflicting_country_shard_id IS NULL
        OR failure_reason = 'email_registered_elsewhere'
    ),
    CONSTRAINT hub_signup_completions_times_check CHECK (
        updated_at >= created_at
        AND provisioning_expires_at > created_at
        AND expires_at > provisioning_expires_at
        AND ((state IN ('completed', 'failed')) = (completed_at IS NOT NULL))
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (operation_id, country_shard_id)
);

CREATE INDEX hub_signup_completions_recovery_idx
    ON vetchium.hub_signup_completions (
        country_shard_id, next_attempt_at, created_at
    )
    WHERE state NOT IN ('completed', 'failed');

CREATE TABLE vetchium.hub_password_reset_tokens (
    hub_password_reset_token_id uuid NOT NULL DEFAULT gen_random_uuid(),
    hub_user_did uuid NOT NULL,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    active boolean NOT NULL DEFAULT true,
    CONSTRAINT hub_password_reset_tokens_expiry_check CHECK (
        expires_at > created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (hub_password_reset_token_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);

CREATE UNIQUE INDEX hub_password_reset_tokens_active_user_idx
    ON vetchium.hub_password_reset_tokens (hub_user_did) WHERE active;

-- A code proving control of a proposed new account address. It is bound to the
-- recently authenticated session that asked for it, so another session of the
-- same user cannot finish the change.
CREATE TABLE vetchium.hub_email_change_challenges (
    challenge_id uuid NOT NULL,
    hub_user_did uuid NOT NULL,
    hub_session_id uuid NOT NULL,
    new_email_address text NOT NULL,
    code_hash bytea NOT NULL CHECK (octet_length(code_hash) = 32),
    attempt_count integer NOT NULL DEFAULT 0
        CHECK (attempt_count BETWEEN 0 AND 5),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    superseded_at timestamptz,
    CONSTRAINT hub_email_change_challenges_address_check CHECK (
        new_email_address = lower(btrim(new_email_address)) AND
        char_length(new_email_address) BETWEEN 3 AND 254
    ),
    CONSTRAINT hub_email_change_challenges_expiry_check CHECK (
        expires_at > created_at
    ),
    CONSTRAINT hub_email_change_challenges_result_check CHECK (
        NOT (consumed_at IS NOT NULL AND superseded_at IS NOT NULL)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (challenge_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (hub_session_id, country_shard_id)
        REFERENCES vetchium.hub_sessions (hub_session_id, country_shard_id)
        ON DELETE CASCADE
);

CREATE UNIQUE INDEX hub_email_change_challenges_active_user_idx
    ON vetchium.hub_email_change_challenges (hub_user_did)
    WHERE consumed_at IS NULL AND superseded_at IS NULL AND attempt_count < 5;

CREATE TYPE vetchium.hub_account_email_change_state AS ENUM (
    'accepted', 'reserved', 'applied', 'cancelling', 'succeeded', 'failed'
);

-- The durable account-email-change saga (GU-ECH-002a). Independent of
-- hub_email_change_challenges, which cascades away with its session: logout
-- during a pending change must not destroy the address the change needs.
CREATE TABLE vetchium.hub_account_email_changes (
    operation_id uuid NOT NULL,
    hub_user_did uuid NOT NULL,
    new_email_address text NOT NULL,
    new_email_digest bytea NOT NULL CHECK (octet_length(new_email_digest) = 32),
    old_email_digest bytea NOT NULL CHECK (octet_length(old_email_digest) = 32),
    -- Deliberately no FK: the session may end while the change is pending.
    confirming_session_id uuid NOT NULL,
    state vetchium.hub_account_email_change_state NOT NULL DEFAULT 'accepted',
    failure_reason text CHECK (
        failure_reason IN ('address_unavailable', 'reservation_expired')
    ),
    reserve_command_id uuid NOT NULL UNIQUE,
    finalize_command_id uuid NOT NULL UNIQUE,
    abandon_command_id uuid NOT NULL UNIQUE,
    -- accepted_at + 24h; sent to the coordinator as the reservation deadline.
    not_after timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    CONSTRAINT hub_account_email_changes_address_check CHECK (
        new_email_address = lower(btrim(new_email_address)) AND
        length(new_email_address) > 0
    ),
    CONSTRAINT hub_account_email_changes_completed_check CHECK (
        (state IN ('succeeded', 'failed')) = (completed_at IS NOT NULL)
    ),
    -- The reason is set on entering 'cancelling' and kept through 'failed'.
    CONSTRAINT hub_account_email_changes_failure_check CHECK (
        (state IN ('cancelling', 'failed')) = (failure_reason IS NOT NULL)
    ),
    CONSTRAINT hub_account_email_changes_timestamps_check CHECK (
        updated_at >= created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (operation_id, country_shard_id),
    FOREIGN KEY (operation_id, country_shard_id)
        REFERENCES vetchium.federation_operations
            (operation_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);

CREATE UNIQUE INDEX hub_account_email_changes_one_live
    ON vetchium.hub_account_email_changes (hub_user_did)
    WHERE state NOT IN ('succeeded', 'failed');

CREATE INDEX hub_account_email_changes_recovery_idx
    ON vetchium.hub_account_email_changes (country_shard_id, operation_id)
    WHERE state NOT IN ('succeeded', 'failed');

CREATE TABLE vetchium.hub_email_outbox (
    hub_email_outbox_id uuid NOT NULL DEFAULT gen_random_uuid(),
    kind text NOT NULL CHECK (kind IN (
        'signup',
        'signup-already-registered',
        'password-reset',
        'professional-email-verification',
        'subscription-ending',
        'email-change-verification',
        'email-changed',
        'application-status-changed',
        'application-interview-scheduled',
        'application-interview-changed',
        'application-interview-cancelled',
        'application-consent-requested',
        'application-offer-extended',
        'application-offer-withdrawn',
        'application-offer-expiring',
        'application-offer-expired',
        'agency-message-received',
        'agency-chat-request-received',
        'agency-chat-request-accepted',
        'moderation-decision'
    )),
    recipient_email_address text NOT NULL,
    preferred_language vetchium.hub_frontend_locale NOT NULL,
    payload_ciphertext bytea NOT NULL,
    attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    lease_token uuid,
    leased_until timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    sent_at timestamptz,
    failed_at timestamptz,
    CONSTRAINT hub_email_outbox_lease_consistent CHECK (
        (lease_token IS NULL) = (leased_until IS NULL)
    ),
    CONSTRAINT hub_email_outbox_result_consistent CHECK (
        NOT (sent_at IS NOT NULL AND failed_at IS NOT NULL)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (hub_email_outbox_id, country_shard_id)
);

CREATE TYPE vetchium.admin_user_state AS ENUM (
    'active',
    'disabled'
);

CREATE TABLE vetchium.admin_users (
    admin_user_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email_address text NOT NULL,
    display_name text NOT NULL,
    password_hash text NOT NULL,
    admin_user_state vetchium.admin_user_state NOT NULL DEFAULT 'active',
    preferred_language vetchium.admin_frontend_locale NOT NULL DEFAULT 'en-US',
    totp_secret_ciphertext bytea,
    totp_enabled boolean NOT NULL DEFAULT false,
    totp_last_timestep bigint,
    last_login_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT admin_users_email_address_key UNIQUE (email_address),
    CONSTRAINT admin_users_email_address_normalized CHECK (
        email_address = lower(btrim(email_address)) AND
        length(email_address) > 0
    ),
    CONSTRAINT admin_users_display_name_length CHECK (
        length(btrim(display_name)) BETWEEN 1 AND 200
    ),
    CONSTRAINT admin_users_password_hash_not_blank CHECK (
        length(password_hash) > 0
    ),
    CONSTRAINT admin_users_timestamps_ordered CHECK (
        updated_at >= created_at
    ),
    CONSTRAINT admin_users_totp_consistent CHECK (
        totp_enabled = (totp_secret_ciphertext IS NOT NULL)
    )
);

CREATE TABLE vetchium.admin_sessions (
    admin_session_id uuid PRIMARY KEY DEFAULT uuidv7(),
    admin_user_id uuid NOT NULL REFERENCES vetchium.admin_users (admin_user_id)
        ON DELETE CASCADE,
    session_token_hash bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    authenticated_at timestamptz NOT NULL DEFAULT now(),
    last_totp_timestep bigint,
    CONSTRAINT admin_sessions_session_token_hash_key UNIQUE (
        session_token_hash
    ),
    CONSTRAINT admin_sessions_token_hash_length CHECK (
        octet_length(session_token_hash) = 32
    ),
    CONSTRAINT admin_sessions_expiry_after_creation CHECK (
        expires_at > created_at
    )
);

CREATE INDEX admin_sessions_expires_at_idx
    ON vetchium.admin_sessions (expires_at);

-- Reference data rather than a CHECK constraint so a new permission is one
-- inserted row instead of a constraint rewrite, and so grants, invitations and
-- implications can all be validated against one list.
CREATE TABLE vetchium.admin_permission_catalog (
    permission text PRIMARY KEY CHECK (permission LIKE 'admin:%')
);

INSERT INTO vetchium.admin_permission_catalog (permission)
VALUES
    ('admin:view_audit_logs'),
    ('admin:view_users'),
    ('admin:manage_users'),
    ('admin:view_hub_signup_domains'),
    ('admin:manage_hub_signup_domains'),
    ('admin:view_ai_usage'),
    ('admin:view_moderation'),
    ('admin:moderate_content'),
    ('admin:delete_content'),
    ('admin:suspend_accounts');

-- A grant of permission also confers implied_permission. Implications are
-- resolved on read by vetchium.admin_effective_permissions and are never
-- stored as grants of their own.
CREATE TABLE vetchium.admin_permission_implications (
    permission text NOT NULL
        REFERENCES vetchium.admin_permission_catalog (permission),
    implied_permission text NOT NULL
        REFERENCES vetchium.admin_permission_catalog (permission),
    PRIMARY KEY (permission, implied_permission),
    CONSTRAINT admin_permission_implications_not_self CHECK (
        permission <> implied_permission
    )
);

INSERT INTO vetchium.admin_permission_implications (
    permission, implied_permission
)
VALUES
    ('admin:manage_users', 'admin:view_users'),
    ('admin:manage_hub_signup_domains', 'admin:view_hub_signup_domains'),
    ('admin:moderate_content', 'admin:view_moderation'),
    ('admin:delete_content', 'admin:view_moderation'),
    ('admin:suspend_accounts', 'admin:view_moderation');

CREATE TABLE vetchium.admin_permissions (
    admin_user_id uuid NOT NULL REFERENCES vetchium.admin_users (admin_user_id)
        ON DELETE CASCADE,
    permission text NOT NULL
        REFERENCES vetchium.admin_permission_catalog (permission),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (admin_user_id, permission)
);

-- One hop of implication is resolved. A chained implication would need a
-- recursive expansion here and in the contract's matching helper.
CREATE VIEW vetchium.admin_effective_permissions AS
SELECT p.admin_user_id, p.permission
FROM vetchium.admin_permissions AS p
UNION
SELECT p.admin_user_id, i.implied_permission
FROM vetchium.admin_permissions AS p
JOIN vetchium.admin_permission_implications AS i
    ON i.permission = p.permission;

CREATE TYPE vetchium.hub_signup_domain_state AS ENUM (
    'active',
    'disabled'
);

CREATE TABLE vetchium.hub_signup_domains (
    hub_signup_domain_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    domain text NOT NULL,
    hub_signup_domain_state vetchium.hub_signup_domain_state NOT NULL
        DEFAULT 'active',
    disabled_comment text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT hub_signup_domains_domain_key UNIQUE (domain),
    CONSTRAINT hub_signup_domains_domain_normalized CHECK (
        domain = lower(btrim(domain)) AND
        char_length(domain) BETWEEN 3 AND 253 AND
        domain ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$' AND
        domain ~ '\.[a-z0-9-]*[a-z][a-z0-9-]*$'
    ),
    CONSTRAINT hub_signup_domains_disabled_comment_matches_state CHECK (
        (
            hub_signup_domain_state = 'active' AND
            disabled_comment IS NULL
        ) OR (
            hub_signup_domain_state = 'disabled' AND
            disabled_comment = btrim(disabled_comment) AND
            char_length(disabled_comment) BETWEEN 1 AND 500
        )
    ),
    CONSTRAINT hub_signup_domains_timestamps_ordered CHECK (
        updated_at >= created_at
    )
);

-- Every environment accepts test.test so test accounts can sign up without an
-- administrator. The .test TLD is reserved (RFC 6761), so no real person owns
-- an address there. Administrators may disable it like any other domain.
INSERT INTO vetchium.hub_signup_domains (domain) VALUES ('test.test');

CREATE TABLE vetchium.admin_login_challenges (
    admin_login_challenge_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    admin_user_id uuid NOT NULL REFERENCES vetchium.admin_users (admin_user_id)
        ON DELETE CASCADE,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    active boolean NOT NULL DEFAULT true,
    CONSTRAINT admin_login_challenges_expiry_check CHECK (
        expires_at > created_at
    )
);

CREATE INDEX admin_login_challenges_expiry_idx
    ON vetchium.admin_login_challenges (expires_at);
CREATE INDEX admin_login_challenges_consumed_idx
    ON vetchium.admin_login_challenges (consumed_at)
    WHERE consumed_at IS NOT NULL;
CREATE UNIQUE INDEX admin_login_challenges_active_user_idx
    ON vetchium.admin_login_challenges (admin_user_id) WHERE active;

CREATE TABLE vetchium.admin_totp_enrollments (
    admin_totp_enrollment_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    admin_user_id uuid NOT NULL REFERENCES vetchium.admin_users (admin_user_id)
        ON DELETE CASCADE,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    secret_ciphertext bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    active boolean NOT NULL DEFAULT true,
    CONSTRAINT admin_totp_enrollments_expiry_check CHECK (
        expires_at > created_at
    )
);

CREATE INDEX admin_totp_enrollments_expiry_idx
    ON vetchium.admin_totp_enrollments (expires_at);
CREATE INDEX admin_totp_enrollments_consumed_idx
    ON vetchium.admin_totp_enrollments (consumed_at)
    WHERE consumed_at IS NOT NULL;
CREATE UNIQUE INDEX admin_totp_enrollments_active_user_idx
    ON vetchium.admin_totp_enrollments (admin_user_id) WHERE active;

CREATE TABLE vetchium.admin_totp_recovery_codes (
    admin_user_id uuid NOT NULL REFERENCES vetchium.admin_users (admin_user_id)
        ON DELETE CASCADE,
    code_hash bytea NOT NULL CHECK (octet_length(code_hash) = 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    consumed_at timestamptz,
    PRIMARY KEY (admin_user_id, code_hash)
);

CREATE INDEX admin_totp_recovery_codes_consumed_idx
    ON vetchium.admin_totp_recovery_codes (consumed_at)
    WHERE consumed_at IS NOT NULL;

CREATE TABLE vetchium.admin_invitations (
    admin_invitation_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email_address text NOT NULL CHECK (
        email_address = lower(btrim(email_address)) AND
        length(email_address) > 0
    ),
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    -- An array cannot carry a foreign key, so membership is enforced when the
    -- invitation is created and again when its grants are inserted.
    permissions text[] NOT NULL DEFAULT '{}'::text[],
    invited_by uuid NOT NULL REFERENCES vetchium.admin_users (admin_user_id),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    active boolean NOT NULL DEFAULT true,
    CONSTRAINT admin_invitations_expiry_check CHECK (
        expires_at > created_at
    )
);

CREATE INDEX admin_invitations_email_idx
    ON vetchium.admin_invitations (email_address, expires_at);
CREATE INDEX admin_invitations_expiry_idx
    ON vetchium.admin_invitations (expires_at);
CREATE INDEX admin_invitations_consumed_idx
    ON vetchium.admin_invitations (consumed_at)
    WHERE consumed_at IS NOT NULL;
CREATE UNIQUE INDEX admin_invitations_active_email_idx
    ON vetchium.admin_invitations (email_address) WHERE active;

CREATE TABLE vetchium.admin_password_reset_tokens (
    admin_password_reset_token_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    admin_user_id uuid NOT NULL REFERENCES vetchium.admin_users (admin_user_id)
        ON DELETE CASCADE,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    active boolean NOT NULL DEFAULT true,
    CONSTRAINT admin_password_reset_tokens_expiry_check CHECK (
        expires_at > created_at
    )
);

CREATE INDEX admin_password_reset_tokens_expiry_idx
    ON vetchium.admin_password_reset_tokens (expires_at);
CREATE INDEX admin_password_reset_tokens_consumed_idx
    ON vetchium.admin_password_reset_tokens (consumed_at)
    WHERE consumed_at IS NOT NULL;
CREATE UNIQUE INDEX admin_password_reset_tokens_active_user_idx
    ON vetchium.admin_password_reset_tokens (admin_user_id) WHERE active;

CREATE TABLE vetchium.admin_email_outbox (
    admin_email_outbox_id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind text NOT NULL CHECK (kind IN ('invitation', 'password-reset')),
    recipient_email_address text NOT NULL,
    payload_ciphertext bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    sent_at timestamptz
);

CREATE INDEX admin_email_outbox_retention_idx
    ON vetchium.admin_email_outbox (kind, created_at);

-- Plan OIDs, identical in every tenant.
CREATE TABLE vetchium.org_plans (
    org_plan_oid text PRIMARY KEY
        CHECK (org_plan_oid ~ '^org-[a-z0-9]+(-[a-z0-9]+)*$')
);

INSERT INTO vetchium.org_plans (org_plan_oid)
VALUES ('org-free-tier'), ('org-silver-tier'), ('org-gold-tier');

CREATE TYPE vetchium.pipeline_stage_kind AS ENUM (
    'review',
    'assessment',
    'interview',
    'background_check'
);

-- Capability OIDs, identical in every tenant. A stage Capability performs
-- stages of one kind; sourcing works on whole Openings, so it has none.
CREATE TABLE vetchium.capabilities (
    capability_oid text PRIMARY KEY
        CHECK (capability_oid ~ '^[a-z]+(_[a-z]+)*$'),
    performs_stage_kind vetchium.pipeline_stage_kind
);

INSERT INTO vetchium.capabilities (capability_oid, performs_stage_kind)
VALUES
    ('sourcing', NULL),
    ('interviewing', 'interview'),
    ('assessment', 'assessment'),
    ('background_check', 'background_check');

CREATE TYPE vetchium.org_billing_interval AS ENUM ('month', 'year');

-- `suspended` is a lost domain; `admin_suspended` is an administrator's
-- suspension (MOD-ORG-001).
CREATE TYPE vetchium.org_state AS ENUM (
    'provisioning',
    'active',
    'suspended',
    'admin_suspended'
);

CREATE TABLE vetchium.orgs (
    org_did uuid NOT NULL,
    display_name text NOT NULL,
    -- Where the Org is based, which is not its tenant: a region hosts Orgs
    -- from many countries.
    country text NOT NULL CHECK (country ~ '^[A-Z]{2}$'),
    -- For mail addressed to the Org rather than to one of its users, and the
    -- starting language of a new Opening.
    default_language vetchium.org_frontend_locale NOT NULL,
    org_state vetchium.org_state NOT NULL DEFAULT 'provisioning',
    org_plan_oid text NOT NULL REFERENCES vetchium.org_plans (org_plan_oid),
    org_billing_interval vetchium.org_billing_interval,
    next_opening_number integer NOT NULL DEFAULT 1
        CHECK (next_opening_number >= 1),
    suspended_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT orgs_did_uuidv7_check CHECK (
        substring(org_did::text FROM 15 FOR 1) = '7'
    ),
    CONSTRAINT orgs_display_name_check CHECK (
        display_name = btrim(display_name) AND
        char_length(display_name) BETWEEN 1 AND 200
    ),
    -- An administrator's suspension keeps the time of an earlier domain
    -- suspension, so reinstatement can return to it (MOD-ORG-004).
    CONSTRAINT orgs_suspension_check CHECK (
        org_state = 'admin_suspended'
        OR (org_state = 'suspended') = (suspended_at IS NOT NULL)
    ),
    CONSTRAINT orgs_timestamps_ordered CHECK (updated_at >= created_at),
    CONSTRAINT orgs_plan_interval CHECK (
        (org_plan_oid = 'org-free-tier') = (org_billing_interval IS NULL)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_did, country_shard_id),
    UNIQUE (org_did)
);

-- verified and failing hold a global claim. releasing and reclaiming carry the
-- durable global command that moves the domain out of or back into the
-- directory; released holds no claim, but the Org keeps its record and token
-- so it can prove the domain again.
CREATE TYPE vetchium.org_domain_state AS ENUM (
    'verified',
    'failing',
    'releasing',
    'released',
    'reclaiming'
);

-- One domain per Org in this version, so the Org is the key. Allowing several
-- later needs a surrogate key and a primary-domain marker.
CREATE TABLE vetchium.org_domains (
    org_did uuid NOT NULL,
    domain vetchium.org_domain NOT NULL,
    verification_token text NOT NULL
        CHECK (verification_token ~ '^[a-z2-7]{26}$'),
    domain_state vetchium.org_domain_state NOT NULL DEFAULT 'verified',
    last_verified_at timestamptz NOT NULL,
    last_conclusive_at timestamptz NOT NULL,
    consecutive_failures integer NOT NULL DEFAULT 0
        CHECK (consecutive_failures >= 0),
    consecutive_inconclusive integer NOT NULL DEFAULT 0
        CHECK (consecutive_inconclusive >= 0),
    next_check_at timestamptz NOT NULL,
    failing_since timestamptz,
    released_at timestamptz,
    directory_command_id uuid UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_domains_state_check CHECK (
        (domain_state = 'verified'
            AND failing_since IS NULL AND released_at IS NULL
            AND directory_command_id IS NULL)
        OR (domain_state = 'failing'
            AND failing_since IS NOT NULL AND released_at IS NULL
            AND directory_command_id IS NULL)
        OR (domain_state = 'releasing'
            AND failing_since IS NOT NULL AND released_at IS NULL
            AND directory_command_id IS NOT NULL)
        OR (domain_state = 'released'
            AND failing_since IS NULL AND released_at IS NOT NULL
            AND directory_command_id IS NULL)
        OR (domain_state = 'reclaiming'
            AND failing_since IS NULL AND released_at IS NOT NULL
            AND directory_command_id IS NOT NULL)
    ),
    CONSTRAINT org_domains_timestamps_ordered CHECK (updated_at >= created_at),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_did, country_shard_id),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE
);

-- Mirrors the global one-owner invariant locally, so two Orgs of one tenant
-- can never both believe they hold a domain.
CREATE UNIQUE INDEX org_domains_claimed_domain_idx
    ON vetchium.org_domains (domain)
    WHERE domain_state <> 'released';

-- One scan of the verify-org-domains job each.
CREATE INDEX org_domains_due_idx
    ON vetchium.org_domains (country_shard_id, next_check_at, org_did)
    WHERE domain_state IN ('verified', 'failing', 'released');
CREATE INDEX org_domains_failing_idx
    ON vetchium.org_domains (country_shard_id, failing_since, org_did)
    WHERE domain_state = 'failing';
CREATE INDEX org_domains_pending_command_idx
    ON vetchium.org_domains (country_shard_id, updated_at, org_did)
    WHERE domain_state IN ('releasing', 'reclaiming');

CREATE TYPE vetchium.org_user_state AS ENUM (
    'provisioning',
    'active',
    'disabled'
);

CREATE TABLE vetchium.org_users (
    org_user_id uuid NOT NULL,
    org_did uuid NOT NULL,
    email_address text NOT NULL,
    org_user_state vetchium.org_user_state NOT NULL DEFAULT 'provisioning',
    disabled_at timestamptz,
    disabled_by uuid,
    preferred_language vetchium.org_frontend_locale NOT NULL,
    home_setup_dismissed_at timestamptz,
    last_login_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_users_org_email_key UNIQUE (org_did, email_address),
    CONSTRAINT org_users_disabled_consistent CHECK (
        CASE org_user_state
            WHEN 'disabled' THEN disabled_at IS NOT NULL
            ELSE disabled_at IS NULL AND disabled_by IS NULL
        END
    ),
    CONSTRAINT org_users_email_address_normalized CHECK (
        email_address = lower(btrim(email_address)) AND
        char_length(email_address) BETWEEN 3 AND 254
    ),
    CONSTRAINT org_users_timestamps_ordered CHECK (updated_at >= created_at),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_user_id, country_shard_id),
    UNIQUE (org_user_id),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (disabled_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (disabled_by)
);

-- Which Org terms version an Org accepted, who accepted it, and when. A later
-- version adds a row; accepted rows are never changed.
CREATE TABLE vetchium.org_terms_acceptances (
    org_did uuid NOT NULL,
    terms_version text NOT NULL
        CHECK (terms_version ~ '^[a-z0-9][a-z0-9-]{0,63}$'),
    accepted_by uuid NOT NULL,
    accepted_at timestamptz NOT NULL,
    PRIMARY KEY (org_did, terms_version, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (accepted_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE
);

-- Credentials live apart from the Org user, so another credential kind such
-- as enterprise single sign-on can be added without reshaping org_users.
CREATE TABLE vetchium.org_user_passwords (
    org_user_id uuid NOT NULL,
    password_hash text NOT NULL CHECK (length(password_hash) > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_user_passwords_timestamps_ordered CHECK (
        updated_at >= created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_user_id, country_shard_id),
    FOREIGN KEY (org_user_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE
);

-- A row means TOTP is enabled for the Org user.
CREATE TABLE vetchium.org_user_totp_credentials (
    org_user_id uuid NOT NULL,
    secret_ciphertext bytea NOT NULL,
    last_timestep bigint,
    created_at timestamptz NOT NULL DEFAULT now(),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_user_id, country_shard_id),
    FOREIGN KEY (org_user_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE
);

CREATE TABLE vetchium.org_permission_catalog (
    permission text PRIMARY KEY CHECK (permission LIKE 'org:%')
);

INSERT INTO vetchium.org_permission_catalog (permission)
VALUES
    ('org:superadmin'),
    ('org:manage_users'),
    ('org:manage_billing'),
    ('org:manage_ai'),
    ('org:view_openings'),
    ('org:manage_openings'),
    ('org:approve_openings'),
    ('org:manage_candidacies'),
    ('org:manage_providers'),
    ('org:manage_listings'),
    ('org:fulfil_engagements');

-- A grant of permission also confers implied_permission, resolved on read by
-- vetchium.org_effective_permissions and never stored as a grant of its own.
CREATE TABLE vetchium.org_permission_implications (
    permission text NOT NULL
        REFERENCES vetchium.org_permission_catalog (permission),
    implied_permission text NOT NULL
        REFERENCES vetchium.org_permission_catalog (permission),
    PRIMARY KEY (permission, implied_permission),
    CONSTRAINT org_permission_implications_not_self CHECK (
        permission <> implied_permission
    )
);

INSERT INTO vetchium.org_permission_implications (permission, implied_permission)
VALUES
    ('org:superadmin', 'org:manage_users'),
    ('org:superadmin', 'org:manage_billing'),
    ('org:superadmin', 'org:manage_ai'),
    ('org:superadmin', 'org:view_openings'),
    ('org:superadmin', 'org:manage_openings'),
    ('org:superadmin', 'org:approve_openings'),
    ('org:superadmin', 'org:manage_candidacies'),
    ('org:superadmin', 'org:manage_providers'),
    ('org:superadmin', 'org:manage_listings'),
    ('org:superadmin', 'org:fulfil_engagements'),
    ('org:manage_openings', 'org:view_openings'),
    ('org:approve_openings', 'org:view_openings');

CREATE TABLE vetchium.org_user_permissions (
    org_user_id uuid NOT NULL,
    permission text NOT NULL
        REFERENCES vetchium.org_permission_catalog (permission),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_user_id, permission, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (org_user_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE
);

-- One hop of implication is resolved, as for administrators.
CREATE VIEW vetchium.org_effective_permissions AS
SELECT p.org_user_id, p.permission
FROM vetchium.org_user_permissions AS p
UNION
SELECT p.org_user_id, i.implied_permission
FROM vetchium.org_user_permissions AS p
JOIN vetchium.org_permission_implications AS i
    ON i.permission = p.permission;

-- A pending seat. Exactly one active invitation may exist per address in an
-- Org; an expired one is overwritten by a new invitation.
CREATE TABLE vetchium.org_user_invitations (
    org_invitation_id uuid NOT NULL DEFAULT gen_random_uuid(),
    org_did uuid NOT NULL,
    email_address text NOT NULL CHECK (
        email_address = lower(btrim(email_address)) AND
        char_length(email_address) BETWEEN 3 AND 254
    ),
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    -- An array cannot carry a foreign key, so membership is enforced when the
    -- grants are inserted at acceptance.
    permissions text[] NOT NULL DEFAULT '{}'::text[],
    invited_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    active boolean NOT NULL DEFAULT true,
    CONSTRAINT org_user_invitations_expiry_check CHECK (
        expires_at > created_at
    ),
    CONSTRAINT org_user_invitations_consumed_inactive CHECK (
        consumed_at IS NULL OR NOT active
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_invitation_id, country_shard_id),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (invited_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
);

CREATE UNIQUE INDEX org_user_invitations_active_email_idx
    ON vetchium.org_user_invitations (org_did, email_address) WHERE active;
CREATE INDEX org_user_invitations_expiry_idx
    ON vetchium.org_user_invitations (expires_at);

CREATE TYPE vetchium.org_logo_format AS ENUM ('jpeg', 'png');
CREATE TYPE vetchium.org_logo_state AS ENUM (
    'uploading',
    'active',
    'pending_delete'
);

-- The tenant database owns logo metadata and lifecycle; the tenant's object
-- store owns the bytes. The active row is the Org's logo reference. A row is
-- never active until its bytes are stored, and deletion is authoritative here
-- at once while byte removal is an idempotent, retried outbox task.
CREATE TABLE vetchium.org_logo_objects (
    object_id uuid NOT NULL DEFAULT gen_random_uuid(),
    org_did uuid NOT NULL,
    format vetchium.org_logo_format NOT NULL,
    byte_size integer NOT NULL CHECK (byte_size BETWEEN 1 AND 2097152),
    width integer NOT NULL CHECK (width BETWEEN 128 AND 4096),
    height integer NOT NULL CHECK (height BETWEEN 128 AND 4096),
    content_sha256 bytea NOT NULL CHECK (octet_length(content_sha256) = 32),
    state vetchium.org_logo_state NOT NULL DEFAULT 'uploading',
    attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    lease_token uuid,
    leased_until timestamptz,
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now(),
    upload_expires_at timestamptz,
    delete_requested_at timestamptz,
    CONSTRAINT org_logo_objects_state_check CHECK (
        (state = 'uploading' AND upload_expires_at IS NOT NULL AND
            delete_requested_at IS NULL) OR
        (state = 'active' AND upload_expires_at IS NULL AND
            delete_requested_at IS NULL) OR
        (state = 'pending_delete' AND upload_expires_at IS NULL AND
            delete_requested_at IS NOT NULL)
    ),
    CONSTRAINT org_logo_objects_lease_check CHECK (
        (lease_token IS NULL) = (leased_until IS NULL)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (object_id, country_shard_id),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE
);

CREATE UNIQUE INDEX org_logo_objects_active_org_idx
    ON vetchium.org_logo_objects (org_did) WHERE state = 'active';
CREATE UNIQUE INDEX org_logo_objects_uploading_org_idx
    ON vetchium.org_logo_objects (org_did) WHERE state = 'uploading';
CREATE INDEX org_logo_objects_deletion_idx
    ON vetchium.org_logo_objects (next_attempt_at)
    WHERE state = 'pending_delete';

-- The single definition of a seat: an active user, or an invitation that has
-- not expired. Disabled users and expired invitations hold none. Callers hold
-- the Org row lock (SELECT ... FOR NO KEY UPDATE) so the count and the
-- statement that consumes a seat see one serialized history.
CREATE FUNCTION vetchium.org_seats_in_use(p_org_did uuid) RETURNS bigint
LANGUAGE sql STABLE AS $$
    SELECT
        (SELECT count(*) FROM vetchium.org_users AS u
         WHERE u.org_did = p_org_did AND u.org_user_state = 'active') +
        (SELECT count(*) FROM vetchium.org_user_invitations AS i
         WHERE i.org_did = p_org_did AND i.active AND i.consumed_at IS NULL
           AND i.expires_at > now())
$$;

CREATE TABLE vetchium.org_sessions (
    org_session_id uuid NOT NULL DEFAULT uuidv7(),
    org_user_id uuid NOT NULL,
    session_token_hash bytea NOT NULL UNIQUE
        CHECK (octet_length(session_token_hash) = 32),
    authenticated_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    CONSTRAINT org_sessions_expiry_check CHECK (expires_at > created_at),
    CONSTRAINT org_sessions_authentication_check CHECK (
        authenticated_at >= created_at AND authenticated_at <= expires_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_session_id, country_shard_id),
    FOREIGN KEY (org_user_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE
);

CREATE INDEX org_sessions_user_idx
    ON vetchium.org_sessions (org_user_id);

CREATE TABLE vetchium.org_login_challenges (
    org_login_challenge_id uuid NOT NULL DEFAULT gen_random_uuid(),
    org_user_id uuid NOT NULL,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    active boolean NOT NULL DEFAULT true,
    CONSTRAINT org_login_challenges_expiry_check CHECK (
        expires_at > created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_login_challenge_id, country_shard_id),
    FOREIGN KEY (org_user_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE
);

CREATE UNIQUE INDEX org_login_challenges_active_user_idx
    ON vetchium.org_login_challenges (org_user_id) WHERE active;

CREATE TABLE vetchium.org_totp_enrollments (
    org_totp_enrollment_id uuid NOT NULL DEFAULT gen_random_uuid(),
    org_user_id uuid NOT NULL,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    secret_ciphertext bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    active boolean NOT NULL DEFAULT true,
    CONSTRAINT org_totp_enrollments_expiry_check CHECK (
        expires_at > created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_totp_enrollment_id, country_shard_id),
    FOREIGN KEY (org_user_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE
);

CREATE UNIQUE INDEX org_totp_enrollments_active_user_idx
    ON vetchium.org_totp_enrollments (org_user_id) WHERE active;

CREATE TABLE vetchium.org_totp_recovery_codes (
    org_user_id uuid NOT NULL,
    code_hash bytea NOT NULL CHECK (octet_length(code_hash) = 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    consumed_at timestamptz,
    PRIMARY KEY (org_user_id, code_hash, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (org_user_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE
);

CREATE TABLE vetchium.org_password_reset_tokens (
    org_password_reset_token_id uuid NOT NULL DEFAULT gen_random_uuid(),
    org_user_id uuid NOT NULL,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    active boolean NOT NULL DEFAULT true,
    CONSTRAINT org_password_reset_tokens_expiry_check CHECK (
        expires_at > created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_password_reset_token_id, country_shard_id),
    FOREIGN KEY (org_user_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE
);

CREATE UNIQUE INDEX org_password_reset_tokens_active_user_idx
    ON vetchium.org_password_reset_tokens (org_user_id) WHERE active;

-- Public mailbox providers. A listed domain and every subdomain of it can
-- never be claimed by an Org.
CREATE TABLE vetchium.org_signup_blocked_domains (
    domain vetchium.org_domain PRIMARY KEY
);

INSERT INTO vetchium.org_signup_blocked_domains (domain)
VALUES
    ('126.com'),
    ('163.com'),
    ('aol.com'),
    ('fastmail.com'),
    ('gmail.com'),
    ('gmx.com'),
    ('gmx.de'),
    ('gmx.net'),
    ('googlemail.com'),
    ('hey.com'),
    ('hotmail.com'),
    ('icloud.com'),
    ('live.com'),
    ('mac.com'),
    ('mail.com'),
    ('mail.ru'),
    ('me.com'),
    ('msn.com'),
    ('outlook.com'),
    ('pm.me'),
    ('proton.me'),
    ('protonmail.com'),
    ('qq.com'),
    ('rediffmail.com'),
    ('tuta.io'),
    ('tutanota.com'),
    ('web.de'),
    ('yahoo.com'),
    ('yandex.com'),
    ('yandex.ru'),
    ('ymail.com'),
    ('zoho.com');

-- The email domain must be exactly the claimed domain. verification_token is
-- the public DNS value; the signup link token is stored only as its hash.
CREATE TABLE vetchium.org_signup_requests (
    org_signup_request_id uuid NOT NULL,
    email_address text NOT NULL,
    domain vetchium.org_domain NOT NULL,
    preferred_language vetchium.org_frontend_locale NOT NULL,
    data_country text NOT NULL,
    verification_token text NOT NULL
        CHECK (verification_token ~ '^[a-z2-7]{26}$'),
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    active boolean NOT NULL DEFAULT true,
    CONSTRAINT org_signup_requests_email_check CHECK (
        email_address = lower(btrim(email_address)) AND
        char_length(email_address) BETWEEN 3 AND 254 AND
        split_part(email_address, '@', 2) = domain
    ),
    CONSTRAINT org_signup_requests_country_check CHECK (
        data_country ~ '^[A-Z]{2}$'
    ),
    CONSTRAINT org_signup_requests_expiry_check CHECK (
        expires_at > created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_signup_request_id, country_shard_id)
);

CREATE UNIQUE INDEX org_signup_requests_active_email_idx
    ON vetchium.org_signup_requests (email_address) WHERE active;

CREATE TYPE vetchium.org_signup_completion_state AS ENUM (
    'prepared',
    'reserved',
    'local_created',
    'completed',
    'failed'
);

-- The origin-side durable operation for the global Org signup saga. The
-- encrypted payload holds what finishing the local Org needs after a restart;
-- command IDs never change once sent.
CREATE TABLE vetchium.org_signup_completions (
    operation_id uuid NOT NULL,
    org_signup_request_id uuid NOT NULL UNIQUE,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    idempotency_key text NOT NULL,
    request_digest bytea NOT NULL CHECK (octet_length(request_digest) = 32),
    org_did uuid NOT NULL UNIQUE,
    domain vetchium.org_domain NOT NULL,
    reserve_command_id uuid NOT NULL UNIQUE,
    activate_command_id uuid NOT NULL UNIQUE,
    payload_ciphertext bytea NOT NULL,
    state vetchium.org_signup_completion_state NOT NULL DEFAULT 'prepared',
    failure_reason text CHECK (
        failure_reason IN ('domain_owned', 'reservation_expired')
    ),
    provisioning_expires_at timestamptz NOT NULL,
    attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    expires_at timestamptz NOT NULL,
    CONSTRAINT org_signup_completions_did_uuidv7_check CHECK (
        substring(org_did::text FROM 15 FOR 1) = '7'
    ),
    CONSTRAINT org_signup_completions_failure_check CHECK (
        (state = 'failed') = (failure_reason IS NOT NULL)
    ),
    CONSTRAINT org_signup_completions_times_check CHECK (
        updated_at >= created_at
        AND provisioning_expires_at > created_at
        AND expires_at > provisioning_expires_at
        AND ((state IN ('completed', 'failed')) = (completed_at IS NOT NULL))
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (operation_id, country_shard_id)
);

CREATE INDEX org_signup_completions_recovery_idx
    ON vetchium.org_signup_completions (
        country_shard_id, next_attempt_at, created_at
    )
    WHERE state NOT IN ('completed', 'failed');

CREATE TABLE vetchium.org_email_outbox (
    org_email_outbox_id uuid NOT NULL DEFAULT gen_random_uuid(),
    kind text NOT NULL CHECK (kind IN (
        'signup-dns-instructions',
        'signup-link',
        'password-reset',
        'domain-failing',
        'org-suspended',
        'invitation',
        'moderation-decision'
    )),
    recipient_email_address text NOT NULL,
    preferred_language vetchium.org_frontend_locale NOT NULL,
    payload_ciphertext bytea NOT NULL,
    attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    lease_token uuid,
    leased_until timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    sent_at timestamptz,
    failed_at timestamptz,
    CONSTRAINT org_email_outbox_lease_consistent CHECK (
        (lease_token IS NULL) = (leased_until IS NULL)
    ),
    CONSTRAINT org_email_outbox_result_consistent CHECK (
        NOT (sent_at IS NOT NULL AND failed_at IS NOT NULL)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_email_outbox_id, country_shard_id)
);

CREATE TYPE vetchium.org_opening_state AS ENUM (
    'draft', 'discarded', 'published', 'paused', 'closed', 'expired'
);
CREATE TYPE vetchium.org_opening_work_arrangement AS ENUM (
    'on_site', 'hybrid', 'remote'
);
CREATE TYPE vetchium.org_opening_remote_eligibility AS ENUM (
    'worldwide', 'countries'
);
CREATE TYPE vetchium.org_opening_employment_type AS ENUM (
    'full_time', 'part_time', 'contract', 'internship'
);
CREATE TYPE vetchium.org_opening_education AS ENUM (
    'secondary', 'bachelor', 'master', 'doctorate'
);
CREATE TYPE vetchium.org_opening_salary_period AS ENUM (
    'hour', 'day', 'month', 'year'
);
CREATE TYPE vetchium.org_opening_content_slot AS ENUM ('live', 'working');
CREATE TYPE vetchium.org_opening_request_kind AS ENUM (
    'publish', 'revise', 'pause', 'reopen', 'close'
);
CREATE TYPE vetchium.org_opening_request_state AS ENUM (
    'pending', 'approved', 'rejected', 'withdrawn', 'superseded', 'cancelled'
);
CREATE TYPE vetchium.org_opening_history_action AS ENUM (
    'created', 'duplicated', 'working_copy_saved', 'team_changed',
    'pipeline_changed', 'revision_discarded',
    'discarded', 'requested', 'approved', 'self_approved', 'rejected',
    'withdrawn', 'superseded', 'cancelled', 'expired', 'deleted'
);
CREATE TYPE vetchium.org_opening_actor_kind AS ENUM (
    'org_user', 'system', 'admin'
);

-- Opening tag OIDs (OPN-TAG-001), identical in every tenant and read-only to
-- the application. Never delete or rename a tag; retire it with deprecated.
CREATE TABLE vetchium.opening_tags (
    tag_oid text PRIMARY KEY
        CHECK (char_length(tag_oid) BETWEEN 2 AND 64
            AND tag_oid ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    display_name text NOT NULL
        CHECK (display_name = btrim(display_name)
            AND char_length(display_name) BETWEEN 1 AND 100),
    deprecated boolean NOT NULL DEFAULT false
);

-- display_name above is the English default, so no localized name is 'en'.
CREATE TABLE vetchium.opening_tag_names (
    tag_oid text NOT NULL REFERENCES vetchium.opening_tags (tag_oid),
    language text NOT NULL
        CHECK (language ~ '^[a-z]{2,3}$' AND language <> 'en'),
    display_name text NOT NULL
        CHECK (display_name = btrim(display_name)
            AND char_length(display_name) BETWEEN 1 AND 100),
    PRIMARY KEY (tag_oid, language)
);

INSERT INTO vetchium.opening_tags (tag_oid, display_name)
VALUES
    ('golang', 'Go'),
    ('python', 'Python'),
    ('java', 'Java'),
    ('javascript', 'JavaScript'),
    ('typescript', 'TypeScript'),
    ('rust', 'Rust'),
    ('c-sharp', 'C#'),
    ('c-plus-plus', 'C++'),
    ('kotlin', 'Kotlin'),
    ('swift', 'Swift'),
    ('php', 'PHP'),
    ('sql', 'SQL'),
    ('artificial-intelligence', 'Artificial Intelligence'),
    ('machine-learning', 'Machine Learning'),
    ('generative-ai', 'Generative AI'),
    ('data-science', 'Data Science'),
    ('data-engineering', 'Data Engineering'),
    ('data-analytics', 'Data Analytics'),
    ('cloud-computing', 'Cloud Computing'),
    ('devops', 'DevOps'),
    ('site-reliability-engineering', 'Site Reliability Engineering'),
    ('cybersecurity', 'Cybersecurity'),
    ('frontend-development', 'Frontend Development'),
    ('backend-development', 'Backend Development'),
    ('full-stack-development', 'Full-Stack Development'),
    ('mobile-development', 'Mobile Development'),
    ('embedded-systems', 'Embedded Systems'),
    ('quality-assurance', 'Quality Assurance'),
    ('ui-ux-design', 'UI/UX Design'),
    ('product-management', 'Product Management'),
    ('accounting', 'Accounting'),
    ('financial-analysis', 'Financial Analysis'),
    ('sales', 'Sales'),
    ('marketing', 'Marketing'),
    ('digital-marketing', 'Digital Marketing'),
    ('customer-support', 'Customer Support'),
    ('human-resources', 'Human Resources'),
    ('recruiting', 'Recruiting'),
    ('project-management', 'Project Management'),
    ('supply-chain-management', 'Supply Chain Management'),
    ('logistics', 'Logistics'),
    ('nursing', 'Nursing'),
    ('pharmacy', 'Pharmacy'),
    ('teaching', 'Teaching'),
    ('legal', 'Legal'),
    ('mechanical-engineering', 'Mechanical Engineering'),
    ('civil-engineering', 'Civil Engineering'),
    ('electrical-engineering', 'Electrical Engineering'),
    ('manufacturing', 'Manufacturing'),
    ('hospitality', 'Hospitality');

INSERT INTO vetchium.opening_tag_names (tag_oid, language, display_name)
VALUES
    ('artificial-intelligence', 'de', 'Künstliche Intelligenz'),
    ('artificial-intelligence', 'ta', 'செயற்கை நுண்ணறிவு'),
    ('machine-learning', 'de', 'Maschinelles Lernen'),
    ('data-analytics', 'de', 'Datenanalyse'),
    ('cybersecurity', 'de', 'IT-Sicherheit'),
    ('quality-assurance', 'de', 'Qualitätssicherung'),
    ('product-management', 'de', 'Produktmanagement'),
    ('accounting', 'de', 'Buchhaltung'),
    ('sales', 'de', 'Vertrieb'),
    ('customer-support', 'de', 'Kundenservice'),
    ('human-resources', 'de', 'Personalwesen'),
    ('project-management', 'de', 'Projektmanagement'),
    ('logistics', 'de', 'Logistik'),
    ('nursing', 'de', 'Pflege'),
    ('pharmacy', 'de', 'Pharmazie'),
    ('legal', 'de', 'Recht'),
    ('mechanical-engineering', 'de', 'Maschinenbau'),
    ('civil-engineering', 'de', 'Bauingenieurwesen'),
    ('electrical-engineering', 'de', 'Elektrotechnik'),
    ('manufacturing', 'de', 'Fertigung'),
    ('hospitality', 'de', 'Hotellerie');

REVOKE INSERT, UPDATE, DELETE, TRUNCATE
    ON vetchium.opening_tags, vetchium.opening_tag_names FROM vetchium_app;

-- A foreign key cannot cover array elements, so this trigger keeps
-- org_opening_contents.tag_oids inside the catalog (OPN-TAG-009).
-- +goose StatementBegin
CREATE FUNCTION vetchium.check_opening_tag_oids()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.tag_oids IS NOT NULL AND EXISTS (
        SELECT 1
        FROM unnest(NEW.tag_oids) AS t (tag_oid)
        WHERE NOT EXISTS (
            SELECT 1 FROM vetchium.opening_tags AS o
            WHERE o.tag_oid = t.tag_oid
        )
    ) THEN
        RAISE EXCEPTION 'unknown opening tag in %', NEW.tag_oids
            USING ERRCODE = 'foreign_key_violation';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TABLE vetchium.org_openings (
    org_opening_id uuid NOT NULL,
    org_did uuid NOT NULL,
    opening_number integer NOT NULL CHECK (opening_number >= 1),
    opening_state vetchium.org_opening_state NOT NULL DEFAULT 'draft',
    version integer NOT NULL DEFAULT 1 CHECK (version >= 1),
    revision integer NOT NULL DEFAULT 0 CHECK (revision >= 0),
    -- The next application number; hub-apply allocates it under the row lock.
    next_application_number integer NOT NULL DEFAULT 1
        CHECK (next_application_number >= 1),
    hiring_manager_id uuid,
    recruiter_id uuid,
    internal_notes text,
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    first_published_at timestamptz,
    expires_at timestamptz,
    last_revised_at timestamptz,
    ended_at timestamptz,
    -- An administrator's hide and delete, which change no Opening state
    -- (MOD-OPN-001, MOD-OPN-007).
    moderation_hidden_at timestamptz,
    moderation_deleted_at timestamptz,
    CONSTRAINT org_openings_moderation_deleted_check CHECK (
        moderation_deleted_at IS NULL OR moderation_hidden_at IS NOT NULL
    ),
    CONSTRAINT org_openings_moderation_published_check CHECK (
        moderation_hidden_at IS NULL
        OR opening_state NOT IN ('draft', 'discarded')
    ),
    CONSTRAINT org_openings_org_number_key UNIQUE (org_did, opening_number),
    CONSTRAINT org_openings_notes_check CHECK (
        internal_notes IS NULL OR (
            internal_notes = btrim(internal_notes)
            AND char_length(internal_notes) BETWEEN 1 AND 2000
        )
    ),
    CONSTRAINT org_openings_published_at_check CHECK (
        (first_published_at IS NULL)
        = (opening_state IN ('draft', 'discarded'))
    ),
    CONSTRAINT org_openings_expiry_check CHECK (
        (first_published_at IS NULL AND expires_at IS NULL)
        OR (first_published_at IS NOT NULL AND expires_at IS NOT NULL
            AND expires_at = first_published_at + interval '180 days')
    ),
    CONSTRAINT org_openings_ended_at_check CHECK (
        (ended_at IS NOT NULL)
        = (opening_state IN ('discarded', 'closed', 'expired'))
    ),
    CONSTRAINT org_openings_discarded_empty_check CHECK (
        opening_state <> 'discarded'
        OR (hiring_manager_id IS NULL AND recruiter_id IS NULL
            AND internal_notes IS NULL)
    ),
    CONSTRAINT org_openings_last_revised_check CHECK (
        (last_revised_at IS NULL) = (revision = 0)
    ),
    CONSTRAINT org_openings_timestamps_check CHECK (
        updated_at >= created_at
        AND (first_published_at IS NULL OR first_published_at >= created_at)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_opening_id, country_shard_id),
    UNIQUE (org_opening_id),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (hiring_manager_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (hiring_manager_id),
    FOREIGN KEY (recruiter_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (recruiter_id),
    FOREIGN KEY (created_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE
);

CREATE INDEX org_openings_quota_idx
    ON vetchium.org_openings (org_did, created_at);
CREATE INDEX org_openings_expiry_idx
    ON vetchium.org_openings (expires_at)
    WHERE opening_state IN ('published', 'paused');
CREATE INDEX org_openings_list_idx
    ON vetchium.org_openings (org_did, updated_at DESC, opening_number DESC);
CREATE INDEX org_openings_search_idx
    ON vetchium.org_openings (first_published_at DESC, opening_number DESC)
    WHERE opening_state = 'published';
CREATE INDEX org_openings_hiring_manager_idx
    ON vetchium.org_openings (hiring_manager_id);
CREATE INDEX org_openings_recruiter_idx
    ON vetchium.org_openings (recruiter_id);

-- The ideal-job match search document (OPN-SRCH-015). Declared immutable so
-- a generated column may use it; array_to_string over text[] does not vary.
-- +goose StatementBegin
CREATE FUNCTION vetchium.opening_search_document(
    title text, tag_oids text[], description text)
RETURNS tsvector
LANGUAGE sql
IMMUTABLE
PARALLEL SAFE
AS $$
    SELECT setweight(to_tsvector('simple', coalesce(title, '')), 'A')
        || setweight(to_tsvector('simple', replace(
            coalesce(array_to_string(tag_oids, ' '), ''), '-', ' ')), 'B')
        || setweight(to_tsvector('simple', coalesce(description, '')), 'C');
$$;
-- +goose StatementEnd

-- The OR of the ideal job's lexemes, each quoted and escaped (OPN-SRCH-015);
-- NULL when the text has no lexeme, which matches nothing.
-- +goose StatementBegin
CREATE FUNCTION vetchium.ideal_job_tsquery(ideal_job text)
RETURNS tsquery
LANGUAGE sql
IMMUTABLE
PARALLEL SAFE
AS $$
    SELECT to_tsquery('simple', string_agg(
        '''' || replace(replace(lexeme, '\', '\\'), '''', '''''') || '''',
        ' | '))
    FROM unnest(to_tsvector('simple', ideal_job));
$$;
-- +goose StatementEnd

-- Keep these constraints in step with common.OpeningContent.Validate. A draft
-- may be incomplete; only the live slot must be complete.
CREATE TABLE vetchium.org_opening_contents (
    org_opening_id uuid NOT NULL,
    slot vetchium.org_opening_content_slot NOT NULL,
    title text,
    description text,
    language text,
    employing_country text,
    work_arrangement vetchium.org_opening_work_arrangement,
    location_details text,
    remote_eligibility vetchium.org_opening_remote_eligibility,
    remote_countries text[],
    employment_type vetchium.org_opening_employment_type,
    positions integer,
    experience_min integer,
    experience_max integer,
    minimum_education vetchium.org_opening_education,
    salary_currency text,
    salary_min bigint,
    salary_max bigint,
    salary_period vetchium.org_opening_salary_period,
    -- Application questions (HP-QST-001) as the contract's question list;
    -- NULL means none. orgs-api validates each question.
    questions jsonb,
    -- Opening tag OIDs in the Org's chosen order (OPN-TAG-007); NULL means none.
    tag_oids text[],
    -- Set on the live content of an Opening Vetchium deleted, whose words are
    -- cleared (MOD-OPN-007).
    moderation_removed boolean NOT NULL DEFAULT false,
    updated_by uuid NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    complete boolean GENERATED ALWAYS AS (
        title IS NOT NULL AND description IS NOT NULL
        AND language IS NOT NULL AND employing_country IS NOT NULL
        AND work_arrangement IS NOT NULL AND employment_type IS NOT NULL
        AND positions IS NOT NULL
        AND (work_arrangement <> 'remote' OR remote_eligibility IS NOT NULL)
    ) STORED,
    search_document tsvector GENERATED ALWAYS AS (
        vetchium.opening_search_document(title, tag_oids, description)
    ) STORED,
    PRIMARY KEY (org_opening_id, slot, country_shard_id),
    CONSTRAINT org_opening_contents_title_check CHECK (
        title IS NULL OR (title = btrim(title)
            AND char_length(title) BETWEEN 1 AND 200)
    ),
    CONSTRAINT org_opening_contents_description_check CHECK (
        description IS NULL OR (description = btrim(description)
            AND char_length(description) BETWEEN 1 AND 20000)
    ),
    CONSTRAINT org_opening_contents_language_check CHECK (
        language IS NULL OR language ~ '^[a-z]{2,3}$'
    ),
    CONSTRAINT org_opening_contents_country_check CHECK (
        employing_country IS NULL
        OR employing_country ~ '^[A-Z]{2}$'
    ),
    CONSTRAINT org_opening_contents_location_check CHECK (
        location_details IS NULL OR (location_details = btrim(location_details)
            AND char_length(location_details) <= 2000)
    ),
    CONSTRAINT org_opening_contents_remote_check CHECK (
        (remote_eligibility IS NULL AND remote_countries IS NULL)
        OR (remote_eligibility IS NOT NULL
            AND work_arrangement = 'remote' AND (
            (remote_eligibility = 'worldwide' AND remote_countries IS NULL)
            OR (remote_eligibility = 'countries'
                AND remote_countries IS NOT NULL
                AND cardinality(remote_countries) > 0
                AND array_position(remote_countries, NULL) IS NULL
                AND vetchium.array_is_distinct(remote_countries)
                AND array_to_string(remote_countries, ',')
                    ~ '^([A-Z]{2})(,[A-Z]{2})*$'
                AND (employing_country IS NULL
                    OR employing_country = ANY(remote_countries)))
        ))
    ),
    CONSTRAINT org_opening_contents_remote_arrangement_check CHECK (
        remote_eligibility IS NULL OR (
            work_arrangement IS NOT NULL AND work_arrangement = 'remote')
    ),
    CONSTRAINT org_opening_contents_positions_check CHECK (
        positions IS NULL OR positions BETWEEN 1 AND 10
    ),
    CONSTRAINT org_opening_contents_experience_check CHECK (
        (experience_min IS NULL OR experience_min BETWEEN 0 AND 50)
        AND (experience_max IS NULL OR experience_max BETWEEN 0 AND 50)
        AND (experience_min IS NULL OR experience_max IS NULL
            OR experience_min <= experience_max)
    ),
    CONSTRAINT org_opening_contents_salary_check CHECK (
        (salary_currency IS NULL AND salary_min IS NULL
            AND salary_max IS NULL AND salary_period IS NULL)
        OR (salary_currency IS NOT NULL AND salary_min IS NOT NULL
            AND salary_max IS NOT NULL AND salary_period IS NOT NULL
            AND salary_currency ~ '^[A-Z]{3}$'
            AND salary_min >= 0 AND salary_min <= salary_max
            AND salary_max BETWEEN 1 AND 1000000000000)
    ),
    CONSTRAINT org_opening_contents_questions_check CHECK (
        questions IS NULL OR (jsonb_typeof(questions) = 'array'
            AND jsonb_array_length(questions) BETWEEN 1 AND 10)
    ),
    CONSTRAINT org_opening_contents_tags_check CHECK (
        tag_oids IS NULL OR (cardinality(tag_oids) BETWEEN 1 AND 5
            AND array_position(tag_oids, NULL) IS NULL
            AND vetchium.array_is_distinct(tag_oids)
            AND array_to_string(tag_oids, ',')
                ~ '^[a-z0-9]+(-[a-z0-9]+)*(,[a-z0-9]+(-[a-z0-9]+)*)*$')
    ),
    CONSTRAINT org_opening_contents_live_complete_check CHECK (
        slot <> 'live' OR complete OR moderation_removed
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (org_opening_id, country_shard_id)
        REFERENCES vetchium.org_openings (org_opening_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (updated_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE
);

CREATE TRIGGER org_opening_contents_tag_oids_known
BEFORE INSERT OR UPDATE OF tag_oids ON vetchium.org_opening_contents
FOR EACH ROW EXECUTE FUNCTION vetchium.check_opening_tag_oids();
CREATE INDEX org_opening_contents_search_document_idx
    ON vetchium.org_opening_contents USING gin (search_document);

CREATE TABLE vetchium.org_opening_team_members (
    org_opening_id uuid NOT NULL,
    org_user_id uuid NOT NULL,
    PRIMARY KEY (org_opening_id, org_user_id, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (org_opening_id, country_shard_id)
        REFERENCES vetchium.org_openings (org_opening_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (org_user_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX org_opening_team_members_user_idx
    ON vetchium.org_opening_team_members (org_user_id);

CREATE TABLE vetchium.org_opening_requests (
    org_opening_request_id uuid NOT NULL,
    org_opening_id uuid NOT NULL,
    request_kind vetchium.org_opening_request_kind NOT NULL,
    request_state vetchium.org_opening_request_state NOT NULL DEFAULT 'pending',
    requested_by uuid NOT NULL,
    requested_at timestamptz NOT NULL DEFAULT now(),
    request_note text,
    decided_by uuid,
    decided_at timestamptz,
    decision_note text,
    self_approved boolean NOT NULL DEFAULT false,
    -- A close request's choice to mark every non-terminal application
    -- not_progressing when the close applies (HP-APP-005).
    mark_applications_not_progressing boolean NOT NULL DEFAULT false,
    CONSTRAINT org_opening_requests_close_check CHECK (
        NOT mark_applications_not_progressing OR request_kind = 'close'
    ),
    CONSTRAINT org_opening_requests_pending_check CHECK (
        (request_state = 'pending') = (decided_at IS NULL)
    ),
    CONSTRAINT org_opening_requests_rejected_note_check CHECK (
        request_state <> 'rejected' OR decision_note IS NOT NULL
    ),
    CONSTRAINT org_opening_requests_decider_check CHECK (
        (request_state IN ('approved', 'rejected', 'withdrawn'))
        = (decided_by IS NOT NULL)
    ),
    CONSTRAINT org_opening_requests_self_approved_check CHECK (
        NOT self_approved OR request_state = 'approved'
    ),
    CONSTRAINT org_opening_requests_notes_check CHECK (
        (request_note IS NULL OR (request_note = btrim(request_note)
            AND char_length(request_note) BETWEEN 1 AND 2000))
        AND (decision_note IS NULL OR (decision_note = btrim(decision_note)
            AND char_length(decision_note) BETWEEN 1 AND 2000))
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_opening_request_id, country_shard_id),
    FOREIGN KEY (org_opening_id, country_shard_id)
        REFERENCES vetchium.org_openings (org_opening_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (requested_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (decided_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE
);
CREATE UNIQUE INDEX org_opening_requests_one_pending_idx
    ON vetchium.org_opening_requests (org_opening_id)
    WHERE request_state = 'pending';

CREATE TABLE vetchium.org_opening_history (
    org_opening_history_id uuid NOT NULL,
    org_opening_id uuid NOT NULL,
    action vetchium.org_opening_history_action NOT NULL,
    -- Only a job or an administrator writes another kind than the default.
    actor_kind vetchium.org_opening_actor_kind NOT NULL DEFAULT 'org_user',
    actor_org_user_id uuid,
    org_opening_request_id uuid,
    request_kind vetchium.org_opening_request_kind,
    request_state vetchium.org_opening_request_state,
    opening_version integer NOT NULL CHECK (opening_version >= 1),
    source_opening_number integer CHECK (source_opening_number >= 1),
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_opening_history_actor_check CHECK (
        actor_org_user_id IS NULL OR actor_kind = 'org_user'
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_opening_history_id, country_shard_id),
    FOREIGN KEY (org_opening_id, country_shard_id)
        REFERENCES vetchium.org_openings (org_opening_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (actor_org_user_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (actor_org_user_id),
    FOREIGN KEY (org_opening_request_id, country_shard_id)
        REFERENCES vetchium.org_opening_requests
            (org_opening_request_id, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX org_opening_history_list_idx
    ON vetchium.org_opening_history
    (org_opening_id, created_at DESC, org_opening_history_id DESC);

-- Marketplace Listings (agent-guides/marketplace.md): one per (provider Org,
-- Capability). Only `listed` appears in search. There is no amount or fee
-- column anywhere (MKT-GEN-001); the indicative price is free text. Element
-- uniqueness and vocabularies of the arrays are the contract's to validate.
CREATE TYPE vetchium.org_listing_state AS ENUM (
    'draft',
    'listed',
    'unlisted'
);

CREATE TABLE vetchium.org_listings (
    org_listing_id uuid NOT NULL,
    org_did uuid NOT NULL,
    capability_oid text NOT NULL
        REFERENCES vetchium.capabilities (capability_oid),
    listing_state vetchium.org_listing_state NOT NULL DEFAULT 'draft',
    version integer NOT NULL DEFAULT 1 CHECK (version >= 1),
    headline text NOT NULL,
    description text NOT NULL,
    service_worldwide boolean NOT NULL,
    service_countries text[] NOT NULL,
    languages text[] NOT NULL,
    indicative_price text,
    -- Both belong to `background_check` Listings alone.
    check_types text[] NOT NULL,
    consent_disclosure text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_listings_headline_check CHECK (
        headline = btrim(headline) AND char_length(headline) BETWEEN 1 AND 200
    ),
    CONSTRAINT org_listings_description_check CHECK (
        description = btrim(description)
        AND char_length(description) BETWEEN 1 AND 10000
    ),
    CONSTRAINT org_listings_service_check CHECK (
        (service_worldwide AND cardinality(service_countries) = 0)
        OR (NOT service_worldwide
            AND cardinality(service_countries) BETWEEN 1 AND 250)
    ),
    CONSTRAINT org_listings_languages_check CHECK (
        cardinality(languages) <= 20
    ),
    CONSTRAINT org_listings_price_check CHECK (
        indicative_price IS NULL OR (
            indicative_price = btrim(indicative_price)
            AND char_length(indicative_price) BETWEEN 1 AND 500
        )
    ),
    CONSTRAINT org_listings_background_check CHECK (
        CASE WHEN capability_oid = 'background_check' THEN
            cardinality(check_types) BETWEEN 1 AND 20
            AND consent_disclosure IS NOT NULL
            AND consent_disclosure = btrim(consent_disclosure)
            AND char_length(consent_disclosure) BETWEEN 1 AND 5000
        ELSE
            cardinality(check_types) = 0 AND consent_disclosure IS NULL
        END
    ),
    CONSTRAINT org_listings_timestamps_check CHECK (updated_at >= created_at),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_listing_id, country_shard_id),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE UNIQUE INDEX org_listings_capability_key
    ON vetchium.org_listings (org_did, capability_oid);
CREATE INDEX org_listings_search_idx
    ON vetchium.org_listings (capability_oid, org_did)
    WHERE listing_state = 'listed';

-- Marketplace engagements (agent-guides/marketplace.md). The consumer's
-- tenant is authoritative; the provider's tenant keeps only the projection
-- below, fed by the consumer's outbox (MKT-GEN-004). The provider is a DID
-- and a recorded name, never a reference, because it may live in another
-- tenant.
CREATE TYPE vetchium.org_engagement_state AS ENUM (
    'proposed',
    'active',
    'declined',
    'withdrawn',
    'expired',
    'ended'
);

CREATE TYPE vetchium.org_engagement_party AS ENUM ('consumer', 'provider');

CREATE TABLE vetchium.org_engagements (
    engagement_id uuid NOT NULL,
    consumer_org_did uuid NOT NULL,
    provider_org_did uuid NOT NULL,
    provider_domain text NOT NULL,
    provider_display_name text NOT NULL,
    capability_oid text NOT NULL
        REFERENCES vetchium.capabilities (capability_oid),
    engagement_state vetchium.org_engagement_state NOT NULL DEFAULT 'proposed',
    -- Proposals awaiting a decision list first, then active, then the rest.
    state_rank smallint GENERATED ALWAYS AS (
        CASE engagement_state
            WHEN 'proposed' THEN 0 WHEN 'active' THEN 1 ELSE 2
        END
    ) STORED,
    version integer NOT NULL DEFAULT 1 CHECK (version >= 1),
    message text,
    consumer_reference text,
    provider_reference text,
    end_note text,
    ended_by vetchium.org_engagement_party,
    proposed_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    decided_at timestamptz,
    ended_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_engagements_not_self CHECK (
        consumer_org_did <> provider_org_did
    ),
    CONSTRAINT org_engagements_names_check CHECK (
        provider_domain = btrim(provider_domain)
        AND char_length(provider_domain) BETWEEN 3 AND 253
        AND provider_display_name = btrim(provider_display_name)
        AND char_length(provider_display_name) BETWEEN 1 AND 200
    ),
    CONSTRAINT org_engagements_text_check CHECK (
        (message IS NULL OR (message = btrim(message)
            AND char_length(message) BETWEEN 1 AND 2000))
        AND (consumer_reference IS NULL OR (
            consumer_reference = btrim(consumer_reference)
            AND char_length(consumer_reference) BETWEEN 1 AND 200))
        AND (provider_reference IS NULL OR (
            provider_reference = btrim(provider_reference)
            AND char_length(provider_reference) BETWEEN 1 AND 200))
        AND (end_note IS NULL OR (end_note = btrim(end_note)
            AND char_length(end_note) BETWEEN 1 AND 2000))
    ),
    CONSTRAINT org_engagements_end_check CHECK (
        CASE WHEN engagement_state = 'ended' THEN
            ended_by IS NOT NULL AND ended_at IS NOT NULL
        ELSE
            ended_by IS NULL AND ended_at IS NULL AND end_note IS NULL
        END
    ),
    CONSTRAINT org_engagements_times_check CHECK (
        expires_at > proposed_at AND updated_at >= created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (engagement_id, country_shard_id),
    UNIQUE (engagement_id),
    FOREIGN KEY (consumer_org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE UNIQUE INDEX org_engagements_live_key
    ON vetchium.org_engagements
    (consumer_org_did, provider_org_did, capability_oid)
    WHERE engagement_state IN ('proposed', 'active');
CREATE INDEX org_engagements_list_idx
    ON vetchium.org_engagements
    (consumer_org_did, state_rank, proposed_at DESC, engagement_id DESC);
CREATE INDEX org_engagements_expiry_idx
    ON vetchium.org_engagements (expires_at)
    WHERE engagement_state = 'proposed';

-- The consumer's engagements with the consumer Org's domain and name, under
-- the column names of the provider-side projection, so both sides read and
-- map one shape.
CREATE VIEW vetchium.org_engagement_snapshots AS
SELECT e.engagement_id, e.version, e.consumer_org_did,
    d.domain::text AS consumer_domain,
    o.display_name AS consumer_display_name,
    e.provider_org_did, e.provider_domain, e.provider_display_name,
    e.capability_oid, e.engagement_state, e.state_rank, e.message,
    e.consumer_reference, e.provider_reference, e.end_note, e.ended_by,
    e.proposed_at, e.expires_at, e.decided_at, e.ended_at, e.updated_at
FROM vetchium.org_engagements AS e
JOIN vetchium.orgs AS o ON o.org_did = e.consumer_org_did
JOIN vetchium.org_domains AS d ON d.org_did = e.consumer_org_did;

CREATE TABLE vetchium.org_engagement_projections (
    engagement_id uuid NOT NULL,
    provider_org_did uuid NOT NULL,
    version integer NOT NULL CHECK (version >= 1),
    consumer_org_did uuid NOT NULL,
    consumer_domain text NOT NULL,
    consumer_display_name text NOT NULL,
    provider_domain text NOT NULL,
    provider_display_name text NOT NULL,
    -- No reference to the Capability table: the consumer's tenant may know a
    -- Capability this tenant does not yet, and a projection must not refuse it.
    capability_oid text NOT NULL
        CHECK (capability_oid ~ '^[a-z]+(_[a-z]+)*$'),
    engagement_state vetchium.org_engagement_state NOT NULL,
    state_rank smallint GENERATED ALWAYS AS (
        CASE engagement_state
            WHEN 'proposed' THEN 0 WHEN 'active' THEN 1 ELSE 2
        END
    ) STORED,
    message text,
    consumer_reference text,
    provider_reference text,
    end_note text,
    ended_by vetchium.org_engagement_party,
    proposed_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    decided_at timestamptz,
    ended_at timestamptz,
    updated_at timestamptz NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_engagement_projections_not_self CHECK (
        consumer_org_did <> provider_org_did
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (engagement_id, country_shard_id),
    UNIQUE (engagement_id),
    FOREIGN KEY (provider_org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX org_engagement_projections_list_idx
    ON vetchium.org_engagement_projections
    (provider_org_did, state_rank, proposed_at DESC, engagement_id DESC);

-- The agency user who looks after a Job (an Opening assigned to a `sourcing`
-- engagement), agency-private and kept in the agency's tenant
-- (agent-guides/marketplace.md, MKT-OWN). Clearing keeps the row with a NULL
-- owner so the version keeps rising. The Opening itself stays in the client's
-- tenant; a row whose Opening was unassigned or whose engagement ended is
-- inert, because every Jobs list reads live from the client's tenant.
CREATE TABLE vetchium.org_job_owners (
    engagement_id uuid NOT NULL,
    opening_number integer NOT NULL CHECK (opening_number >= 1),
    org_did uuid NOT NULL,
    owner_org_user_id uuid,
    version integer NOT NULL CHECK (version >= 1),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (engagement_id, opening_number, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (engagement_id, country_shard_id)
        REFERENCES vetchium.org_engagement_projections
            (engagement_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (owner_org_user_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (owner_org_user_id)
);
CREATE INDEX org_job_owners_owner_idx
    ON vetchium.org_job_owners (owner_org_user_id)
    WHERE owner_org_user_id IS NOT NULL;

-- Hiring pipelines (agent-guides/hiring-pipeline.md). A template is a named
-- stage list an Org copies into new Openings; editing one never changes an
-- Opening. Stage positions are written 1..n from the submitted order.
CREATE TABLE vetchium.org_pipeline_templates (
    org_pipeline_template_id uuid NOT NULL,
    org_did uuid NOT NULL,
    name text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_pipeline_templates_name_check CHECK (
        name = btrim(name) AND char_length(name) BETWEEN 1 AND 100
    ),
    CONSTRAINT org_pipeline_templates_timestamps_check CHECK (
        updated_at >= created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_pipeline_template_id, country_shard_id),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE UNIQUE INDEX org_pipeline_templates_name_key
    ON vetchium.org_pipeline_templates (org_did, lower(name));
CREATE INDEX org_pipeline_templates_list_idx
    ON vetchium.org_pipeline_templates
    (org_did, lower(name), org_pipeline_template_id);

CREATE TABLE vetchium.org_pipeline_template_stages (
    org_pipeline_template_id uuid NOT NULL,
    position smallint NOT NULL CHECK (position BETWEEN 1 AND 15),
    name text NOT NULL,
    stage_kind vetchium.pipeline_stage_kind NOT NULL,
    -- FeedbackCriterion[] (HP-FRM-001).
    feedback_form jsonb NOT NULL DEFAULT '[]',
    PRIMARY KEY (org_pipeline_template_id, position, country_shard_id),
    CONSTRAINT org_pipeline_template_stages_name_check CHECK (
        name = btrim(name) AND char_length(name) BETWEEN 1 AND 100
    ),
    CONSTRAINT org_pipeline_template_stages_feedback_form_check CHECK (
        jsonb_typeof(feedback_form) = 'array'
        AND jsonb_array_length(feedback_form) <= 10
        AND (stage_kind = 'interview'
            OR jsonb_array_length(feedback_form) = 0)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (org_pipeline_template_id, country_shard_id)
        REFERENCES vetchium.org_pipeline_templates
            (org_pipeline_template_id, country_shard_id)
        ON DELETE CASCADE
);

-- An Opening owns its pipeline. The unique position is deferred so one
-- statement can reorder stages.
CREATE TABLE vetchium.org_opening_stages (
    org_opening_stage_id uuid NOT NULL,
    org_opening_id uuid NOT NULL,
    position smallint NOT NULL CHECK (position BETWEEN 1 AND 15),
    name text NOT NULL,
    stage_kind vetchium.pipeline_stage_kind NOT NULL,
    -- FeedbackCriterion[] (HP-FRM-001); feedback keeps its own snapshot.
    feedback_form jsonb NOT NULL DEFAULT '[]',
    CONSTRAINT org_opening_stages_position_key
        UNIQUE (org_opening_id, position) DEFERRABLE INITIALLY DEFERRED,
    CONSTRAINT org_opening_stages_opening_key
        UNIQUE (org_opening_stage_id, org_opening_id, country_shard_id),
    CONSTRAINT org_opening_stages_name_check CHECK (
        name = btrim(name) AND char_length(name) BETWEEN 1 AND 100
    ),
    CONSTRAINT org_opening_stages_feedback_form_check CHECK (
        jsonb_typeof(feedback_form) = 'array'
        AND jsonb_array_length(feedback_form) <= 10
        AND (stage_kind = 'interview'
            OR jsonb_array_length(feedback_form) = 0)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_opening_stage_id, country_shard_id),
    FOREIGN KEY (org_opening_id, country_shard_id)
        REFERENCES vetchium.org_openings (org_opening_id, country_shard_id)
        ON DELETE CASCADE
);

-- Applications (agent-guides/hiring-pipeline.md). They belong to the Opening's
-- Org and are written only by the hub-apply command and the Org's own
-- transitions. An applicant is one row per (Org, person); every other row
-- references the applicant id, never the Hub user DID, which has no foreign
-- key because the Hub user may live in another tenant.
CREATE TYPE vetchium.org_applicant_kind AS ENUM ('hub_user');
CREATE TYPE vetchium.org_application_state AS ENUM (
    'submitted', 'in_pipeline', 'offered', 'offer_accepted', 'offer_declined',
    'joined', 'did_not_join', 'not_progressing', 'withdrawn'
);
CREATE TYPE vetchium.org_application_stage_status AS ENUM (
    'pending', 'completed', 'skipped'
);
CREATE TYPE vetchium.org_application_history_action AS ENUM (
    'applied', 'shortlisted', 'stage_moved', 'offer_extended',
    'offer_withdrawn', 'offer_accepted', 'offer_declined', 'joined',
    'did_not_join', 'not_progressing', 'withdrawn', 'stage_completed',
    'separated', 'joined_corrected', 'separated_corrected',
    'interview_scheduled', 'interview_changed', 'interview_cancelled',
    'interview_completed', 'interview_no_show', 'interview_accepted',
    'interview_reschedule_requested', 'interview_feedback_submitted',
    'assessment_recorded', 'background_check_consent_requested',
    'background_check_consent_given', 'background_check_consent_declined',
    'background_check_result_recorded', 'routed', 'removed',
    'offer_deadline_moved'
);
CREATE TYPE vetchium.org_application_actor_kind AS ENUM (
    'applicant', 'org_user', 'provider', 'system', 'admin'
);

CREATE TABLE vetchium.org_applicants (
    org_applicant_id uuid NOT NULL,
    org_did uuid NOT NULL,
    applicant_kind vetchium.org_applicant_kind NOT NULL,
    hub_user_did uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_applicants_kind_check CHECK (
        applicant_kind <> 'hub_user' OR hub_user_did IS NOT NULL
    ),
    CONSTRAINT org_applicants_hub_user_key UNIQUE (org_did, hub_user_did),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_applicant_id, country_shard_id),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE
);

-- A candidacy (in_pipeline, offered, offer_accepted) is always at a stage;
-- removing a stage that holds one is refused by the pipeline statement, and
-- ON DELETE SET NULL turns a concurrent race into a failed check instead of
-- a candidate without a stage.
CREATE TABLE vetchium.org_applications (
    org_application_id uuid NOT NULL,
    org_opening_id uuid NOT NULL,
    application_number integer NOT NULL CHECK (application_number >= 1),
    org_applicant_id uuid NOT NULL,
    application_state vetchium.org_application_state NOT NULL
        DEFAULT 'submitted',
    version integer NOT NULL DEFAULT 1 CHECK (version >= 1),
    snapshot jsonb NOT NULL,
    cover_note text,
    -- The live questions at apply time, each with its answer (HP-QST-005);
    -- written once. Retention empties it.
    answers jsonb NOT NULL DEFAULT '[]',
    current_stage_id uuid,
    -- When the offer that led to offer_accepted was extended; the offer
    -- extension writes it, and joined_on may not precede it (HP-STA-005).
    offer_extended_at timestamptz,
    -- Facts the Org records. Each *_recorded_at is the first recording, which
    -- opens the 90-day correction window; history keeps every value.
    joined_on date,
    joined_recorded_at timestamptz,
    separated_on date,
    separated_recorded_at timestamptz,
    -- Retention (HP-RET-001) replaces the snapshot with the display name
    -- "Removed applicant" and clears everything personal; the numbers,
    -- states, dates, and history stay.
    removed_at timestamptz,
    -- When the next unanswered interview starts: the instant the Hub
    -- projection's interview_response action stops being true (HP-HUB-007).
    -- Every projection event rewrites it; the refresh job re-reports the
    -- application once it passes.
    hub_refresh_at timestamptz,
    -- One sourcing engagement may be credited with the application (MKT-SRC-001).
    credited_engagement_id uuid,
    referral_route text CHECK (referral_route IS NULL OR referral_route IN ('suggested', 'declared')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_applications_number_key
        UNIQUE (org_opening_id, application_number),
    CONSTRAINT org_applications_applicant_key
        UNIQUE (org_opening_id, org_applicant_id),
    CONSTRAINT org_applications_referral_check CHECK (
        (credited_engagement_id IS NULL) = (referral_route IS NULL)
    ),
    CONSTRAINT org_applications_snapshot_check CHECK (
        jsonb_typeof(snapshot) = 'object'
        AND jsonb_typeof(snapshot -> 'display_name') = 'string'
    ),
    CONSTRAINT org_applications_cover_note_check CHECK (
        cover_note IS NULL OR (
            cover_note = btrim(cover_note)
            AND char_length(cover_note) BETWEEN 1 AND 5000
        )
    ),
    CONSTRAINT org_applications_answers_check CHECK (
        jsonb_typeof(answers) = 'array' AND jsonb_array_length(answers) <= 10
    ),
    CONSTRAINT org_applications_stage_check CHECK (
        application_state <> 'submitted' OR current_stage_id IS NULL
    ),
    CONSTRAINT org_applications_candidacy_stage_check CHECK (
        application_state NOT IN ('in_pipeline', 'offered', 'offer_accepted')
        OR current_stage_id IS NOT NULL
    ),
    CONSTRAINT org_applications_timestamps_check CHECK (
        updated_at >= created_at
    ),
    CONSTRAINT org_applications_joined_check CHECK (
        (application_state = 'joined') = (joined_on IS NOT NULL)
        AND (joined_on IS NULL) = (joined_recorded_at IS NULL)
    ),
    CONSTRAINT org_applications_separated_check CHECK (
        (separated_on IS NULL) = (separated_recorded_at IS NULL)
        AND (separated_on IS NULL OR (
            joined_on IS NOT NULL AND separated_on > joined_on
            AND separated_on <= joined_on + 365
        ))
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_application_id, country_shard_id),
    UNIQUE (org_application_id),
    FOREIGN KEY (org_opening_id, country_shard_id)
        REFERENCES vetchium.org_openings (org_opening_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (org_applicant_id, country_shard_id)
        REFERENCES vetchium.org_applicants (org_applicant_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (current_stage_id, country_shard_id)
        REFERENCES vetchium.org_opening_stages
            (org_opening_stage_id, country_shard_id)
        ON DELETE SET NULL (current_stage_id),
    FOREIGN KEY (credited_engagement_id, country_shard_id)
        REFERENCES vetchium.org_engagements (engagement_id, country_shard_id)
        ON DELETE SET NULL (credited_engagement_id)
);
CREATE INDEX org_applications_stage_idx
    ON vetchium.org_applications (current_stage_id)
    WHERE current_stage_id IS NOT NULL;
CREATE INDEX org_applications_credited_engagement_idx
    ON vetchium.org_applications (credited_engagement_id)
    WHERE credited_engagement_id IS NOT NULL;
CREATE INDEX org_applications_hub_refresh_idx
    ON vetchium.org_applications (hub_refresh_at)
    WHERE hub_refresh_at IS NOT NULL;
CREATE INDEX org_applications_retention_idx
    ON vetchium.org_applications (updated_at)
    WHERE removed_at IS NULL AND application_state IN
        ('offer_declined', 'did_not_join', 'not_progressing', 'withdrawn');
CREATE INDEX org_applications_joined_retention_idx
    ON vetchium.org_applications (joined_on)
    WHERE removed_at IS NULL AND application_state = 'joined';

-- One row per stage of the Opening's pipeline for a candidacy, written when
-- the applicant is shortlisted. Deleting a stage deletes its records.
CREATE TABLE vetchium.org_application_stages (
    org_application_id uuid NOT NULL,
    org_opening_stage_id uuid NOT NULL,
    stage_status vetchium.org_application_stage_status NOT NULL
        DEFAULT 'pending',
    PRIMARY KEY (org_application_id, org_opening_stage_id, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (org_application_id, country_shard_id)
        REFERENCES vetchium.org_applications
            (org_application_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (org_opening_stage_id, country_shard_id)
        REFERENCES vetchium.org_opening_stages
            (org_opening_stage_id, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX org_application_stages_stage_idx
    ON vetchium.org_application_stages (org_opening_stage_id);

-- What a consumer attached to an Opening (agent-guides/marketplace.md,
-- MKT-ASG): an active `sourcing` engagement to the whole Opening, or an
-- engagement of the Capability that performs a stage's kind to that stage.
-- The statements that assign check the Capability and the caps; ending the
-- engagement deletes its assignments, and so every route through them.
CREATE TABLE vetchium.org_engagement_assignments (
    assignment_id uuid NOT NULL,
    engagement_id uuid NOT NULL,
    org_opening_id uuid NOT NULL,
    -- NULL assigns the engagement to the whole Opening.
    org_opening_stage_id uuid,
    assigned_by uuid,
    assigned_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_engagement_assignments_stage_fkey
        FOREIGN KEY (org_opening_stage_id, org_opening_id, country_shard_id)
        REFERENCES vetchium.org_opening_stages
        (org_opening_stage_id, org_opening_id, country_shard_id)
        ON DELETE CASCADE,
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (assignment_id, country_shard_id),
    FOREIGN KEY (engagement_id, country_shard_id)
        REFERENCES vetchium.org_engagements (engagement_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (org_opening_id, country_shard_id)
        REFERENCES vetchium.org_openings (org_opening_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (assigned_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (assigned_by)
);
CREATE UNIQUE INDEX org_engagement_assignments_opening_key
    ON vetchium.org_engagement_assignments (engagement_id, org_opening_id)
    WHERE org_opening_stage_id IS NULL;
CREATE UNIQUE INDEX org_engagement_assignments_stage_key
    ON vetchium.org_engagement_assignments (engagement_id, org_opening_stage_id)
    WHERE org_opening_stage_id IS NOT NULL;
CREATE INDEX org_engagement_assignments_list_idx
    ON vetchium.org_engagement_assignments
    (org_opening_id, assigned_at, assignment_id);

-- The provider performing a candidacy's current stage, through an assignment
-- of that stage. A candidacy has at most one route, and only while it is at
-- the stage: every statement that moves or ends a candidacy calls
-- end_provider_access. The consent disclosure and check types of a
-- `background_check` Listing are copied from the provider's tenant when the
-- candidacy is routed (MKT-DAT-009).
CREATE TABLE vetchium.org_application_routes (
    org_application_id uuid NOT NULL,
    -- What the provider calls the work. Routing again makes a new one, so an
    -- old id never reaches new work and the provider never learns an
    -- application number.
    route_id uuid NOT NULL UNIQUE,
    assignment_id uuid NOT NULL,
    consent_disclosure text,
    listing_check_types text[] NOT NULL DEFAULT '{}',
    routed_by uuid,
    routed_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_application_routes_disclosure_check CHECK (
        consent_disclosure IS NULL OR (
            consent_disclosure = btrim(consent_disclosure)
            AND char_length(consent_disclosure) BETWEEN 1 AND 5000
        )
    ),
    CONSTRAINT org_application_routes_check_types_check CHECK (
        cardinality(listing_check_types) <= 20
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_application_id, country_shard_id),
    FOREIGN KEY (org_application_id, country_shard_id)
        REFERENCES vetchium.org_applications
            (org_application_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (assignment_id, country_shard_id)
        REFERENCES vetchium.org_engagement_assignments
            (assignment_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (routed_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (routed_by)
);
CREATE INDEX org_application_routes_assignment_idx
    ON vetchium.org_application_routes (assignment_id);

-- History holds numbers, actions, states, and dates, never notes, feedback,
-- or snapshot text.
CREATE TABLE vetchium.org_application_history (
    org_application_history_id uuid NOT NULL,
    org_application_id uuid NOT NULL,
    action vetchium.org_application_history_action NOT NULL,
    actor_kind vetchium.org_application_actor_kind NOT NULL,
    actor_org_user_id uuid,
    application_state vetchium.org_application_state NOT NULL,
    application_version integer NOT NULL CHECK (application_version >= 1),
    -- The stage a shortlist, move, or completion concerns, and the dates a
    -- joining or separation entry records.
    org_opening_stage_id uuid,
    joined_on date,
    separated_on date,
    -- The interview an interview action concerns.
    interview_number integer CHECK (interview_number >= 1),
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_application_history_actor_check CHECK (
        actor_org_user_id IS NULL OR actor_kind = 'org_user'
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_application_history_id, country_shard_id),
    FOREIGN KEY (org_application_id, country_shard_id)
        REFERENCES vetchium.org_applications
            (org_application_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (actor_org_user_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (actor_org_user_id),
    FOREIGN KEY (org_opening_stage_id, country_shard_id)
        REFERENCES vetchium.org_opening_stages
            (org_opening_stage_id, country_shard_id)
        ON DELETE SET NULL (org_opening_stage_id)
);
CREATE INDEX org_application_history_list_idx
    ON vetchium.org_application_history
    (org_application_id, created_at DESC, org_application_history_id DESC);

-- Offer letters (agent-guides/object-storage.md, Offer letters): the
-- database owns their metadata and lifecycle, the tenant's object store the
-- bytes. An Org user holds at most one unclaimed (uploading or uploaded)
-- letter; an offer claims it (active), and an active letter is never queued
-- for deletion while its offer references it.
CREATE TYPE vetchium.org_offer_letter_state AS ENUM (
    'uploading', 'uploaded', 'active', 'pending_delete'
);
CREATE TABLE vetchium.org_offer_letter_objects (
    object_id uuid NOT NULL,
    org_did uuid NOT NULL,
    uploaded_by uuid,
    byte_size integer NOT NULL CHECK (byte_size BETWEEN 1 AND 5242880),
    content_sha256 bytea NOT NULL CHECK (octet_length(content_sha256) = 32),
    state vetchium.org_offer_letter_state NOT NULL DEFAULT 'uploading',
    attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    lease_token uuid,
    leased_until timestamptz,
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now(),
    upload_expires_at timestamptz,
    delete_requested_at timestamptz,
    CONSTRAINT org_offer_letter_objects_state_check CHECK (
        (state IN ('uploading', 'uploaded') AND upload_expires_at IS NOT NULL
            AND delete_requested_at IS NULL) OR
        (state = 'active' AND upload_expires_at IS NULL AND
            delete_requested_at IS NULL) OR
        (state = 'pending_delete' AND upload_expires_at IS NULL AND
            delete_requested_at IS NOT NULL)
    ),
    CONSTRAINT org_offer_letter_objects_lease_check CHECK (
        (lease_token IS NULL) = (leased_until IS NULL)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (object_id, country_shard_id),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (uploaded_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (uploaded_by)
);
CREATE UNIQUE INDEX org_offer_letter_objects_unclaimed_idx
    ON vetchium.org_offer_letter_objects (uploaded_by)
    WHERE state IN ('uploading', 'uploaded');
CREATE INDEX org_offer_letter_objects_expiry_idx
    ON vetchium.org_offer_letter_objects (upload_expires_at)
    WHERE state IN ('uploading', 'uploaded');
CREATE INDEX org_offer_letter_objects_deletion_idx
    ON vetchium.org_offer_letter_objects (next_attempt_at)
    WHERE state = 'pending_delete';

-- Offers of an application, numbered per application. At most one awaits an
-- answer (extended); every other status is final, with ended_at.
CREATE TYPE vetchium.org_application_offer_status AS ENUM (
    'extended', 'accepted', 'declined', 'expired', 'withdrawn'
);
CREATE TABLE vetchium.org_application_offers (
    org_application_offer_id uuid NOT NULL,
    org_application_id uuid NOT NULL,
    offer_number integer NOT NULL CHECK (offer_number >= 1),
    -- Deferred: deleting an Org cascades to its letters and, through its
    -- applications, to these offers within one statement.
    letter_object_id uuid NOT NULL UNIQUE,
    proposed_joining_date date,
    respond_by timestamptz NOT NULL,
    offer_status vetchium.org_application_offer_status NOT NULL
        DEFAULT 'extended',
    extended_by uuid,
    extended_at timestamptz NOT NULL DEFAULT now(),
    ended_at timestamptz,
    -- Set once the applicant was told the offer is about to expire.
    expiring_notified_at timestamptz,
    CONSTRAINT org_application_offers_number_key
        UNIQUE (org_application_id, offer_number),
    CONSTRAINT org_application_offers_ended_check CHECK (
        (offer_status = 'extended') = (ended_at IS NULL)
    ),
    CONSTRAINT org_application_offers_deadline_check CHECK (
        respond_by > extended_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_application_offer_id, country_shard_id),
    FOREIGN KEY (org_application_id, country_shard_id)
        REFERENCES vetchium.org_applications
            (org_application_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (letter_object_id, country_shard_id)
        REFERENCES vetchium.org_offer_letter_objects
            (object_id, country_shard_id)
        DEFERRABLE INITIALLY DEFERRED,
    FOREIGN KEY (extended_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (extended_by)
);
CREATE UNIQUE INDEX org_application_offers_extended_idx
    ON vetchium.org_application_offers (org_application_id)
    WHERE offer_status = 'extended';
CREATE INDEX org_application_offers_expiry_idx
    ON vetchium.org_application_offers (respond_by)
    WHERE offer_status = 'extended';

-- Interviews of a candidacy (HP-WRK-002 to HP-WRK-004), numbered per
-- application. Every writer holds the application's row lock, which
-- serializes numbering and the per-stage limit. Details, the applicant's
-- response, and feedback are deleted by retention with the application.
CREATE TYPE vetchium.org_interview_mode AS ENUM ('video', 'in_person');
CREATE TYPE vetchium.org_interview_state AS ENUM (
    'scheduled', 'completed', 'no_show', 'cancelled'
);
CREATE TYPE vetchium.org_interview_response AS ENUM (
    'pending', 'accepted', 'reschedule_requested'
);
CREATE TYPE vetchium.org_interview_recommendation AS ENUM (
    'strong_yes', 'yes', 'no', 'strong_no'
);
-- The id is a UUIDv7, so id order is scheduling order and serves the
-- interviewer's list.
CREATE TABLE vetchium.org_interviews (
    org_interview_id uuid NOT NULL,
    org_application_id uuid NOT NULL,
    interview_number integer NOT NULL CHECK (interview_number >= 1),
    org_opening_stage_id uuid NOT NULL,
    starts_at timestamptz NOT NULL,
    duration_minutes smallint NOT NULL
        CHECK (duration_minutes BETWEEN 15 AND 480),
    interview_mode vetchium.org_interview_mode NOT NULL,
    video_url text,
    location text,
    interview_state vetchium.org_interview_state NOT NULL DEFAULT 'scheduled',
    applicant_response vetchium.org_interview_response NOT NULL
        DEFAULT 'pending',
    reschedule_note text,
    scheduled_by uuid,
    -- The provider that scheduled and holds the interview; its interviewers
    -- and feedback are in the org_provider_interview_* tables.
    performer_engagement_id uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    -- When the interview was recorded, cancelled, or otherwise ended.
    ended_at timestamptz,
    CONSTRAINT org_interviews_number_key
        UNIQUE (org_application_id, interview_number),
    CONSTRAINT org_interviews_mode_check CHECK (
        (interview_mode = 'video' AND video_url IS NOT NULL
            AND location IS NULL) OR
        (interview_mode = 'in_person' AND location IS NOT NULL
            AND video_url IS NULL)
    ),
    CONSTRAINT org_interviews_video_url_check CHECK (
        video_url IS NULL OR (
            video_url ~ '^https://[!-~]+$' AND char_length(video_url) <= 2048
        )
    ),
    CONSTRAINT org_interviews_location_check CHECK (
        location IS NULL OR (
            location = btrim(location) AND char_length(location) BETWEEN 1 AND 500
        )
    ),
    CONSTRAINT org_interviews_reschedule_note_check CHECK (
        (applicant_response = 'reschedule_requested') =
            (reschedule_note IS NOT NULL)
        AND (reschedule_note IS NULL OR (
            reschedule_note = btrim(reschedule_note)
            AND char_length(reschedule_note) BETWEEN 1 AND 500
        ))
    ),
    CONSTRAINT org_interviews_ended_check CHECK (
        (interview_state = 'scheduled') = (ended_at IS NULL)
    ),
    CONSTRAINT org_interviews_timestamps_check CHECK (
        updated_at >= created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_interview_id, country_shard_id),
    FOREIGN KEY (org_application_id, country_shard_id)
        REFERENCES vetchium.org_applications
            (org_application_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (org_opening_stage_id, country_shard_id)
        REFERENCES vetchium.org_opening_stages
            (org_opening_stage_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (scheduled_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (scheduled_by),
    FOREIGN KEY (performer_engagement_id, country_shard_id)
        REFERENCES vetchium.org_engagements (engagement_id, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX org_interviews_stage_idx
    ON vetchium.org_interviews (org_opening_stage_id);

CREATE TABLE vetchium.org_interview_interviewers (
    org_interview_id uuid NOT NULL,
    org_user_id uuid NOT NULL,
    PRIMARY KEY (org_interview_id, org_user_id, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (org_interview_id, country_shard_id)
        REFERENCES vetchium.org_interviews (org_interview_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (org_user_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX org_interview_interviewers_user_idx
    ON vetchium.org_interview_interviewers (org_user_id, org_interview_id DESC);

-- Once per interviewer; only an interviewer of the interview can submit.
CREATE TABLE vetchium.org_interview_feedback (
    org_interview_id uuid NOT NULL,
    org_user_id uuid NOT NULL,
    recommendation vetchium.org_interview_recommendation NOT NULL,
    notes text NOT NULL,
    -- The stage's form as answered (HP-FRM-004).
    criteria_answers jsonb NOT NULL DEFAULT '[]',
    submitted_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_interview_id, org_user_id, country_shard_id),
    FOREIGN KEY (org_interview_id, org_user_id, country_shard_id)
        REFERENCES vetchium.org_interview_interviewers
        (org_interview_id, org_user_id, country_shard_id) ON DELETE CASCADE,
    CONSTRAINT org_interview_feedback_notes_check CHECK (
        notes = btrim(notes) AND char_length(notes) BETWEEN 1 AND 10000
    ),
    CONSTRAINT org_interview_feedback_criteria_answers_check CHECK (
        jsonb_typeof(criteria_answers) = 'array'
        AND jsonb_array_length(criteria_answers) <= 10
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0)
);

-- The interviewers and feedback of an interview a provider holds. A provider's
-- user is known to the client only by email address.
CREATE TABLE vetchium.org_provider_interview_interviewers (
    org_interview_id uuid NOT NULL,
    interviewer_email text NOT NULL
        CHECK (interviewer_email = lower(btrim(interviewer_email))
            AND char_length(interviewer_email) BETWEEN 3 AND 254),
    PRIMARY KEY (org_interview_id, interviewer_email, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (org_interview_id, country_shard_id)
        REFERENCES vetchium.org_interviews (org_interview_id, country_shard_id)
        ON DELETE CASCADE
);

CREATE TABLE vetchium.org_provider_interview_feedback (
    org_interview_id uuid NOT NULL,
    interviewer_email text NOT NULL,
    recommendation vetchium.org_interview_recommendation NOT NULL,
    notes text NOT NULL,
    -- The stage's form as answered (HP-FRM-004).
    criteria_answers jsonb NOT NULL DEFAULT '[]',
    submitted_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_interview_id, interviewer_email, country_shard_id),
    FOREIGN KEY (org_interview_id, interviewer_email, country_shard_id)
        REFERENCES vetchium.org_provider_interview_interviewers
        (org_interview_id, interviewer_email, country_shard_id)
        ON DELETE CASCADE,
    CONSTRAINT org_provider_interview_feedback_notes_check CHECK (
        notes = btrim(notes) AND char_length(notes) BETWEEN 1 AND 10000
    ),
    CONSTRAINT org_provider_interview_feedback_criteria_answers_check CHECK (
        jsonb_typeof(criteria_answers) = 'array'
        AND jsonb_array_length(criteria_answers) <= 10
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0)
);

-- Leaving the pipeline cancels the upcoming interviews of the applications
-- (HP-STA-002). Every statement that ends a candidacy calls it in the same
-- statement, so no exit can leave an interview scheduled.
CREATE FUNCTION vetchium.cancel_upcoming_interviews(application_ids uuid[])
RETURNS integer
LANGUAGE sql VOLATILE
AS $$
    WITH cancelled AS (
        UPDATE vetchium.org_interviews AS i
        SET interview_state = 'cancelled', ended_at = now(), updated_at = now()
        WHERE i.org_application_id = ANY(application_ids)
          AND i.interview_state = 'scheduled'
          AND i.starts_at > now()
        RETURNING i.org_interview_id
    )
    SELECT count(*)::integer FROM cancelled
$$;

-- Assessment results (HP-WRK-005): one per candidacy and assessment stage.
-- Recording completes the stage, so a second result finds the stage done.
CREATE TYPE vetchium.org_assessment_outcome AS ENUM (
    'pass', 'fail', 'inconclusive'
);
CREATE TABLE vetchium.org_application_assessments (
    org_application_id uuid NOT NULL,
    org_opening_stage_id uuid NOT NULL,
    outcome vetchium.org_assessment_outcome NOT NULL,
    score smallint CHECK (score BETWEEN 0 AND 100),
    notes text,
    report_url text,
    recorded_by uuid,
    -- A provider's result: the engagement and the provider user's email.
    performer_engagement_id uuid,
    recorded_by_email text,
    recorded_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_application_id, org_opening_stage_id, country_shard_id),
    CONSTRAINT org_application_assessments_notes_check CHECK (
        notes IS NULL OR (
            notes = btrim(notes) AND char_length(notes) BETWEEN 1 AND 2000
        )
    ),
    CONSTRAINT org_application_assessments_report_url_check CHECK (
        report_url IS NULL OR (
            report_url ~ '^https://[!-~]+$' AND char_length(report_url) <= 2048
        )
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (org_application_id, country_shard_id)
        REFERENCES vetchium.org_applications
            (org_application_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (org_opening_stage_id, country_shard_id)
        REFERENCES vetchium.org_opening_stages
            (org_opening_stage_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (recorded_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (recorded_by),
    FOREIGN KEY (performer_engagement_id, country_shard_id)
        REFERENCES vetchium.org_engagements (engagement_id, country_shard_id)
        ON DELETE CASCADE
);

-- Background checks (HP-WRK-006): a consent request per candidacy and
-- background_check stage, numbered per application. Nothing is recorded
-- until the applicant gives consent. A request is active while requested or
-- given; a declined or ended one lets the Org ask again. Ending happens when
-- the candidacy leaves the pipeline or the stage.
CREATE TYPE vetchium.org_consent_state AS ENUM (
    'requested', 'given', 'declined', 'ended'
);
CREATE TYPE vetchium.org_check_outcome AS ENUM (
    'clear', 'discrepancy', 'unable_to_verify'
);
CREATE TABLE vetchium.org_background_checks (
    org_background_check_id uuid NOT NULL,
    org_application_id uuid NOT NULL,
    check_number integer NOT NULL CHECK (check_number >= 1),
    org_opening_stage_id uuid NOT NULL,
    check_types text[] NOT NULL,
    consent_state vetchium.org_consent_state NOT NULL DEFAULT 'requested',
    requested_by uuid,
    -- The provider that performs the checks, and the text copied from its
    -- Listing when the candidacy was routed, which the applicant consents to
    -- and which stays with the result as evidence (MKT-DAT-009).
    performer_engagement_id uuid,
    consent_disclosure text,
    requested_at timestamptz NOT NULL DEFAULT now(),
    responded_at timestamptz,
    CONSTRAINT org_background_checks_performer_check CHECK (
        (performer_engagement_id IS NULL) = (consent_disclosure IS NULL)
    ),
    CONSTRAINT org_background_checks_number_key
        UNIQUE (org_application_id, check_number),
    CONSTRAINT org_background_checks_types_check CHECK (
        cardinality(check_types) BETWEEN 1 AND 20
    ),
    CONSTRAINT org_background_checks_responded_check CHECK (
        (consent_state IN ('given', 'declined')) = (responded_at IS NOT NULL)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_background_check_id, country_shard_id),
    FOREIGN KEY (org_application_id, country_shard_id)
        REFERENCES vetchium.org_applications
            (org_application_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (org_opening_stage_id, country_shard_id)
        REFERENCES vetchium.org_opening_stages
            (org_opening_stage_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (requested_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (requested_by),
    FOREIGN KEY (performer_engagement_id, country_shard_id)
        REFERENCES vetchium.org_engagements (engagement_id, country_shard_id)
        ON DELETE CASCADE
);
CREATE UNIQUE INDEX org_background_checks_active_idx
    ON vetchium.org_background_checks (org_application_id, org_opening_stage_id)
    WHERE consent_state IN ('requested', 'given');

CREATE TABLE vetchium.org_background_check_results (
    org_background_check_id uuid NOT NULL,
    check_type text NOT NULL,
    outcome vetchium.org_check_outcome NOT NULL,
    notes text,
    report_url text,
    recorded_by uuid,
    -- A provider user's email, when the check's performer is a provider.
    recorded_by_email text,
    recorded_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_background_check_id, check_type, country_shard_id),
    CONSTRAINT org_background_check_results_notes_check CHECK (
        notes IS NULL OR (
            notes = btrim(notes) AND char_length(notes) BETWEEN 1 AND 2000
        )
    ),
    CONSTRAINT org_background_check_results_report_url_check CHECK (
        report_url IS NULL OR (
            report_url ~ '^https://[!-~]+$' AND char_length(report_url) <= 2048
        )
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (org_background_check_id, country_shard_id)
        REFERENCES vetchium.org_background_checks
            (org_background_check_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (recorded_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (recorded_by)
);

-- Leaving the pipeline ends the consent requests still awaiting an answer,
-- as it cancels the upcoming interviews (HP-STA-002). Every statement that
-- ends a candidacy or moves it off a stage calls it in the same statement.
CREATE FUNCTION vetchium.end_pending_consents(application_ids uuid[])
RETURNS integer
LANGUAGE sql VOLATILE
AS $$
    WITH ended AS (
        UPDATE vetchium.org_background_checks AS b
        SET consent_state = 'ended'
        WHERE b.org_application_id = ANY(application_ids)
          AND b.consent_state = 'requested'
        RETURNING b.org_background_check_id
    )
    SELECT count(*)::integer FROM ended
$$;

-- Leaving the pipeline or the stage ends every provider's access to the
-- candidacy (HP-STA-002, MKT-ACC-004): a candidacy is reachable by a provider
-- only through its route. Called beside end_pending_consents.
CREATE FUNCTION vetchium.end_provider_access(application_ids uuid[])
RETURNS integer
LANGUAGE sql VOLATILE
AS $$
    WITH ended AS (
        DELETE FROM vetchium.org_application_routes AS r
        WHERE r.org_application_id = ANY(application_ids)
        RETURNING r.org_application_id
    )
    SELECT count(*)::integer FROM ended
$$;

-- What a provider's work item is waiting for, from the stage the candidacy is
-- at and the provider's own interviews and consent request there.
CREATE FUNCTION vetchium.provider_work_status(
    application_id uuid, stage_id uuid, engagement_id uuid
) RETURNS text
LANGUAGE sql STABLE
AS $$
    SELECT CASE
        WHEN EXISTS (
            SELECT 1 FROM vetchium.org_application_stages AS r
            WHERE r.org_application_id = application_id
              AND r.org_opening_stage_id = stage_id
              AND r.stage_status = 'completed'
        ) THEN 'completed'
        WHEN s.stage_kind = 'background_check' THEN CASE
            WHEN EXISTS (
                SELECT 1 FROM vetchium.org_background_checks AS b
                WHERE b.org_application_id = application_id
                  AND b.org_opening_stage_id = stage_id
                  AND b.performer_engagement_id = engagement_id
                  AND b.consent_state = 'requested'
            ) THEN 'awaiting_consent'
            WHEN EXISTS (
                SELECT 1 FROM vetchium.org_background_checks AS b
                WHERE b.org_application_id = application_id
                  AND b.org_opening_stage_id = stage_id
                  AND b.performer_engagement_id = engagement_id
                  AND b.consent_state = 'given'
            ) THEN 'in_progress'
            ELSE 'pending' END
        WHEN s.stage_kind = 'interview' THEN CASE
            WHEN EXISTS (
                SELECT 1 FROM vetchium.org_interviews AS i
                WHERE i.org_application_id = application_id
                  AND i.org_opening_stage_id = stage_id
                  AND i.performer_engagement_id = engagement_id
                  AND i.interview_state = 'scheduled'
            ) THEN 'scheduled'
            WHEN EXISTS (
                SELECT 1 FROM vetchium.org_interviews AS i
                WHERE i.org_application_id = application_id
                  AND i.org_opening_stage_id = stage_id
                  AND i.performer_engagement_id = engagement_id
                  AND i.interview_state <> 'cancelled'
            ) THEN 'in_progress'
            ELSE 'pending' END
        ELSE 'pending' END
    FROM vetchium.org_opening_stages AS s
    WHERE s.org_opening_stage_id = stage_id
$$;

-- The status the applicant sees (HP-HUB-001), for a read that filters or
-- orders by it in SQL. hubapplications.Status derives the same in Go; a test
-- keeps the two in agreement. An unknown state has none.
CREATE FUNCTION vetchium.hub_application_status(
    state vetchium.org_application_state,
    stage_kind vetchium.pipeline_stage_kind
) RETURNS text
LANGUAGE sql IMMUTABLE
AS $$
    SELECT CASE
        WHEN state = 'submitted' THEN 'applied'
        WHEN state = 'in_pipeline' AND stage_kind = 'interview'
            THEN 'interviewing'
        WHEN state = 'in_pipeline' THEN 'in_review'
        WHEN state IN ('offered', 'offer_accepted', 'joined', 'withdrawn')
            THEN state::text
        WHEN state = 'not_progressing' THEN 'not_selected'
        WHEN state IN ('offer_declined', 'did_not_join') THEN 'declined'
    END
$$;

-- Whether a Hub status belongs to the closed view of the applicant's list.
-- applications.ClosedStatuses holds the same set; a test keeps the two in
-- agreement.
CREATE FUNCTION vetchium.hub_application_closed(status text) RETURNS boolean
LANGUAGE sql IMMUTABLE
AS $$
    SELECT status IN ('joined', 'not_selected', 'declined', 'withdrawn')
$$;

-- Who may read all of an Opening's applications: the hiring manager, the
-- recruiter, a hiring-team member, or a holder of org:manage_candidacies.
-- org:view_openings grants none of it.
CREATE FUNCTION vetchium.org_user_reads_all_applications(
    opening_id uuid, user_id uuid
) RETURNS boolean
LANGUAGE sql STABLE
AS $$
    SELECT EXISTS (
        SELECT 1 FROM vetchium.org_effective_permissions AS ep
        WHERE ep.org_user_id = user_id
          AND ep.permission = 'org:manage_candidacies'
    ) OR EXISTS (
        SELECT 1 FROM vetchium.org_openings AS o
        WHERE o.org_opening_id = opening_id
          AND (o.hiring_manager_id = user_id OR o.recruiter_id = user_id)
    ) OR EXISTS (
        SELECT 1 FROM vetchium.org_opening_team_members AS tm
        WHERE tm.org_opening_id = opening_id AND tm.org_user_id = user_id
    )
$$;

-- Who may read an Opening's applications: those who read all of them, and an
-- interviewer of one, who reads only the candidacies of their interviews
-- (HP-AUTH-003): with application_id, that application; without it, the
-- Opening as a whole, which an interviewer of any of its applications may
-- open. Every Orgs application read applies this predicate in SQL so a
-- revoked grant takes effect on a stale session.
CREATE FUNCTION vetchium.org_user_reads_applications(
    opening_id uuid, user_id uuid, application_id uuid DEFAULT NULL
) RETURNS boolean
LANGUAGE sql STABLE
AS $$
    SELECT vetchium.org_user_reads_all_applications(opening_id, user_id)
    OR EXISTS (
        SELECT 1
        FROM vetchium.org_interview_interviewers AS iv
        JOIN vetchium.org_interviews AS i
            ON i.org_interview_id = iv.org_interview_id
        JOIN vetchium.org_applications AS a
            ON a.org_application_id = i.org_application_id
        WHERE iv.org_user_id = user_id
          AND a.org_opening_id = opening_id
          AND (application_id IS NULL OR a.org_application_id = application_id)
    )
$$;

-- Who may act on an Opening's applications: its hiring manager, its
-- recruiter, or a holder of org:manage_candidacies. Hiring-team members only
-- read (HP-AUTH-002). Acting implies reading.
CREATE FUNCTION vetchium.org_user_acts_on_applications(
    opening_id uuid, user_id uuid
) RETURNS boolean
LANGUAGE sql STABLE
AS $$
    SELECT EXISTS (
        SELECT 1 FROM vetchium.org_effective_permissions AS ep
        WHERE ep.org_user_id = user_id
          AND ep.permission = 'org:manage_candidacies'
    ) OR EXISTS (
        SELECT 1 FROM vetchium.org_openings AS o
        WHERE o.org_opening_id = opening_id
          AND (o.hiring_manager_id = user_id OR o.recruiter_id = user_id)
    )
$$;

-- The Hub user's non-authoritative projection of their applications, written
-- only by hub-application-changed events from the Org's tenant (HP-GEN-004);
-- the inbox watermark keeps an older event from overwriting a newer row. It
-- holds no stage name, feedback, or Org user data. The Org may live in
-- another tenant, so org_did has no foreign key.
CREATE TABLE vetchium.hub_application_projections (
    projection_id uuid NOT NULL,
    hub_user_did uuid NOT NULL,
    org_did uuid NOT NULL,
    org_domain vetchium.org_domain NOT NULL,
    org_display_name text NOT NULL CHECK (length(btrim(org_display_name)) > 0),
    opening_number integer NOT NULL CHECK (opening_number >= 1),
    opening_title text NOT NULL CHECK (length(btrim(opening_title)) > 0),
    -- Vetchium deleted the Opening; the portal shows its own title
    -- (MOD-OPN-007).
    opening_deleted boolean NOT NULL DEFAULT false,
    application_number integer NOT NULL CHECK (application_number >= 1),
    hub_status text NOT NULL CHECK (hub_status IN (
        'applied', 'in_review', 'interviewing', 'offered', 'offer_accepted',
        'joined', 'not_selected', 'declined', 'withdrawn'
    )),
    closed boolean NOT NULL GENERATED ALWAYS AS (
        vetchium.hub_application_closed(hub_status)
    ) STORED,
    pending_actions text[] NOT NULL CHECK (
        pending_actions <@ ARRAY['interview_response',
            'background_check_consent', 'offer_response']::text[]
    ),
    applied_at timestamptz NOT NULL,
    last_activity_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT hub_application_projections_application_key
        UNIQUE (hub_user_did, org_did, opening_number, application_number),
    CONSTRAINT hub_application_projections_activity_check CHECK (
        last_activity_at >= applied_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (projection_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX hub_application_projections_list_idx
    ON vetchium.hub_application_projections
    (hub_user_did, closed, last_activity_at DESC, projection_id DESC);

-- What a projection event tells the applicant (HP-GEN-006): one row per
-- notification, written beside the projection and turned into an outbox
-- email by the workers, which hold the outbox key. It names no interview,
-- offer, or result content.
CREATE TABLE vetchium.hub_application_notices (
    notice_id uuid NOT NULL DEFAULT gen_random_uuid(),
    hub_user_did uuid NOT NULL,
    notice text NOT NULL CHECK (notice IN (
        'status_changed', 'interview_scheduled', 'interview_changed',
        'interview_cancelled', 'consent_requested', 'offer_extended',
        'offer_withdrawn', 'offer_expiring', 'offer_expired'
    )),
    org_display_name text NOT NULL CHECK (length(btrim(org_display_name)) > 0),
    opening_title text NOT NULL CHECK (length(btrim(opening_title)) > 0),
    -- Vetchium deleted the Opening: the email shows a translated title
    -- (MOD-OPN-007).
    opening_deleted boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (notice_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX hub_application_notices_queue_idx
    ON vetchium.hub_application_notices (created_at, notice_id);

-- AI assistance (agent-guides/ai.md). Model identifiers, prices, and packs
-- belong to the tenant configuration, so none of these tables references a
-- model catalog.
CREATE TABLE vetchium.org_ai_settings (
    org_did uuid NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    accepted_terms_version text
        CHECK (accepted_terms_version ~ '^[a-z0-9][a-z0-9-]{0,63}$'),
    accepted_terms_by uuid,
    accepted_terms_at timestamptz,
    updated_by uuid NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_ai_settings_enabled_needs_terms CHECK (
        NOT enabled OR accepted_terms_version IS NOT NULL
    ),
    CONSTRAINT org_ai_settings_terms_consistent CHECK (
        (accepted_terms_version IS NULL) = (accepted_terms_at IS NULL)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (org_did, country_shard_id),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (accepted_terms_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (accepted_terms_by),
    FOREIGN KEY (updated_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE
);

CREATE TABLE vetchium.org_ai_operation_policies (
    org_did uuid NOT NULL,
    operation text NOT NULL
        CHECK (operation ~ '^org-[a-z0-9]+(-[a-z0-9]+)*$'),
    allowed_models text[] NOT NULL,
    default_model text,
    PRIMARY KEY (org_did, operation, country_shard_id),
    -- No allowed model turns the operation off for the Org.
    CONSTRAINT org_ai_operation_policies_models_check CHECK (
        (cardinality(allowed_models) = 0 AND default_model IS NULL)
        OR (
            cardinality(allowed_models) BETWEEN 1 AND 20
            AND array_position(allowed_models, NULL) IS NULL
            AND vetchium.array_is_distinct(allowed_models)
            AND default_model = ANY(allowed_models)
        )
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE
);

CREATE TYPE vetchium.org_ai_credit_lot_kind AS ENUM ('grant', 'purchase');

-- A grant lapses at the end of its UTC month and is usable only while the plan
-- allows AI; a purchase expires twelve months after it and stays usable on any
-- plan. Spending takes the grant first, then purchases by earliest expiry.
CREATE TABLE vetchium.org_ai_credit_lots (
    lot_id uuid NOT NULL,
    org_did uuid NOT NULL,
    kind vetchium.org_ai_credit_lot_kind NOT NULL,
    grant_month date,
    pack_id text CHECK (pack_id ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    purchased_by uuid,
    credits_granted bigint NOT NULL CHECK (credits_granted > 0),
    credits_remaining bigint NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    CONSTRAINT org_ai_credit_lots_remaining_check CHECK (
        credits_remaining BETWEEN 0 AND credits_granted
    ),
    CONSTRAINT org_ai_credit_lots_kind_check CHECK (
        CASE kind
            WHEN 'grant' THEN grant_month IS NOT NULL
                AND grant_month = date_trunc('month', grant_month)::date
                AND pack_id IS NULL AND purchased_by IS NULL
            ELSE grant_month IS NULL AND pack_id IS NOT NULL
        END
    ),
    CONSTRAINT org_ai_credit_lots_expiry_check CHECK (expires_at > created_at),
    CONSTRAINT org_ai_credit_lots_one_grant_per_month UNIQUE (
        org_did, grant_month
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (lot_id, country_shard_id),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (purchased_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (purchased_by)
);
-- Serves the history's keyset order and the balance's per-Org scan.
CREATE INDEX org_ai_credit_lots_list_idx
    ON vetchium.org_ai_credit_lots (org_did, created_at DESC, lot_id DESC);

CREATE TYPE vetchium.org_ai_usage_state AS ENUM (
    'reserved', 'settled', 'released', 'abandoned'
);
CREATE TYPE vetchium.org_ai_failure_reason AS ENUM (
    'model_failed', 'unusable_output', 'abandoned'
);

-- One row per model call. The reservation holds credits_reserved against the
-- balance while the call runs; settling charges at most that much.
CREATE TABLE vetchium.org_ai_usage (
    usage_id uuid NOT NULL,
    org_did uuid NOT NULL,
    org_user_id uuid NOT NULL,
    operation text NOT NULL
        CHECK (operation ~ '^org-[a-z0-9]+(-[a-z0-9]+)*$'),
    model_oid text NOT NULL CHECK (model_oid ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    host_model text NOT NULL CHECK (length(host_model) BETWEEN 1 AND 200),
    input_credits_per_million bigint NOT NULL
        CHECK (input_credits_per_million >= 0),
    output_credits_per_million bigint NOT NULL
        CHECK (output_credits_per_million >= 0),
    usage_state vetchium.org_ai_usage_state NOT NULL DEFAULT 'reserved',
    failure_reason vetchium.org_ai_failure_reason,
    credits_reserved bigint NOT NULL CHECK (credits_reserved > 0),
    credits_charged bigint NOT NULL DEFAULT 0,
    input_tokens integer CHECK (input_tokens >= 0),
    output_tokens integer CHECK (output_tokens >= 0),
    idempotency_key text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    CONSTRAINT org_ai_usage_finished_check CHECK (
        (usage_state = 'reserved') = (finished_at IS NULL)
    ),
    CONSTRAINT org_ai_usage_charge_check CHECK (
        credits_charged BETWEEN 0 AND credits_reserved
        AND (usage_state = 'settled' OR credits_charged = 0)
    ),
    CONSTRAINT org_ai_usage_failure_check CHECK (
        (failure_reason IS NOT NULL)
        = (usage_state IN ('released', 'abandoned'))
    ),
    CONSTRAINT org_ai_usage_tokens_check CHECK (
        usage_state <> 'settled'
        OR (input_tokens IS NOT NULL AND output_tokens IS NOT NULL)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (usage_id, country_shard_id),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (org_user_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE CASCADE
);
-- A retry with the same key waits for, rather than doubles, a call in flight.
CREATE UNIQUE INDEX org_ai_usage_one_reserved_per_key_idx
    ON vetchium.org_ai_usage (org_user_id, idempotency_key)
    WHERE usage_state = 'reserved';
-- An Org may hold millions of calls; the usage list reads one keyset page.
CREATE INDEX org_ai_usage_list_idx
    ON vetchium.org_ai_usage (org_did, created_at DESC, usage_id DESC);
-- Calls in flight are few, so the balance's held sum and the reaper's scan
-- both read this small index rather than an Org's whole history.
CREATE INDEX org_ai_usage_reserved_idx
    ON vetchium.org_ai_usage (org_did, created_at, usage_id)
    WHERE usage_state = 'reserved';

-- The prompt sent and the answer received, deleted by a worker at expires_at.
CREATE TABLE vetchium.org_ai_usage_texts (
    usage_id uuid NOT NULL,
    request_messages jsonb NOT NULL
        CHECK (jsonb_typeof(request_messages) = 'array'),
    response_text text,
    expires_at timestamptz NOT NULL,
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (usage_id, country_shard_id),
    FOREIGN KEY (usage_id, country_shard_id)
        REFERENCES vetchium.org_ai_usage (usage_id, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX org_ai_usage_texts_expiry_idx
    ON vetchium.org_ai_usage_texts (expires_at, usage_id);

-- Agency Contacts and notes (agent-guides/marketplace.md, Agency contacts).
-- The agency's tenant is authoritative. The Hub user is a DID and the name and
-- handle last read, never a reference, because the account may live in
-- another tenant. A Contact is the pair (agency, Hub user); portals name it by
-- the person's permanent handle.
CREATE TABLE vetchium.org_contacts (
    org_did uuid NOT NULL,
    hub_user_did uuid NOT NULL,
    display_name text NOT NULL,
    handle text NOT NULL,
    -- The Hub user's "Agencies may send me chat requests" is off
    -- (MKT-REQ-008, MKT-DAT-006).
    requests_off boolean NOT NULL DEFAULT false,
    -- Versions the agency pointer the Hub user's tenant keeps; the event that
    -- deletes it carries the next version. It starts at the creation instant
    -- in microseconds: the Hub tenant's watermark is per pair, so a Contact
    -- created again for the pair must outrank every earlier version.
    pointer_version bigint NOT NULL
        DEFAULT (floor(extract(epoch FROM clock_timestamp()) * 1000000))::bigint
        CHECK (pointer_version >= 1),
    -- The last number given to a note and a chat request of the pair, so a
    -- number is never reused while the Contact exists.
    last_note_number integer NOT NULL DEFAULT 0 CHECK (last_note_number >= 0),
    last_request_number integer NOT NULL DEFAULT 0
        CHECK (last_request_number >= 0),
    -- The agency's messages since the Contact was created, which every pointer
    -- event carries.
    agency_message_count integer NOT NULL DEFAULT 0
        CHECK (agency_message_count >= 0),
    -- A `sender` decline stops that direction's requests until the instant
    -- (MKT-REQ-007): the agency's after the Hub user declined, the Hub
    -- user's after the agency did.
    agency_requests_blocked_until timestamptz,
    hub_requests_blocked_until timestamptz,
    -- NULL when a Hub user's chat request created the Contact (MKT-CON-005).
    created_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    -- The last note write or message, from which retention counts.
    last_activity_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_did, hub_user_did, country_shard_id),
    CONSTRAINT org_contacts_names_check CHECK (
        display_name = btrim(display_name)
        AND char_length(display_name) BETWEEN 1 AND 200
        AND handle ~ '^[a-z0-9]{8}-[0-9a-hjkmnp-tv-z]{11}$'
    ),
    CONSTRAINT org_contacts_activity_check CHECK (
        last_activity_at >= created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (created_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
);
-- Handles are permanent and globally unique, so one names a Contact.
CREATE UNIQUE INDEX org_contacts_handle_key
    ON vetchium.org_contacts (org_did, handle);
CREATE INDEX org_contacts_list_idx
    ON vetchium.org_contacts (org_did, last_activity_at DESC, handle DESC);
CREATE INDEX org_contacts_retention_idx
    ON vetchium.org_contacts (last_activity_at, org_did, hub_user_did);
-- A deleted Hub account removes the notes of every agency at once.
CREATE INDEX org_contacts_person_idx
    ON vetchium.org_contacts (hub_user_did);
CREATE INDEX org_contacts_agency_block_lift_idx
    ON vetchium.org_contacts (agency_requests_blocked_until)
    WHERE agency_requests_blocked_until IS NOT NULL;
CREATE INDEX org_contacts_hub_block_lift_idx
    ON vetchium.org_contacts (hub_requests_blocked_until)
    WHERE hub_requests_blocked_until IS NOT NULL;

-- Notes are never deleted by a user (MKT-NOTE-002); they go only with the
-- Contact's retention or the account's deletion.
CREATE TABLE vetchium.org_contact_notes (
    org_did uuid NOT NULL,
    hub_user_did uuid NOT NULL,
    note_number integer NOT NULL CHECK (note_number >= 1),
    -- A disabled user's notes stay under their email address.
    author_id uuid NOT NULL,
    note_text text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    edited_at timestamptz,
    PRIMARY KEY (org_did, hub_user_did, note_number, country_shard_id),
    FOREIGN KEY (org_did, hub_user_did, country_shard_id)
        REFERENCES vetchium.org_contacts
            (org_did, hub_user_did, country_shard_id)
        ON DELETE CASCADE,
    CONSTRAINT org_contact_notes_text_check CHECK (
        note_text = btrim(note_text)
        AND char_length(note_text) BETWEEN 1 AND 5000
    ),
    CONSTRAINT org_contact_notes_edited_check CHECK (
        edited_at IS NULL OR edited_at >= created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (author_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
);
CREATE INDEX org_contact_notes_list_idx
    ON vetchium.org_contact_notes (
        org_did, hub_user_did, created_at DESC, note_number DESC
    );

-- New Contacts per agency per UTC day (MKT-CON-005). A count of live rows
-- would let an agency delete and recreate Contacts past the limit.
CREATE TABLE vetchium.org_contact_creations (
    org_did uuid NOT NULL,
    created_on date NOT NULL,
    created integer NOT NULL CHECK (created >= 1),
    PRIMARY KEY (org_did, created_on, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE
);

-- Conversations between an agency and a Hub user (MKT-CNV-001), one per
-- pair. Rows have no cascading reference to orgs (MKT-CNV-012) and hold the
-- Hub user by DID only, so deleting either party leaves them in place.
CREATE TABLE vetchium.org_conversations (
    org_did uuid NOT NULL,
    hub_user_did uuid NOT NULL,
    recorded_hub_user_name text NOT NULL,
    recorded_hub_user_handle text NOT NULL,
    recorded_agency_name text NOT NULL,
    recorded_agency_domain text NOT NULL,
    -- Hub user messages the agency has not read; any agency user's read
    -- clears it (MKT-DAT-010).
    agency_unread_count integer NOT NULL DEFAULT 0
        CHECK (agency_unread_count >= 0),
    read_only_reason text CHECK (
        read_only_reason IS NULL OR read_only_reason IN (
            'hub_user_deleted', 'agency_deleted'
        )
    ),
    party_deleted_at timestamptz,
    -- Each side's latest activity (MKT-REQ-004); the other side may write
    -- until it plus window_seconds, and not at all while it or the window is
    -- NULL.
    hub_activity_at timestamptz,
    agency_activity_at timestamptz,
    -- The Hub tenant's window from its latest command on the conversation.
    window_seconds bigint CHECK (window_seconds IS NULL OR window_seconds > 0),
    -- The last number given to a message; a conversation outlives a deleted
    -- agency's Contact (MKT-CNV-012), so the numbering lives here.
    last_message_number integer NOT NULL DEFAULT 0
        CHECK (last_message_number >= 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    last_activity_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_did, hub_user_did, country_shard_id),
    CONSTRAINT org_conversations_activity_check CHECK (
        last_activity_at >= created_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0)
);
CREATE INDEX org_conversations_retention_idx
    ON vetchium.org_conversations (last_activity_at, org_did, hub_user_did);
CREATE INDEX org_conversations_party_deleted_retention_idx
    ON vetchium.org_conversations (party_deleted_at, org_did, hub_user_did)
    WHERE party_deleted_at IS NOT NULL;

-- Messages within a conversation (MKT-CNV-005). A sender's deletion keeps
-- the row as a stub without its text (MKT-CNV-007).
CREATE TABLE vetchium.org_conversation_messages (
    org_did uuid NOT NULL,
    hub_user_did uuid NOT NULL,
    message_number integer NOT NULL CHECK (message_number >= 1),
    sender_type text NOT NULL CHECK (sender_type IN ('agency', 'hub_user')),
    sender_user_id uuid,
    sender_display_name text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('text', 'suggestion', 'request')),
    message_text text,
    consumer_domain text,
    opening_number integer CHECK (opening_number IS NULL OR opening_number >= 1),
    sent_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    PRIMARY KEY (org_did, hub_user_did, message_number, country_shard_id),
    FOREIGN KEY (org_did, hub_user_did, country_shard_id)
        REFERENCES vetchium.org_conversations
            (org_did, hub_user_did, country_shard_id)
        ON DELETE CASCADE,
    CONSTRAINT org_conversation_messages_content_check CHECK (
        (kind = 'text' AND deleted_at IS NULL AND message_text IS NOT NULL
            AND message_text = btrim(message_text)
            AND char_length(message_text) BETWEEN 1 AND 5000
            AND consumer_domain IS NULL AND opening_number IS NULL)
        OR
        (kind = 'text' AND deleted_at IS NOT NULL AND message_text IS NULL
            AND consumer_domain IS NULL AND opening_number IS NULL)
        OR
        (kind = 'suggestion' AND deleted_at IS NULL AND message_text IS NULL
            AND consumer_domain IS NOT NULL AND opening_number IS NOT NULL
            AND sender_type = 'agency')
        OR
        -- An accepted chat request; message_text is its note (MKT-REQ-005).
        (kind = 'request' AND deleted_at IS NULL
            AND (message_text IS NULL OR (message_text = btrim(message_text)
                AND char_length(message_text) BETWEEN 1 AND 1000))
            AND consumer_domain IS NOT NULL AND opening_number IS NOT NULL)
    ),
    CONSTRAINT org_conversation_messages_deleted_check CHECK (
        deleted_at IS NULL OR deleted_at >= sent_at
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (sender_user_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (sender_user_id)
);
CREATE INDEX org_conversation_messages_list_idx
    ON vetchium.org_conversation_messages (
        org_did, hub_user_did, sent_at DESC, message_number DESC
    );
CREATE INDEX org_conversation_messages_retention_idx
    ON vetchium.org_conversation_messages (sent_at);

-- Chat requests (agent-guides/marketplace.md, Chat requests), numbered per
-- pair.
CREATE TABLE vetchium.org_chat_requests (
    org_did uuid NOT NULL,
    hub_user_did uuid NOT NULL,
    request_number integer NOT NULL CHECK (request_number >= 1),
    direction text NOT NULL CHECK (direction IN ('to_hub_user', 'to_agency')),
    state text NOT NULL CHECK (
        state IN ('pending', 'accepted', 'declined', 'expired')
    ),
    consumer_domain text NOT NULL,
    opening_number integer NOT NULL CHECK (opening_number >= 1),
    -- Lives only while pending; an accepted one moves into the request
    -- message (MKT-REQ-012).
    note text CHECK (
        note IS NULL OR (note = btrim(note)
            AND char_length(note) BETWEEN 1 AND 1000)
    ),
    -- The sending agency user; NULL for a Hub user's request.
    sender_user_id uuid,
    sender_display_name text NOT NULL,
    -- The Hub tenant's window, known once a Hub command carried it.
    window_seconds bigint CHECK (window_seconds IS NULL OR window_seconds > 0),
    sent_at timestamptz NOT NULL DEFAULT now(),
    answered_at timestamptz,
    -- The answering agency user; NULL when the Hub user answered.
    answered_by uuid,
    decline_scope text CHECK (
        decline_scope IS NULL OR decline_scope IN ('opening', 'sender')
    ),
    PRIMARY KEY (org_did, hub_user_did, request_number, country_shard_id),
    FOREIGN KEY (org_did, hub_user_did, country_shard_id)
        REFERENCES vetchium.org_contacts
            (org_did, hub_user_did, country_shard_id)
        ON DELETE CASCADE,
    CONSTRAINT org_chat_requests_note_pending_check CHECK (
        note IS NULL OR state = 'pending'
    ),
    CONSTRAINT org_chat_requests_answer_check CHECK (
        (state = 'pending') = (answered_at IS NULL)
        AND (answered_at IS NULL OR answered_at >= sent_at)
        AND (answered_by IS NULL OR state IN ('accepted', 'declined'))
        AND ((state = 'declined') = (decline_scope IS NOT NULL))
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (sender_user_id, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (sender_user_id),
    FOREIGN KEY (answered_by, country_shard_id)
        REFERENCES vetchium.org_users (org_user_id, country_shard_id)
        ON DELETE SET NULL (answered_by)
);
-- One pending request per pair, in either direction (MKT-REQ-003).
CREATE UNIQUE INDEX org_chat_requests_pending_key
    ON vetchium.org_chat_requests (org_did, hub_user_did)
    WHERE state = 'pending';
-- Lists pending requests oldest first, then answered ones newest first. The
-- lists break ties by the Contact's handle, which this table does not hold.
CREATE INDEX org_chat_requests_pending_list_idx
    ON vetchium.org_chat_requests (org_did, direction, sent_at)
    WHERE state = 'pending';
CREATE INDEX org_chat_requests_answered_list_idx
    ON vetchium.org_chat_requests (org_did, direction, answered_at DESC)
    WHERE state <> 'pending';
CREATE INDEX org_chat_requests_expiry_idx
    ON vetchium.org_chat_requests (sent_at)
    WHERE state = 'pending';

-- `opening` declines (MKT-REQ-007): the sender's direction may never request
-- with that Opening again while the Contact exists.
CREATE TABLE vetchium.org_chat_request_opening_blocks (
    org_did uuid NOT NULL,
    hub_user_did uuid NOT NULL,
    blocked_direction text NOT NULL CHECK (
        blocked_direction IN ('to_hub_user', 'to_agency')
    ),
    consumer_domain text NOT NULL,
    opening_number integer NOT NULL CHECK (opening_number >= 1),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (
        org_did, hub_user_did, blocked_direction, consumer_domain,
        opening_number, country_shard_id),
    FOREIGN KEY (org_did, hub_user_did, country_shard_id)
        REFERENCES vetchium.org_contacts
            (org_did, hub_user_did, country_shard_id)
        ON DELETE CASCADE,
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0)
);

-- Chat requests sent per agency per UTC day (MKT-REQ-006). A count of live
-- rows would let expired or answered requests free the limit.
CREATE TABLE vetchium.org_chat_request_creations (
    org_did uuid NOT NULL,
    created_on date NOT NULL,
    created integer NOT NULL CHECK (created >= 1),
    PRIMARY KEY (org_did, created_on, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX org_chat_request_creations_prune_idx
    ON vetchium.org_chat_request_creations (created_on, org_did);

-- The Hub user's tenant keeps one pointer per agency Contact (MKT-DAT-003).
-- It holds conversation metadata when one exists, but never message or note
-- text. Portals name it by the agency's primary domain.
CREATE TABLE vetchium.hub_agency_pointers (
    hub_user_did uuid NOT NULL,
    agency_org_did uuid NOT NULL,
    agency_display_name text NOT NULL DEFAULT '',
    agency_domain text NOT NULL DEFAULT '',
    has_conversation boolean NOT NULL DEFAULT false,
    -- Set while the pointer holds a chat request (MKT-DAT-003).
    has_request boolean NOT NULL DEFAULT false,
    -- The pending or last answered request, without its note.
    request jsonb CHECK (request IS NULL OR jsonb_typeof(request) = 'object'),
    agency_may_write_until timestamptz,
    hub_may_write_until timestamptz,
    last_activity_at timestamptz NOT NULL DEFAULT now(),
    unread_count integer NOT NULL DEFAULT 0 CHECK (unread_count >= 0),
    -- The agency's message count in the newest pointer event.
    agency_message_count integer NOT NULL DEFAULT 0
        CHECK (agency_message_count >= 0),
    read_only_reason text CHECK (
        read_only_reason IS NULL OR read_only_reason IN (
            'hub_user_deleted', 'agency_deleted'
        )
    ),
    suggestions jsonb NOT NULL DEFAULT '[]'::jsonb,
    pointer_version bigint NOT NULL DEFAULT 1 CHECK (pointer_version >= 1),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (hub_user_did, agency_org_did, country_shard_id),
    CONSTRAINT hub_agency_pointers_has_request_check CHECK (
        has_request = (request IS NOT NULL)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX hub_agency_pointers_domain_idx
    ON vetchium.hub_agency_pointers (hub_user_did, agency_domain);
CREATE INDEX hub_agency_pointers_list_idx
    ON vetchium.hub_agency_pointers (
        hub_user_did, last_activity_at DESC, agency_domain DESC
    )
    WHERE has_conversation OR has_request;

-- Notifications sent to the Hub user when an agency sends a new message, a
-- chat request, or accepts theirs (MKT-CNV-008, MKT-REQ-010). One row per
-- notification, written beside the pointer and turned into an outbox email by
-- the workers. It names the agency and never message or note content.
CREATE TABLE vetchium.hub_message_notices (
    notice_id uuid NOT NULL DEFAULT gen_random_uuid(),
    hub_user_did uuid NOT NULL,
    kind text NOT NULL DEFAULT 'message' CHECK (
        kind IN ('message', 'request', 'request_accepted')
    ),
    agency_display_name text NOT NULL CHECK (length(btrim(agency_display_name)) > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (notice_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX hub_message_notices_queue_idx
    ON vetchium.hub_message_notices (created_at, notice_id);

-- Chat requests sent per Hub user per UTC day (MKT-REQ-006), counted before
-- the command leaves, so a refused request still counts.
CREATE TABLE vetchium.hub_chat_request_creations (
    hub_user_did uuid NOT NULL,
    created_on date NOT NULL,
    created integer NOT NULL CHECK (created >= 1),
    PRIMARY KEY (hub_user_did, created_on, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX hub_chat_request_creations_prune_idx
    ON vetchium.hub_chat_request_creations (created_on, hub_user_did);
-- The sends a day's count holds, by idempotency key, so a retried send
-- counts once (MKT-REQ-006); they go with the day's count.
CREATE TABLE vetchium.hub_chat_request_sends (
    hub_user_did uuid NOT NULL,
    idempotency_key text NOT NULL,
    created_on date NOT NULL,
    PRIMARY KEY (hub_user_did, idempotency_key, country_shard_id),
    FOREIGN KEY (hub_user_did, created_on, country_shard_id)
        REFERENCES vetchium.hub_chat_request_creations
            (hub_user_did, created_on, country_shard_id)
        ON DELETE CASCADE,
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0)
);
CREATE INDEX hub_chat_request_sends_day_idx
    ON vetchium.hub_chat_request_sends (hub_user_did, created_on);

-- One-way blocks, follows, and mutes between Hub users (agent-guides/posts.md).
CREATE TYPE vetchium.hub_follow_state AS ENUM
    ('none', 'pending', 'following', 'rejected');

-- The authority for one pair (PST-REL-001): the remote user follows the local
-- user, and the local user blocks the remote user.
CREATE TABLE vetchium.hub_relationships (
    local_hub_user_did uuid NOT NULL,
    remote_hub_user_did uuid NOT NULL,
    remote_handle text NOT NULL,
    -- The remote user's number: a routing hint, and where the fan-out sends a
    -- follower's posts (CS-MSG-006). 0 on a row that only records an unfollow
    -- which overtook its follow, and on a scrubbed row.
    remote_country_shard_id integer NOT NULL DEFAULT 0
        CHECK (remote_country_shard_id >= 0),
    is_follower boolean NOT NULL DEFAULT false,
    followed_at timestamptz,
    -- The highest follow_seq applied from the remote follower.
    follower_seq bigint NOT NULL DEFAULT 0,
    is_blocked boolean NOT NULL DEFAULT false,
    blocked_at timestamptz,
    -- Versions hub-relationship-changed (PST-REL-006). The other tenant keeps
    -- a watermark for it, and one for follower_seq, so the reaper scrubs a
    -- row and never deletes it.
    version bigint NOT NULL DEFAULT 1,
    -- Set by a trigger on every change; the reaper reads it (PST-REL-015).
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (local_hub_user_did, remote_hub_user_did, country_shard_id),
    CHECK (local_hub_user_did <> remote_hub_user_did),
    CHECK (is_follower = (followed_at IS NOT NULL)),
    CHECK (is_blocked = (blocked_at IS NOT NULL)),
    CHECK (NOT (is_follower AND is_blocked)),
    CHECK (NOT is_follower OR remote_country_shard_id > 0),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (local_hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX hub_relationships_blocks_idx ON vetchium.hub_relationships
    (local_hub_user_did, blocked_at DESC, remote_hub_user_did)
    WHERE is_blocked;
-- The fan-out reads the distinct numbers of an author's followers by skipping
-- from one number to the next (PST-TL-003).
CREATE INDEX hub_relationships_followers_idx ON vetchium.hub_relationships
    (local_hub_user_did, remote_country_shard_id) WHERE is_follower;
-- The reap-hub-relationships scan (PST-REL-015).
CREATE INDEX hub_relationships_idle_idx ON vetchium.hub_relationships
    (updated_at) WHERE NOT is_follower AND NOT is_blocked
        AND remote_handle <> '';

-- +goose StatementBegin
CREATE FUNCTION vetchium.touch_hub_relationship()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    NEW.updated_at := now();
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER hub_relationships_touch
BEFORE UPDATE ON vetchium.hub_relationships
FOR EACH ROW EXECUTE FUNCTION vetchium.touch_hub_relationship();

-- The local user's own view of one pair, for screens (PST-REL-008).
CREATE TABLE vetchium.hub_relationship_copies (
    local_hub_user_did uuid NOT NULL,
    remote_hub_user_did uuid NOT NULL,
    remote_handle text NOT NULL,
    -- Routing hint only (federation.md); never authoritative.
    remote_country_shard_id integer NOT NULL
        CHECK (remote_country_shard_id > 0),
    follow_state vetchium.hub_follow_state NOT NULL DEFAULT 'none',
    follow_seq bigint NOT NULL DEFAULT 0,
    followed_at timestamptz,
    blocked_by_remote boolean NOT NULL DEFAULT false,
    -- Set by a trigger on every change; the reaper reads it (PST-REL-015).
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (local_hub_user_did, remote_hub_user_did, country_shard_id),
    CHECK (local_hub_user_did <> remote_hub_user_did),
    CHECK ((follow_state IN ('pending', 'following'))
        = (followed_at IS NOT NULL)),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (local_hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX hub_relationship_copies_following_idx
    ON vetchium.hub_relationship_copies
    (local_hub_user_did, followed_at DESC, remote_hub_user_did)
    WHERE follow_state IN ('pending', 'following');
-- The readers of one author, for the Timeline receiver (PST-TL-005).
CREATE INDEX hub_relationship_copies_author_idx
    ON vetchium.hub_relationship_copies (remote_hub_user_did)
    WHERE follow_state IN ('pending', 'following');
-- Unfollow and block lookups by the stored handle (PST-REL-008, PST-REL-010).
CREATE INDEX hub_relationship_copies_handle_idx
    ON vetchium.hub_relationship_copies (local_hub_user_did, remote_handle);
-- The reap-hub-pending-follows scan (PST-FOL-014).
CREATE INDEX hub_relationship_copies_pending_idx
    ON vetchium.hub_relationship_copies (followed_at)
    WHERE follow_state = 'pending';
-- The reap-hub-relationships scan (PST-REL-015).
CREATE INDEX hub_relationship_copies_idle_idx
    ON vetchium.hub_relationship_copies (updated_at)
    WHERE follow_state IN ('none', 'rejected') AND NOT blocked_by_remote;
CREATE TRIGGER hub_relationship_copies_touch
BEFORE UPDATE ON vetchium.hub_relationship_copies
FOR EACH ROW EXECUTE FUNCTION vetchium.touch_hub_relationship();

-- One row per follow the user sent, for the daily limit (PST-FOL-004).
CREATE TABLE vetchium.hub_follow_log (
    follow_log_id uuid NOT NULL DEFAULT uuidv7(),
    hub_user_did uuid NOT NULL,
    followed_at timestamptz NOT NULL DEFAULT now(),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (follow_log_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX hub_follow_log_user_idx ON vetchium.hub_follow_log
    (hub_user_did, followed_at);
CREATE INDEX hub_follow_log_age_idx ON vetchium.hub_follow_log
    (followed_at);

-- The reader's Timeline: one reference to a post for each followed author and
-- the reader's own posts (PST-TL-001). The words stay in the author's tenant.
CREATE TABLE vetchium.hub_timeline_entries (
    reader_hub_user_did uuid NOT NULL,
    author_hub_user_did uuid NOT NULL,
    author_handle text NOT NULL,
    -- Routing hint only (federation.md); never authoritative.
    author_country_shard_id integer NOT NULL
        CHECK (author_country_shard_id > 0),
    post_id text COLLATE "C" NOT NULL
        CHECK (post_id ~ '^[0-9a-v]{20}[0-9a-z]{20}$'),
    -- The post's `created_at` for a direct entry, the Repeat's for a repeat
    -- entry (PST-TL-001).
    entry_at timestamptz NOT NULL,
    -- Set on a repeat entry: the user whose Repeat put the post here
    -- (PST-RPT-010). The number is a routing hint only (federation.md).
    repeater_hub_user_did uuid,
    repeater_handle text,
    repeater_country_shard_id integer CHECK (repeater_country_shard_id > 0),
    PRIMARY KEY (reader_hub_user_did, post_id, country_shard_id),
    CHECK ((repeater_hub_user_did IS NULL) = (repeater_handle IS NULL)
        AND (repeater_hub_user_did IS NULL)
            = (repeater_country_shard_id IS NULL)),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (reader_hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX hub_timeline_entries_list_idx
    ON vetchium.hub_timeline_entries
    (reader_hub_user_did, entry_at DESC, post_id DESC);
CREATE INDEX hub_timeline_entries_author_idx
    ON vetchium.hub_timeline_entries
    (reader_hub_user_did, author_hub_user_did);
CREATE INDEX hub_timeline_entries_repeater_idx
    ON vetchium.hub_timeline_entries
    (reader_hub_user_did, repeater_hub_user_did)
    WHERE repeater_hub_user_did IS NOT NULL;
CREATE INDEX hub_timeline_entries_age_idx
    ON vetchium.hub_timeline_entries (entry_at);

CREATE TABLE vetchium.hub_user_mutes (
    muter_hub_user_did uuid NOT NULL,
    muted_hub_user_did uuid NOT NULL,
    muted_handle text NOT NULL,
    -- Routing hint only (federation.md); never authoritative.
    muted_country_shard_id integer NOT NULL
        CHECK (muted_country_shard_id > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (muter_hub_user_did, muted_hub_user_did, country_shard_id),
    CHECK (muter_hub_user_did <> muted_hub_user_did),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (muter_hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX hub_user_mutes_list_idx ON vetchium.hub_user_mutes
    (muter_hub_user_did, created_at DESC, muted_hub_user_did);

-- Hub timeline posts (agent-guides/posts.md, Posts). The author's home tenant
-- holds the words; removal clears them and keeps the row.
CREATE TYPE vetchium.hub_post_kind AS ENUM ('post', 'quote', 'repeat', 'article');
-- Only an Article post is ever `unpublished` (ART-PUB-005). `hidden` is an
-- administrator's takedown that can be restored: only the author reads it
-- (MOD-PST-001).
CREATE TYPE vetchium.hub_post_state AS ENUM (
    'live', 'removed', 'taken_down', 'unpublished', 'hidden'
);
CREATE TYPE vetchium.hub_quote_target_type AS ENUM ('timeline_post', 'opening');

CREATE TABLE vetchium.hub_posts (
    post_id text COLLATE "C" NOT NULL
        CHECK (post_id ~ '^[0-9a-v]{20}[0-9a-z]{20}$'),
    author_hub_user_did uuid NOT NULL,
    kind vetchium.hub_post_kind NOT NULL,
    body text,
    allow_replies boolean NOT NULL DEFAULT true,
    -- 0 to 3 Opening catalog tags, NULL when none (PST-TAG-004).
    tag_oids text[],
    state vetchium.hub_post_state NOT NULL DEFAULT 'live',
    revision integer NOT NULL DEFAULT 1,
    version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT now(),
    edited_at timestamptz,
    removed_at timestamptz,
    -- Set when post cleanup finished (PST-RPL-013).
    cleanup_done_at timestamptz,
    -- The last reply author whose hub-post-removed event a cleanup commit
    -- enqueued; the next commit resumes after it.
    cleanup_author_cursor uuid,
    -- The quote target reference (PST-OWN-004, PST-QTE-002). The address is a
    -- handle or an Org domain; the number is a routing hint only
    -- (federation.md). The target ID is a post ID or an Opening number.
    quote_target_type vetchium.hub_quote_target_type,
    quote_owner_principal_type text
        CHECK (quote_owner_principal_type IN ('hub_user', 'org')),
    quote_owner_did uuid,
    quote_owner_address text,
    quote_owner_country_shard_id integer
        CHECK (quote_owner_country_shard_id > 0),
    quote_target_id text,
    CHECK (
        CASE kind
            WHEN 'quote' THEN quote_target_type IS NOT NULL
                AND quote_owner_principal_type IS NOT NULL
                AND quote_owner_did IS NOT NULL
                AND quote_owner_address IS NOT NULL
                AND quote_owner_country_shard_id IS NOT NULL
                AND quote_target_id IS NOT NULL
            -- A Repeat has no words and only a post as its original
            -- (PST-RPT-001).
            WHEN 'repeat' THEN quote_target_type = 'timeline_post'
                AND quote_owner_principal_type = 'hub_user'
                AND quote_owner_did IS NOT NULL
                AND quote_owner_address IS NOT NULL
                AND quote_owner_country_shard_id IS NOT NULL
                AND quote_target_id IS NOT NULL
                AND body IS NULL
                AND tag_oids IS NULL
                AND NOT allow_replies
            ELSE quote_target_type IS NULL
                AND quote_owner_principal_type IS NULL
                AND quote_owner_did IS NULL
                AND quote_owner_address IS NULL
                AND quote_owner_country_shard_id IS NULL
                AND quote_target_id IS NULL
        END
    ),
    -- An Article post has no body, and only it can be unpublished.
    CHECK (kind <> 'article' OR body IS NULL),
    CHECK (state <> 'unpublished' OR kind = 'article'),
    CONSTRAINT hub_posts_tags_check CHECK (
        tag_oids IS NULL OR (cardinality(tag_oids) BETWEEN 1 AND 3
            AND array_position(tag_oids, NULL) IS NULL
            AND vetchium.array_is_distinct(tag_oids)
            AND array_to_string(tag_oids, ',')
                ~ '^[a-z0-9]+(-[a-z0-9]+)*(,[a-z0-9]+(-[a-z0-9]+)*)*$')
    ),
    -- A live or hidden body holds 1 to 512 code points with no surrounding
    -- whitespace (PST-GEN-003, MOD-PST-001); a removed body is NULL
    -- (PST-POS-007). The words of an Article are in its own tables.
    CHECK (
        CASE
            WHEN state IN ('live', 'hidden') THEN
                kind IN ('repeat', 'article') OR (body IS NOT NULL
                    AND char_length(body) BETWEEN 1 AND 512
                    AND body !~ '^\s|\s$')
            WHEN state = 'removed' THEN body IS NULL
            ELSE true
        END
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (post_id, country_shard_id),
    UNIQUE (post_id),
    FOREIGN KEY (author_hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE TRIGGER hub_posts_check_tag_oids
BEFORE INSERT OR UPDATE OF tag_oids ON vetchium.hub_posts
FOR EACH ROW EXECUTE FUNCTION vetchium.check_opening_tag_oids();
-- The author's own lists also read hidden posts (MOD-PST-006).
CREATE INDEX hub_posts_author_live_idx ON vetchium.hub_posts
    (author_hub_user_did, created_at DESC, post_id DESC)
    WHERE state IN ('live', 'hidden');
CREATE INDEX hub_posts_author_created_idx ON vetchium.hub_posts
    (author_hub_user_did, created_at);
-- The retention scan (PST-RET-001).
CREATE INDEX hub_posts_created_idx ON vetchium.hub_posts (created_at, post_id);
-- The post cleanup scan (PST-RPL-013).
CREATE INDEX hub_posts_cleanup_idx ON vetchium.hub_posts (removed_at, post_id)
    WHERE state IN ('removed', 'taken_down') AND cleanup_done_at IS NULL;
-- An author's published Articles (ART-RD-006).
CREATE INDEX hub_posts_author_article_idx ON vetchium.hub_posts
    (author_hub_user_did, created_at DESC, post_id DESC)
    WHERE state IN ('live', 'hidden') AND kind = 'article';
-- One live Repeat of a post for each author (PST-RPT-004).
CREATE UNIQUE INDEX hub_posts_live_repeat_idx ON vetchium.hub_posts
    (author_hub_user_did, quote_target_id)
    WHERE kind = 'repeat' AND state = 'live';

-- The pending fan-out of a post to its author's followers (PST-TL-003). A new
-- post, quote, or Repeat inserts its row; the fan-out job deletes it in the
-- commit that enqueues the events. Only this table changes while a fan-out
-- runs, never hub_posts.
CREATE TABLE vetchium.hub_post_fanouts (
    post_id text COLLATE "C" NOT NULL,
    -- The post's created_at, so the scan needs no join.
    created_at timestamptz NOT NULL,
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (post_id, country_shard_id),
    FOREIGN KEY (post_id, country_shard_id)
        REFERENCES vetchium.hub_posts (post_id, country_shard_id)
        ON DELETE CASCADE
);
-- The fan-out scan (PST-TL-003).
CREATE INDEX hub_post_fanouts_scan_idx ON vetchium.hub_post_fanouts
    (created_at, post_id);

-- The reply, quote, and Repeat counts of a post (PST-RPL-014). Only the count
-- job writes it, so no request waits on a counter row. No row reads as 0.
CREATE TABLE vetchium.hub_post_counters (
    post_id text COLLATE "C" NOT NULL,
    reply_count integer NOT NULL DEFAULT 0 CHECK (reply_count >= 0),
    quote_count integer NOT NULL DEFAULT 0 CHECK (quote_count >= 0),
    repeat_count integer NOT NULL DEFAULT 0 CHECK (repeat_count >= 0),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (post_id, country_shard_id),
    FOREIGN KEY (post_id, country_shard_id)
        REFERENCES vetchium.hub_posts (post_id, country_shard_id)
        ON DELETE CASCADE
);

-- One row for each change to a post's counts, inserted in the transaction of
-- the change and applied once by the count job. No foreign key, so an insert
-- locks no shared row.
CREATE TABLE vetchium.hub_post_count_deltas (
    -- Orders the count job's batches. It is not the commit order.
    delta_id uuid NOT NULL DEFAULT uuidv7(),
    post_id text COLLATE "C" NOT NULL,
    -- The parent reply whose child_count and child_row_count change.
    parent_reply_id text COLLATE "C",
    reply_delta integer NOT NULL DEFAULT 0,
    child_delta integer NOT NULL DEFAULT 0,
    -- Only a registered sub-reply adds to it; the job applies the positive
    -- part, so the child row count never goes down (PST-RPL-014).
    child_row_delta integer NOT NULL DEFAULT 0,
    quote_delta integer NOT NULL DEFAULT 0,
    repeat_delta integer NOT NULL DEFAULT 0,
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (delta_id, country_shard_id)
);

-- The follower counts of Hub users (PST-FOL-010).
CREATE TABLE vetchium.hub_user_counters (
    hub_user_did uuid NOT NULL,
    follower_count integer NOT NULL DEFAULT 0 CHECK (follower_count >= 0),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (hub_user_did, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);

-- One row for each follow or follow end at this user's tenant, applied once
-- by the count job.
CREATE TABLE vetchium.hub_user_count_deltas (
    delta_id uuid NOT NULL DEFAULT uuidv7(),
    hub_user_did uuid NOT NULL,
    follower_delta integer NOT NULL,
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (delta_id, country_shard_id)
);

CREATE TABLE vetchium.hub_post_revisions (
    post_id text COLLATE "C" NOT NULL,
    revision integer NOT NULL,
    body text NOT NULL,
    -- The tags of this revision (PST-POS-006).
    tag_oids text[],
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (post_id, revision, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (post_id, country_shard_id)
        REFERENCES vetchium.hub_posts (post_id, country_shard_id)
        ON DELETE CASCADE
);

-- Hub post quotes (agent-guides/posts.md, Quotes). The target owner's tenant
-- holds one row for each quote post; the quoter's tenant holds the words.
CREATE TABLE vetchium.hub_post_quotes (
    target_post_id text COLLATE "C" NOT NULL,
    quoter_hub_user_did uuid NOT NULL,
    quoter_handle text NOT NULL,
    -- Routing hint only (federation.md); never authoritative.
    quoter_country_shard_id integer NOT NULL
        CHECK (quoter_country_shard_id > 0),
    quote_post_id text COLLATE "C" NOT NULL
        CHECK (quote_post_id ~ '^[0-9a-v]{20}[0-9a-z]{20}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (target_post_id, quote_post_id, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (target_post_id, country_shard_id)
        REFERENCES vetchium.hub_posts (post_id, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX hub_post_quotes_list_idx ON vetchium.hub_post_quotes
    (target_post_id, created_at DESC, quote_post_id DESC);

-- Hub post repeats (agent-guides/posts.md, Repeats). The original owner's
-- tenant holds one row for each live Repeat; the repeater's tenant holds the
-- Repeat itself. Nobody lists the rows, so there is no list index.
CREATE TABLE vetchium.hub_post_repeats (
    target_post_id text COLLATE "C" NOT NULL,
    repeater_hub_user_did uuid NOT NULL,
    repeater_handle text NOT NULL,
    -- Routing hint only (federation.md); never authoritative.
    repeater_country_shard_id integer NOT NULL
        CHECK (repeater_country_shard_id > 0),
    repeat_post_id text COLLATE "C" NOT NULL
        CHECK (repeat_post_id ~ '^[0-9a-v]{20}[0-9a-z]{20}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (target_post_id, repeat_post_id, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (target_post_id, country_shard_id)
        REFERENCES vetchium.hub_posts (post_id, country_shard_id)
        ON DELETE CASCADE
);

-- Hub post replies (agent-guides/posts.md, Replies). The reply author's tenant
-- holds the words; the post owner's tenant holds the structure and a copy.
-- `hidden` keeps the words for the author (MOD-PST-001).
CREATE TYPE vetchium.hub_reply_text_state AS ENUM (
    'pending', 'live', 'removed', 'taken_down', 'post_removed', 'hidden'
);
CREATE TYPE vetchium.hub_post_reply_state AS ENUM (
    'live', 'hidden_by_owner', 'author_removed'
);

CREATE TABLE vetchium.hub_reply_texts (
    reply_id text COLLATE "C" NOT NULL
        CHECK (reply_id ~ '^[0-9a-v]{20}[0-9a-z]{20}$'),
    author_hub_user_did uuid NOT NULL,
    post_owner_hub_user_did uuid NOT NULL,
    post_owner_handle text NOT NULL,
    -- Routing hint only (federation.md); never authoritative.
    post_owner_country_shard_id integer NOT NULL
        CHECK (post_owner_country_shard_id > 0),
    post_id text COLLATE "C" NOT NULL
        CHECK (post_id ~ '^[0-9a-v]{20}[0-9a-z]{20}$'),
    parent_reply_id text COLLATE "C"
        CHECK (parent_reply_id ~ '^[0-9a-v]{20}[0-9a-z]{20}$'),
    -- The parent reply's author, for an edit's block check (PST-RPL-016).
    parent_author_hub_user_did uuid,
    -- The sub-reply this reply answers: its author, for the same edit check
    -- (PST-RPL-017). NULL when the reply answers its parent.
    reply_to_author_hub_user_did uuid,
    -- Set only while the reply is pending (PST-RPL-006, PST-RPL-008).
    operation_id uuid,
    body text,
    state vetchium.hub_reply_text_state NOT NULL,
    revision integer NOT NULL DEFAULT 1,
    version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT now(),
    edited_at timestamptz,
    removed_at timestamptz,
    -- The reply's post is an Article, so a live reply has no age limit
    -- (ART-RET-002).
    on_article boolean NOT NULL DEFAULT false,
    CHECK ((state = 'pending') = (operation_id IS NOT NULL)),
    CHECK ((parent_reply_id IS NULL) = (parent_author_hub_user_did IS NULL)),
    CHECK (reply_to_author_hub_user_did IS NULL OR parent_reply_id IS NOT NULL),
    -- Words hold 1 to 512 code points with no surrounding whitespace
    -- (PST-GEN-003); removal clears them (PST-RPL-011).
    CHECK (
        CASE state
            WHEN 'removed' THEN body IS NULL
            WHEN 'taken_down' THEN true
            ELSE body IS NOT NULL
                AND char_length(body) BETWEEN 1 AND 512
                AND body !~ '^\s|\s$'
        END
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (reply_id, country_shard_id),
    UNIQUE (reply_id),
    FOREIGN KEY (author_hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX hub_reply_texts_author_tab_idx ON vetchium.hub_reply_texts
    (author_hub_user_did, created_at DESC, reply_id DESC)
    WHERE state IN ('live', 'post_removed', 'hidden');
CREATE INDEX hub_reply_texts_author_cap_idx ON vetchium.hub_reply_texts
    (author_hub_user_did, created_at);
CREATE INDEX hub_reply_texts_post_idx ON vetchium.hub_reply_texts
    (post_owner_hub_user_did, post_id);
CREATE INDEX hub_reply_texts_operation_idx ON vetchium.hub_reply_texts
    (operation_id) WHERE operation_id IS NOT NULL;
-- The retention scan (PST-RET-001).
CREATE INDEX hub_reply_texts_created_idx ON vetchium.hub_reply_texts
    (created_at, reply_id);

CREATE TABLE vetchium.hub_reply_revisions (
    reply_id text COLLATE "C" NOT NULL,
    revision integer NOT NULL,
    body text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (reply_id, revision, country_shard_id),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    FOREIGN KEY (reply_id, country_shard_id)
        REFERENCES vetchium.hub_reply_texts (reply_id, country_shard_id)
        ON DELETE CASCADE
);

CREATE TABLE vetchium.hub_post_replies (
    post_id text COLLATE "C" NOT NULL,
    reply_id text COLLATE "C" NOT NULL
        CHECK (reply_id ~ '^[0-9a-v]{20}[0-9a-z]{20}$'),
    parent_reply_id text COLLATE "C",
    -- The sub-reply this sub-reply answers, with its author's permanent
    -- handle (PST-RPL-017). No foreign key: a later change to the target
    -- changes nothing here.
    reply_to_reply_id text COLLATE "C"
        CHECK (reply_to_reply_id ~ '^[0-9a-v]{20}[0-9a-z]{20}$'),
    reply_to_handle text,
    author_hub_user_did uuid NOT NULL,
    author_handle text NOT NULL,
    -- Routing hint only (federation.md); never authoritative.
    author_country_shard_id integer NOT NULL
        CHECK (author_country_shard_id > 0),
    -- The reply copy; NULL once the author removed the reply (PST-OWN-002).
    body text,
    revision integer NOT NULL DEFAULT 1,
    state vetchium.hub_post_reply_state NOT NULL DEFAULT 'live',
    -- The reply author's tenant reported an administrator's hide; the copy
    -- stays for a restore (MOD-PST-004).
    hidden_by_moderation boolean NOT NULL DEFAULT false,
    child_count integer NOT NULL DEFAULT 0 CHECK (child_count >= 0),
    -- Never goes down, so a placeholder stays while a sub-reply row exists
    -- (PST-RPL-014, PST-THR-004).
    child_row_count integer NOT NULL DEFAULT 0 CHECK (child_row_count >= 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (post_id, reply_id, country_shard_id),
    FOREIGN KEY (post_id, parent_reply_id, country_shard_id)
        REFERENCES vetchium.hub_post_replies
            (post_id, reply_id, country_shard_id),
    CHECK ((state = 'author_removed') = (body IS NULL)),
    CHECK ((reply_to_reply_id IS NULL) = (reply_to_handle IS NULL)),
    CHECK (reply_to_reply_id IS NULL OR parent_reply_id IS NOT NULL),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    -- insertReply reads this name.
    CONSTRAINT hub_post_replies_post_id_fkey
        FOREIGN KEY (post_id, country_shard_id)
        REFERENCES vetchium.hub_posts (post_id, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX hub_post_replies_top_idx ON vetchium.hub_post_replies
    (post_id, created_at, reply_id) WHERE parent_reply_id IS NULL;
CREATE INDEX hub_post_replies_children_idx ON vetchium.hub_post_replies
    (post_id, parent_reply_id, created_at, reply_id)
    WHERE parent_reply_id IS NOT NULL;
CREATE INDEX hub_post_replies_author_idx ON vetchium.hub_post_replies
    (post_id, author_hub_user_did);

-- Hub Articles (agent-guides/articles.md). The author's home tenant holds the
-- texts. An Article is a post once it was first published: the hub_posts row
-- of kind `article` has the Article's ID. Limits of titles, texts, and slugs
-- have one home, the contract, so no constraint repeats them (ART-LIM-001).
CREATE TYPE vetchium.hub_article_state AS ENUM (
    'draft', 'published', 'unpublished'
);

CREATE TABLE vetchium.hub_articles (
    article_id text COLLATE "C" NOT NULL
        CHECK (article_id ~ '^[0-9a-v]{20}[0-9a-z]{20}$'),
    author_hub_user_did uuid NOT NULL,
    state vetchium.hub_article_state NOT NULL DEFAULT 'draft',
    slug text CHECK (slug <> ''),
    -- The title and tags of the working copy; its text is in
    -- hub_article_texts.
    title text NOT NULL,
    tag_oids text[],
    -- The revision of the working copy, the one that the newest version
    -- copied (0 before the first version), and that version's number.
    revision integer NOT NULL DEFAULT 1,
    saved_revision integer NOT NULL DEFAULT 0,
    latest_version integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    first_published_at timestamptz,
    CHECK ((state = 'draft') = (first_published_at IS NULL)),
    CHECK (state = 'draft' OR (slug IS NOT NULL AND latest_version > 0)),
    CONSTRAINT hub_articles_tags_check CHECK (
        tag_oids IS NULL OR (cardinality(tag_oids) BETWEEN 1 AND 3
            AND array_position(tag_oids, NULL) IS NULL
            AND vetchium.array_is_distinct(tag_oids)
            AND array_to_string(tag_oids, ',')
                ~ '^[a-z0-9]+(-[a-z0-9]+)*(,[a-z0-9]+(-[a-z0-9]+)*)*$')
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (article_id, country_shard_id),
    UNIQUE (article_id),
    FOREIGN KEY (author_hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE TRIGGER hub_articles_check_tag_oids
BEFORE INSERT OR UPDATE OF tag_oids ON vetchium.hub_articles
FOR EACH ROW EXECUTE FUNCTION vetchium.check_opening_tag_oids();
-- One slug for each author, over all states (ART-SLG-002).
CREATE UNIQUE INDEX hub_articles_author_slug_idx ON vetchium.hub_articles
    (author_hub_user_did, slug);
-- The author's own list (ART-RD-007).
CREATE INDEX hub_articles_author_updated_idx ON vetchium.hub_articles
    (author_hub_user_did, updated_at DESC, article_id DESC);

CREATE TABLE vetchium.hub_article_texts (
    article_id text COLLATE "C" NOT NULL,
    body text NOT NULL,
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (article_id, country_shard_id),
    FOREIGN KEY (article_id, country_shard_id)
        REFERENCES vetchium.hub_articles (article_id, country_shard_id)
        ON DELETE CASCADE
);

CREATE TABLE vetchium.hub_article_versions (
    article_id text COLLATE "C" NOT NULL,
    version integer NOT NULL CHECK (version > 0),
    title text NOT NULL,
    body text NOT NULL,
    tag_oids text[],
    -- The first part of body, which a card renders (ART-RD-003).
    excerpt text NOT NULL,
    excerpt_truncated boolean NOT NULL,
    reading_minutes integer NOT NULL CHECK (reading_minutes > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (article_id, version, country_shard_id),
    FOREIGN KEY (article_id, country_shard_id)
        REFERENCES vetchium.hub_articles (article_id, country_shard_id)
        ON DELETE CASCADE
);

CREATE TYPE vetchium.hub_article_image_format AS ENUM ('jpeg', 'png');
CREATE TYPE vetchium.hub_article_image_state AS ENUM (
    'uploading',
    'active',
    'pending_delete'
);

-- An image belongs to its author, not to one Article (ART-IMG-002).
CREATE TABLE vetchium.hub_article_image_objects (
    object_id uuid NOT NULL DEFAULT gen_random_uuid(),
    hub_user_did uuid NOT NULL,
    format vetchium.hub_article_image_format NOT NULL,
    byte_size integer NOT NULL CHECK (byte_size > 0),
    width integer NOT NULL CHECK (width BETWEEN 16 AND 7680),
    height integer NOT NULL CHECK (height BETWEEN 16 AND 7680),
    content_sha256 bytea NOT NULL CHECK (octet_length(content_sha256) = 32),
    state vetchium.hub_article_image_state NOT NULL DEFAULT 'uploading',
    -- When the last reference ended (ART-IMG-003).
    unreferenced_at timestamptz,
    attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    lease_token uuid,
    leased_until timestamptz,
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now(),
    upload_expires_at timestamptz,
    delete_requested_at timestamptz,
    CONSTRAINT hub_article_image_objects_dimensions_check CHECK (
        width::bigint * height::bigint <= 33177600
    ),
    CONSTRAINT hub_article_image_objects_state_check CHECK (
        (state = 'uploading' AND upload_expires_at IS NOT NULL AND
            delete_requested_at IS NULL) OR
        (state = 'active' AND upload_expires_at IS NULL AND
            delete_requested_at IS NULL) OR
        (state = 'pending_delete' AND upload_expires_at IS NULL AND
            delete_requested_at IS NOT NULL)
    ),
    CONSTRAINT hub_article_image_objects_unreferenced_check CHECK (
        unreferenced_at IS NULL OR state = 'active'
    ),
    CONSTRAINT hub_article_image_objects_lease_check CHECK (
        (lease_token IS NULL) = (leased_until IS NULL)
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (object_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);
-- The count of one user's unused images (ART-LIM-001).
CREATE INDEX hub_article_image_objects_unused_user_idx
    ON vetchium.hub_article_image_objects (hub_user_did)
    WHERE state = 'uploading' OR unreferenced_at IS NOT NULL;
-- The scans of the delete-hub-article-images job (ART-IMG-004).
CREATE INDEX hub_article_image_objects_unreferenced_idx
    ON vetchium.hub_article_image_objects (unreferenced_at)
    WHERE unreferenced_at IS NOT NULL;
CREATE INDEX hub_article_image_objects_uploading_idx
    ON vetchium.hub_article_image_objects (upload_expires_at)
    WHERE state = 'uploading';
CREATE INDEX hub_article_image_objects_deletion_idx
    ON vetchium.hub_article_image_objects (next_attempt_at)
    WHERE state = 'pending_delete';

-- The images that an Article's working copy or newest version names.
CREATE TABLE vetchium.hub_article_image_refs (
    article_id text COLLATE "C" NOT NULL,
    object_id uuid NOT NULL,
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (article_id, object_id, country_shard_id),
    FOREIGN KEY (article_id, country_shard_id)
        REFERENCES vetchium.hub_articles (article_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (object_id, country_shard_id)
        REFERENCES vetchium.hub_article_image_objects
            (object_id, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX hub_article_image_refs_object_idx
    ON vetchium.hub_article_image_refs (object_id);

-- Billable facts derived from recording actions (MKT-STM-001).
-- Authoritative on consumer tenant; outlives applicant retention with numbers only
-- (MKT-STM-004), deleted three years after engagement becomes terminal.
CREATE TABLE vetchium.org_activity_facts (
    fact_id uuid NOT NULL,
    org_did uuid NOT NULL,
    engagement_id uuid NOT NULL,
    org_application_id uuid NOT NULL,
    fact_date date NOT NULL,
    fact_kind text NOT NULL CHECK (
        fact_kind IN (
            'joined',
            'separated',
            'interview_completed',
            'interview_no_show',
            'assessment_result',
            'background_check_outcome'
        )
    ),
    reference_id text NOT NULL DEFAULT '',
    opening_number integer NOT NULL CHECK (opening_number >= 1),
    opening_title text NOT NULL,
    application_number integer NOT NULL CHECK (application_number >= 1),
    applicant_display_name text NOT NULL DEFAULT '',
    corrected boolean NOT NULL DEFAULT false,
    recorded_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT org_activity_facts_unique UNIQUE (
        engagement_id, org_application_id, fact_kind, reference_id
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (fact_id, country_shard_id),
    FOREIGN KEY (org_did, country_shard_id)
        REFERENCES vetchium.orgs (org_did, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (engagement_id, country_shard_id)
        REFERENCES vetchium.org_engagements (engagement_id, country_shard_id)
        ON DELETE CASCADE,
    FOREIGN KEY (org_application_id, country_shard_id)
        REFERENCES vetchium.org_applications
            (org_application_id, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX org_activity_facts_statement_idx
    ON vetchium.org_activity_facts (engagement_id, fact_date ASC, fact_id ASC);
CREATE INDEX org_activity_facts_application_idx
    ON vetchium.org_activity_facts (org_application_id);

-- Moderation (agent-guides/moderation.md). The tenant that holds a target's
-- account owns its case, reports, and decisions (MOD-GEN-001). Rows carry the
-- owner's number. A case outlives a removed target, so nothing here references
-- the content or the account. `target_key` is the post or reply ID,
-- `<org did>:<opening number>`, or the account's DID.
CREATE TABLE vetchium.moderation_cases (
    case_id uuid NOT NULL,
    target_type text NOT NULL CHECK (target_type IN (
        'post', 'reply', 'article', 'opening', 'hub_user', 'org'
    )),
    target_key text NOT NULL CHECK (target_key <> ''),
    -- The Hub user or Org that owns the target.
    owner_did uuid NOT NULL,
    -- What decisions made of the target, kept here to filter the case list.
    status text NOT NULL DEFAULT 'visible'
        CHECK (status IN ('visible', 'hidden', 'deleted', 'suspended')),
    state text NOT NULL DEFAULT 'closed' CHECK (state IN ('open', 'closed')),
    -- Every decision sends back the version it read (MOD-GEN-005).
    version integer NOT NULL DEFAULT 1 CHECK (version >= 1),
    open_reports integer NOT NULL DEFAULT 0 CHECK (open_reports >= 0),
    total_reports integer NOT NULL DEFAULT 0,
    -- The decision that set a status other than `visible`.
    current_decision_id uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    last_activity_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT moderation_cases_id_uuidv7_check CHECK (
        substring(case_id::text FROM 15 FOR 1) = '7'
    ),
    CONSTRAINT moderation_cases_open_check CHECK (
        (state = 'open') = (open_reports > 0)
    ),
    CONSTRAINT moderation_cases_reports_check CHECK (
        total_reports >= open_reports
    ),
    CONSTRAINT moderation_cases_target_status_check CHECK (
        CASE
            WHEN target_type IN ('hub_user', 'org')
                THEN status IN ('visible', 'suspended')
            ELSE status IN ('visible', 'hidden', 'deleted')
        END
    ),
    CONSTRAINT moderation_cases_decision_check CHECK (
        status = 'visible' OR current_decision_id IS NOT NULL
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (case_id, country_shard_id),
    UNIQUE (case_id),
    CONSTRAINT moderation_cases_target_key
        UNIQUE (target_type, target_key)
);
-- The case list (MOD-CAS-001).
CREATE INDEX moderation_cases_list_idx ON vetchium.moderation_cases
    (last_activity_at DESC, case_id DESC);
-- The open counts and the open list (MOD-CAS-003).
CREATE INDEX moderation_cases_open_idx ON vetchium.moderation_cases
    (target_type, last_activity_at DESC, case_id DESC)
    WHERE state = 'open';
-- The retention scan (MOD-RET-001).
CREATE INDEX moderation_cases_retention_idx ON vetchium.moderation_cases
    (last_activity_at, case_id)
    WHERE state = 'closed' AND status IN ('visible', 'deleted', 'hidden');

CREATE TABLE vetchium.moderation_reports (
    report_id uuid NOT NULL,
    case_id uuid NOT NULL,
    reporter_hub_user_did uuid NOT NULL,
    reporter_handle text NOT NULL CHECK (reporter_handle <> ''),
    reporter_country_shard_id integer NOT NULL
        CHECK (reporter_country_shard_id > 0),
    -- Only the form: the catalog grows (MOD-RSN-004).
    reason_code text NOT NULL CHECK (reason_code ~ '^V[0-9]{3}$'),
    note text CHECK (
        note = btrim(note) AND char_length(note) BETWEEN 1 AND 1000
    ),
    state text NOT NULL DEFAULT 'open'
        CHECK (state IN ('open', 'dismissed', 'actioned')),
    created_at timestamptz NOT NULL DEFAULT now(),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (report_id, country_shard_id),
    UNIQUE (report_id),
    FOREIGN KEY (case_id, country_shard_id)
        REFERENCES vetchium.moderation_cases (case_id, country_shard_id)
        ON DELETE CASCADE
);
-- One open report of a target by one reporter (MOD-REP-008).
CREATE UNIQUE INDEX moderation_reports_open_idx ON vetchium.moderation_reports
    (case_id, reporter_hub_user_did) WHERE state = 'open';
CREATE INDEX moderation_reports_list_idx ON vetchium.moderation_reports
    (case_id, created_at DESC, report_id DESC);

-- The administrator's email is copied so a decision names them without a
-- foreign key to this tenant's admins.
CREATE TABLE vetchium.moderation_decisions (
    decision_id uuid NOT NULL,
    case_id uuid NOT NULL,
    action text NOT NULL CHECK (action IN (
        'dismiss_reports', 'hide', 'restore', 'delete', 'suspend', 'reinstate'
    )),
    reason_code text CHECK (reason_code ~ '^V[0-9]{3}$'),
    author_text text CHECK (
        author_text = btrim(author_text)
        AND char_length(author_text) BETWEEN 1 AND 1000
    ),
    internal_note text CHECK (
        internal_note = btrim(internal_note)
        AND char_length(internal_note) BETWEEN 1 AND 2000
    ),
    notify boolean NOT NULL DEFAULT false,
    decided_by_admin_user_id uuid NOT NULL,
    decided_by_email text NOT NULL CHECK (decided_by_email <> ''),
    decided_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT moderation_decisions_id_uuidv7_check CHECK (
        substring(decision_id::text FROM 15 FOR 1) = '7'
    ),
    CONSTRAINT moderation_decisions_reason_check CHECK (
        (reason_code IS NOT NULL) = (action IN ('hide', 'delete', 'suspend'))
    ),
    CONSTRAINT moderation_decisions_text_action_check CHECK (
        author_text IS NULL OR action IN ('hide', 'delete', 'suspend')
    ),
    CONSTRAINT moderation_decisions_notify_check CHECK (
        NOT notify OR action <> 'dismiss_reports'
    ),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (decision_id, country_shard_id),
    UNIQUE (decision_id),
    FOREIGN KEY (case_id, country_shard_id)
        REFERENCES vetchium.moderation_cases (case_id, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX moderation_decisions_case_idx ON vetchium.moderation_decisions
    (case_id, decided_at DESC, decision_id DESC);

-- One email that a decision with `notify` owes its author, turned into an
-- outbox row by the workers, which hold the outbox key (MOD-NTC-001).
CREATE TABLE vetchium.moderation_notices (
    notice_id uuid NOT NULL DEFAULT gen_random_uuid(),
    decision_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (notice_id, country_shard_id),
    CONSTRAINT moderation_notices_decision_key UNIQUE (decision_id),
    FOREIGN KEY (decision_id, country_shard_id)
        REFERENCES vetchium.moderation_decisions
            (decision_id, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX moderation_notices_queue_idx ON vetchium.moderation_notices
    (created_at, notice_id);

-- The reporter's tenant counts these for the daily cap (MOD-REP-005) and
-- deletes them after 24 hours (MOD-RET-001).
CREATE TABLE vetchium.hub_sent_reports (
    sent_report_id uuid NOT NULL,
    hub_user_did uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (sent_report_id, country_shard_id),
    FOREIGN KEY (hub_user_did, country_shard_id)
        REFERENCES vetchium.hub_users (hub_user_did, country_shard_id)
        ON DELETE CASCADE
);
CREATE INDEX hub_sent_reports_cap_idx ON vetchium.hub_sent_reports
    (hub_user_did, created_at);
CREATE INDEX hub_sent_reports_created_idx ON vetchium.hub_sent_reports
    (created_at);

-- What a `country_shard` knows of suspended Hub users, its own and remote
-- (MOD-USR-004). `country_shard_id` is the receiving number; a reinstated
-- account keeps its row, so an older event cannot suspend it again.
CREATE TABLE vetchium.hub_suspended_accounts (
    hub_user_did uuid NOT NULL,
    handle text NOT NULL CHECK (handle <> ''),
    account_country_shard_id integer NOT NULL
        CHECK (account_country_shard_id > 0),
    suspended boolean NOT NULL,
    version bigint NOT NULL CHECK (version >= 1),
    updated_at timestamptz NOT NULL DEFAULT now(),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id > 0),
    PRIMARY KEY (hub_user_did, country_shard_id)
);

CREATE TABLE vetchium.idempotency_ledger (
    operation text NOT NULL,
    binding_id text NOT NULL,
    idempotency_key text NOT NULL,
    request_digest bytea NOT NULL CHECK (octet_length(request_digest) = 32),
    response_status integer,
    response_ciphertext bytea,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (operation, binding_id, idempotency_key, country_shard_id),
    CONSTRAINT idempotency_response_consistent CHECK (
        (response_status IS NULL) = (response_ciphertext IS NULL)
    ),
    CONSTRAINT idempotency_expiry_check CHECK (expires_at > created_at),
    country_shard_id integer NOT NULL
        DEFAULT vetchium.current_country_shard_id()
        CHECK (country_shard_id >= 0)
);

CREATE INDEX idempotency_expiry_idx
    ON vetchium.idempotency_ledger (expires_at);

-- Every application transaction that changes a row also writes an audit
-- event. Inserting an audit event marks the transaction; a deferred trigger
-- on every other table checks the mark at commit and refuses the commit
-- without it. Sessions of the table owner (migrations, fixtures, operators)
-- are not application writes. Exempt: idempotency_ledger and
-- federation_command_ledger, the replay ledgers, which record responses
-- rather than changes; federation_outbox_history, which has no trigger; and
-- the delivery updates and deletes of federation_outbox, whose trigger fires
-- on insert only (an enqueue happens beside an audited change).
-- +goose StatementBegin
CREATE FUNCTION vetchium.mark_transaction_audited()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    PERFORM pg_catalog.set_config('vetchium.audited', 'on', true);
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION vetchium.require_audit()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF pg_catalog.current_setting('vetchium.audited', true) = 'on'
        OR TG_TABLE_NAME IN (
            'idempotency_ledger', 'federation_command_ledger',
            'account_country_shards'
        ) THEN
        RETURN NULL;
    END IF;
    IF pg_catalog.pg_has_role(
        current_user,
        (SELECT c.relowner FROM pg_catalog.pg_class AS c WHERE c.oid = TG_RELID),
        'MEMBER'
    ) THEN
        RETURN NULL;
    END IF;
    RAISE EXCEPTION 'transaction changed %.% without an audit event',
        TG_TABLE_SCHEMA, TG_TABLE_NAME
        USING ERRCODE = 'integrity_constraint_violation';
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER audit_marks_transaction
AFTER INSERT ON vetchium.audit_events
FOR EACH ROW EXECUTE FUNCTION vetchium.mark_transaction_audited();

-- Audit events are append-only for the application.
REVOKE UPDATE, DELETE, TRUNCATE ON vetchium.audit_events FROM vetchium_app;

-- +goose StatementBegin
DO $$
DECLARE
    audited regclass;
BEGIN
    FOR audited IN
        SELECT c.oid::regclass
        FROM pg_catalog.pg_class AS c
        WHERE c.relnamespace = 'vetchium'::regnamespace
          AND c.relkind = 'r'
          AND NOT c.relispartition
          AND c.relname NOT IN ('audit_events', 'federation_outbox')
    LOOP
        EXECUTE pg_catalog.format(
            'CREATE CONSTRAINT TRIGGER audit_required '
            'AFTER INSERT OR UPDATE OR DELETE ON %s '
            'DEFERRABLE INITIALLY DEFERRED '
            'FOR EACH ROW EXECUTE FUNCTION vetchium.require_audit()',
            audited
        );
    END LOOP;
END;
$$;
-- +goose StatementEnd

-- Claiming, retrying, failing, and completing an outbox row write no audit
-- event of their own (a failure audits itself).
CREATE CONSTRAINT TRIGGER audit_required
AFTER INSERT ON vetchium.federation_outbox
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION vetchium.require_audit();

-- Refuses a row of another country_shard than the transaction's (CS-WRT-004).
-- The triggers call it for such a row only, so a correct write runs no
-- PL/pgSQL. Exempt is a session of the table owner. Both roles are checked: a
-- foreign key cascade of the application runs as the table owner
-- (current_user), and a test acts as the application with SET ROLE
-- (current_user again). A replication session runs no origin triggers.
-- +goose StatementBegin
CREATE FUNCTION vetchium.require_country_shard()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
    owner oid;
BEGIN
    SELECT c.relowner INTO owner
    FROM pg_catalog.pg_class AS c WHERE c.oid = TG_RELID;
    IF pg_catalog.pg_has_role(session_user, owner, 'MEMBER')
        AND pg_catalog.pg_has_role(current_user, owner, 'MEMBER') THEN
        IF TG_OP = 'DELETE' THEN
            RETURN OLD;
        END IF;
        RETURN NEW;
    END IF;
    RAISE EXCEPTION '% of % with another country_shard than the transaction''s',
        TG_OP, TG_TABLE_NAME
        USING ERRCODE = 'integrity_constraint_violation';
END;
$$;
-- +goose StatementEnd

-- Every table with a country_shard_id gets the three triggers, except
-- country_shards and account_country_shards: they copy the directory, so their
-- number is data and not the number of the writer (make migration-check names
-- both). The two ledgers also hold rows with 0 (CS-TBL-002). The number of a
-- row never changes. A partition takes the triggers of its parent when it is
-- attached, so only the parent gets them here.
-- +goose StatementBegin
DO $$
DECLARE
    guarded record;
    new_differs text;
    old_differs text;
BEGIN
    FOR guarded IN
        SELECT c.oid::regclass AS name, c.relname
        FROM pg_catalog.pg_class AS c
        JOIN pg_catalog.pg_attribute AS a ON a.attrelid = c.oid
            AND a.attname = 'country_shard_id' AND NOT a.attisdropped
        WHERE c.relnamespace = 'vetchium'::regnamespace
          AND c.relkind IN ('r', 'p')
          AND NOT c.relispartition
          AND c.relname NOT IN ('country_shards', 'account_country_shards')
    LOOP
        new_differs := '(NEW.country_shard_id IS DISTINCT FROM '
            'vetchium.current_country_shard_id())';
        old_differs := '(OLD.country_shard_id IS DISTINCT FROM '
            'vetchium.current_country_shard_id())';
        IF guarded.relname IN ('audit_events', 'idempotency_ledger') THEN
            new_differs := '(' || new_differs
                || ' AND NEW.country_shard_id <> 0)';
            old_differs := '(' || old_differs
                || ' AND OLD.country_shard_id <> 0)';
        END IF;
        EXECUTE pg_catalog.format(
            'CREATE TRIGGER country_shard_insert BEFORE INSERT ON %s '
            'FOR EACH ROW WHEN (%s) '
            'EXECUTE FUNCTION vetchium.require_country_shard()',
            guarded.name, new_differs
        );
        EXECUTE pg_catalog.format(
            'CREATE TRIGGER country_shard_update BEFORE UPDATE ON %s '
            'FOR EACH ROW WHEN (%s OR %s OR '
            'OLD.country_shard_id IS DISTINCT FROM NEW.country_shard_id) '
            'EXECUTE FUNCTION vetchium.require_country_shard()',
            guarded.name, old_differs, new_differs
        );
        EXECUTE pg_catalog.format(
            'CREATE TRIGGER country_shard_delete BEFORE DELETE ON %s '
            'FOR EACH ROW WHEN (%s) '
            'EXECUTE FUNCTION vetchium.require_country_shard()',
            guarded.name, old_differs
        );
    END LOOP;
END;
$$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS vetchium.hub_suspended_accounts;
DROP TABLE IF EXISTS vetchium.hub_sent_reports;
DROP TABLE IF EXISTS vetchium.moderation_notices;
DROP TABLE IF EXISTS vetchium.moderation_decisions;
DROP TABLE IF EXISTS vetchium.moderation_reports;
DROP TABLE IF EXISTS vetchium.moderation_cases;
DROP TABLE IF EXISTS vetchium.country_shard_keys;
DROP TABLE IF EXISTS vetchium.account_country_shards;
DROP TABLE IF EXISTS vetchium.country_shards;
DROP TABLE IF EXISTS vetchium.hub_article_image_refs;
DROP TABLE IF EXISTS vetchium.hub_article_image_objects;
DROP TYPE IF EXISTS vetchium.hub_article_image_state;
DROP TYPE IF EXISTS vetchium.hub_article_image_format;
DROP TABLE IF EXISTS vetchium.hub_article_versions;
DROP TABLE IF EXISTS vetchium.hub_article_texts;
DROP TABLE IF EXISTS vetchium.hub_articles;
DROP TYPE IF EXISTS vetchium.hub_article_state;
DROP TABLE IF EXISTS vetchium.hub_user_count_deltas;
DROP TABLE IF EXISTS vetchium.hub_user_counters;
DROP TABLE IF EXISTS vetchium.hub_post_count_deltas;
DROP TABLE IF EXISTS vetchium.hub_post_counters;
DROP TABLE IF EXISTS vetchium.hub_post_fanouts;
DROP TABLE IF EXISTS vetchium.hub_post_replies;
DROP TABLE IF EXISTS vetchium.hub_post_repeats;
DROP TABLE IF EXISTS vetchium.hub_post_quotes;
DROP TABLE IF EXISTS vetchium.hub_reply_revisions;
DROP TABLE IF EXISTS vetchium.hub_reply_texts;
DROP TYPE IF EXISTS vetchium.hub_post_reply_state;
DROP TYPE IF EXISTS vetchium.hub_reply_text_state;
DROP TABLE IF EXISTS vetchium.hub_post_revisions;
DROP TABLE IF EXISTS vetchium.hub_posts;
DROP TYPE IF EXISTS vetchium.hub_quote_target_type;
DROP TYPE IF EXISTS vetchium.hub_post_state;
DROP TYPE IF EXISTS vetchium.hub_post_kind;
DROP TABLE IF EXISTS vetchium.hub_user_mutes;
DROP TABLE IF EXISTS vetchium.hub_timeline_entries;
DROP TABLE IF EXISTS vetchium.hub_follow_log;
DROP TABLE IF EXISTS vetchium.hub_relationship_copies;
DROP TABLE IF EXISTS vetchium.hub_relationships;
DROP TYPE IF EXISTS vetchium.hub_follow_state;
DROP TABLE IF EXISTS vetchium.hub_chat_request_sends;
DROP TABLE IF EXISTS vetchium.hub_chat_request_creations;
DROP TABLE IF EXISTS vetchium.hub_message_notices;
DROP TABLE IF EXISTS vetchium.hub_agency_pointers;
DROP TABLE IF EXISTS vetchium.org_chat_request_creations;
DROP TABLE IF EXISTS vetchium.org_chat_request_opening_blocks;
DROP TABLE IF EXISTS vetchium.org_chat_requests;
DROP TABLE IF EXISTS vetchium.org_conversation_messages;
DROP TABLE IF EXISTS vetchium.org_conversations;
DROP TABLE IF EXISTS vetchium.org_contact_creations;
DROP TABLE IF EXISTS vetchium.org_contact_notes;
DROP TABLE IF EXISTS vetchium.org_contacts;
DROP TABLE IF EXISTS vetchium.hub_application_notices;
DROP TABLE IF EXISTS vetchium.hub_application_projections;
DROP FUNCTION IF EXISTS vetchium.org_user_acts_on_applications(uuid, uuid);
DROP FUNCTION IF EXISTS vetchium.hub_application_closed(text);
DROP FUNCTION IF EXISTS vetchium.hub_application_status(
    vetchium.org_application_state, vetchium.pipeline_stage_kind
);
DROP FUNCTION IF EXISTS vetchium.cancel_upcoming_interviews(uuid[]);
DROP FUNCTION IF EXISTS vetchium.end_pending_consents(uuid[]);
DROP FUNCTION IF EXISTS vetchium.provider_work_status(uuid, uuid, uuid);
DROP FUNCTION IF EXISTS vetchium.end_provider_access(uuid[]);
DROP FUNCTION IF EXISTS vetchium.org_user_reads_applications(uuid, uuid, uuid);
DROP FUNCTION IF EXISTS vetchium.org_user_reads_all_applications(uuid, uuid);
DROP TABLE IF EXISTS vetchium.org_background_check_results;
DROP TABLE IF EXISTS vetchium.org_background_checks;
DROP TYPE IF EXISTS vetchium.org_check_outcome;
DROP TYPE IF EXISTS vetchium.org_consent_state;
DROP TABLE IF EXISTS vetchium.org_application_assessments;
DROP TYPE IF EXISTS vetchium.org_assessment_outcome;
DROP TABLE IF EXISTS vetchium.org_provider_interview_feedback;
DROP TABLE IF EXISTS vetchium.org_provider_interview_interviewers;
DROP TABLE IF EXISTS vetchium.org_interview_feedback;
DROP TABLE IF EXISTS vetchium.org_interview_interviewers;
DROP TABLE IF EXISTS vetchium.org_interviews;
DROP TYPE IF EXISTS vetchium.org_interview_recommendation;
DROP TYPE IF EXISTS vetchium.org_interview_response;
DROP TYPE IF EXISTS vetchium.org_interview_state;
DROP TYPE IF EXISTS vetchium.org_interview_mode;
DROP TABLE IF EXISTS vetchium.org_application_offers;
DROP TYPE IF EXISTS vetchium.org_application_offer_status;
DROP TABLE IF EXISTS vetchium.org_offer_letter_objects;
DROP TYPE IF EXISTS vetchium.org_offer_letter_state;
DROP TABLE IF EXISTS vetchium.org_activity_facts;
DROP TABLE IF EXISTS vetchium.org_application_routes;
DROP TABLE IF EXISTS vetchium.org_engagement_assignments;
DROP TABLE IF EXISTS vetchium.org_application_history;
DROP TABLE IF EXISTS vetchium.org_application_stages;
DROP TABLE IF EXISTS vetchium.org_applications;
DROP TABLE IF EXISTS vetchium.org_applicants;
DROP TYPE IF EXISTS vetchium.org_application_actor_kind;
DROP TYPE IF EXISTS vetchium.org_application_history_action;
DROP TYPE IF EXISTS vetchium.org_application_stage_status;
DROP TYPE IF EXISTS vetchium.org_application_state;
DROP TYPE IF EXISTS vetchium.org_applicant_kind;
DROP TABLE IF EXISTS vetchium.org_opening_stages;
DROP TABLE IF EXISTS vetchium.org_pipeline_template_stages;
DROP TABLE IF EXISTS vetchium.org_pipeline_templates;
DROP TABLE IF EXISTS vetchium.org_job_owners;
DROP TABLE IF EXISTS vetchium.org_engagement_projections;
DROP VIEW IF EXISTS vetchium.org_engagement_snapshots;
DROP TABLE IF EXISTS vetchium.org_engagements;
DROP TYPE IF EXISTS vetchium.org_engagement_party;
DROP TYPE IF EXISTS vetchium.org_engagement_state;
DROP TABLE IF EXISTS vetchium.org_listings;
DROP TYPE IF EXISTS vetchium.org_listing_state;
DROP TABLE IF EXISTS vetchium.capabilities;
DROP TYPE IF EXISTS vetchium.pipeline_stage_kind;
DROP TABLE IF EXISTS vetchium.idempotency_ledger;
DROP TABLE IF EXISTS vetchium.org_ai_usage_texts;
DROP TABLE IF EXISTS vetchium.org_ai_usage;
DROP TYPE IF EXISTS vetchium.org_ai_failure_reason;
DROP TYPE IF EXISTS vetchium.org_ai_usage_state;
DROP TABLE IF EXISTS vetchium.org_ai_credit_lots;
DROP TYPE IF EXISTS vetchium.org_ai_credit_lot_kind;
DROP TABLE IF EXISTS vetchium.org_ai_operation_policies;
DROP TABLE IF EXISTS vetchium.org_ai_settings;
DROP TABLE IF EXISTS vetchium.org_opening_history;
DROP TABLE IF EXISTS vetchium.org_opening_requests;
DROP TABLE IF EXISTS vetchium.org_opening_team_members;
DROP TABLE IF EXISTS vetchium.org_opening_contents;
DROP TABLE IF EXISTS vetchium.org_openings;
DROP FUNCTION IF EXISTS vetchium.ideal_job_tsquery(text);
DROP FUNCTION IF EXISTS vetchium.opening_search_document(text, text[], text);
DROP TABLE IF EXISTS vetchium.opening_tag_names;
DROP TABLE IF EXISTS vetchium.opening_tags;
DROP FUNCTION IF EXISTS vetchium.check_opening_tag_oids();
DROP TYPE IF EXISTS vetchium.org_opening_actor_kind;
DROP TYPE IF EXISTS vetchium.org_opening_history_action;
DROP TYPE IF EXISTS vetchium.org_opening_request_state;
DROP TYPE IF EXISTS vetchium.org_opening_request_kind;
DROP TYPE IF EXISTS vetchium.org_opening_content_slot;
DROP TYPE IF EXISTS vetchium.org_opening_salary_period;
DROP TYPE IF EXISTS vetchium.org_opening_education;
DROP TYPE IF EXISTS vetchium.org_opening_employment_type;
DROP TYPE IF EXISTS vetchium.org_opening_remote_eligibility;
DROP TYPE IF EXISTS vetchium.org_opening_work_arrangement;
DROP TYPE IF EXISTS vetchium.org_opening_state;
DROP TABLE IF EXISTS vetchium.org_email_outbox;
DROP TABLE IF EXISTS vetchium.org_signup_completions;
DROP TYPE IF EXISTS vetchium.org_signup_completion_state;
DROP TABLE IF EXISTS vetchium.org_signup_requests;
DROP TABLE IF EXISTS vetchium.org_signup_blocked_domains;
DROP TABLE IF EXISTS vetchium.org_password_reset_tokens;
DROP TABLE IF EXISTS vetchium.org_totp_recovery_codes;
DROP TABLE IF EXISTS vetchium.org_totp_enrollments;
DROP TABLE IF EXISTS vetchium.org_login_challenges;
DROP TABLE IF EXISTS vetchium.org_logo_objects;
DROP TYPE IF EXISTS vetchium.org_logo_state;
DROP TYPE IF EXISTS vetchium.org_logo_format;
DROP FUNCTION IF EXISTS vetchium.org_seats_in_use(uuid);
DROP TABLE IF EXISTS vetchium.org_user_invitations;
DROP TABLE IF EXISTS vetchium.org_sessions;
DROP VIEW IF EXISTS vetchium.org_effective_permissions;
DROP TABLE IF EXISTS vetchium.org_user_permissions;
DROP TABLE IF EXISTS vetchium.org_permission_implications;
DROP TABLE IF EXISTS vetchium.org_permission_catalog;
DROP TABLE IF EXISTS vetchium.org_user_totp_credentials;
DROP TABLE IF EXISTS vetchium.org_user_passwords;
DROP TABLE IF EXISTS vetchium.org_terms_acceptances;
DROP TABLE IF EXISTS vetchium.org_users;
DROP TYPE IF EXISTS vetchium.org_user_state;
DROP TABLE IF EXISTS vetchium.org_domains;
DROP TYPE IF EXISTS vetchium.org_domain_state;
DROP TABLE IF EXISTS vetchium.orgs;
DROP TYPE IF EXISTS vetchium.org_state;
DROP TYPE IF EXISTS vetchium.org_billing_interval;
DROP TABLE IF EXISTS vetchium.org_plans;
DROP TABLE IF EXISTS vetchium.federation_shard_event_watermarks;
DROP TABLE IF EXISTS vetchium.federation_event_watermarks;
DROP TABLE IF EXISTS vetchium.federation_inbox;
DROP TABLE IF EXISTS vetchium.federation_outbox_history;
DROP FUNCTION IF EXISTS vetchium.drop_expired_partitions(
    regclass, timestamptz, text
);
DROP FUNCTION IF EXISTS vetchium.ensure_monthly_partitions(regclass, integer);
DROP TABLE IF EXISTS vetchium.federation_outbox;
DROP TABLE IF EXISTS vetchium.federation_command_ledger;
DROP TABLE IF EXISTS vetchium.hub_account_email_changes;
DROP TYPE IF EXISTS vetchium.hub_account_email_change_state;
DROP TABLE IF EXISTS vetchium.federation_operations;
DROP TYPE IF EXISTS vetchium.federation_operation_state;
DROP TABLE IF EXISTS vetchium.hub_email_outbox;
DROP TABLE IF EXISTS vetchium.hub_password_reset_tokens;
DROP TABLE IF EXISTS vetchium.hub_signup_completions;
DROP TYPE IF EXISTS vetchium.hub_signup_completion_state;
DROP TABLE IF EXISTS vetchium.hub_signup_requests;
DROP TABLE IF EXISTS vetchium.hub_totp_recovery_codes;
DROP TABLE IF EXISTS vetchium.hub_totp_enrollments;
DROP TABLE IF EXISTS vetchium.hub_login_challenges;
DROP TABLE IF EXISTS vetchium.hub_email_change_challenges;
DROP TABLE IF EXISTS vetchium.hub_sessions;
DROP TABLE IF EXISTS vetchium.hub_educational_qualifications;
DROP TABLE IF EXISTS vetchium.hub_language_abilities;
DROP TYPE IF EXISTS vetchium.hub_language_ability_kind;
DROP TABLE IF EXISTS vetchium.hub_websites;
DROP TABLE IF EXISTS vetchium.hub_certifications;
DROP TABLE IF EXISTS vetchium.hub_work_experiences;
DROP TABLE IF EXISTS vetchium.hub_professional_email_challenges;
DROP TABLE IF EXISTS vetchium.hub_professional_emails;
DROP TABLE IF EXISTS vetchium.hub_profile_picture_objects;
DROP TYPE IF EXISTS vetchium.hub_profile_picture_state;
DROP TYPE IF EXISTS vetchium.hub_profile_picture_format;
DROP TABLE IF EXISTS vetchium.hub_subscription_expiry_notices;
DROP TYPE IF EXISTS vetchium.hub_subscription_notice_lead;
DROP TABLE IF EXISTS vetchium.admin_email_outbox;
DROP TABLE IF EXISTS vetchium.admin_password_reset_tokens;
DROP TABLE IF EXISTS vetchium.admin_invitations;
DROP TABLE IF EXISTS vetchium.admin_totp_recovery_codes;
DROP TABLE IF EXISTS vetchium.admin_totp_enrollments;
DROP TABLE IF EXISTS vetchium.admin_login_challenges;
DROP TABLE IF EXISTS vetchium.hub_signup_domains;
DROP TYPE IF EXISTS vetchium.hub_signup_domain_state;
DROP VIEW IF EXISTS vetchium.admin_effective_permissions;
DROP TABLE IF EXISTS vetchium.admin_permissions;
DROP TABLE IF EXISTS vetchium.admin_permission_implications;
DROP TABLE IF EXISTS vetchium.admin_permission_catalog;
DROP TABLE IF EXISTS vetchium.admin_sessions;
DROP TABLE IF EXISTS vetchium.admin_users;
DROP TYPE IF EXISTS vetchium.admin_user_state;
DROP TABLE IF EXISTS vetchium.hub_users;
DROP TYPE IF EXISTS vetchium.hub_subscription_source;
DROP TYPE IF EXISTS vetchium.hub_billing_interval;
DROP TABLE IF EXISTS vetchium.hub_plans;
DROP TYPE IF EXISTS vetchium.hub_user_state;
DROP TABLE IF EXISTS vetchium.audit_events;
DROP DOMAIN IF EXISTS vetchium.org_domain;
DROP DOMAIN IF EXISTS vetchium.org_frontend_locale;
DROP DOMAIN IF EXISTS vetchium.admin_frontend_locale;
DROP DOMAIN IF EXISTS vetchium.hub_frontend_locale;
DROP DOMAIN IF EXISTS vetchium.profile_domain;
DROP FUNCTION IF EXISTS vetchium.enforce_hub_profile_entry_limit();
DROP FUNCTION IF EXISTS vetchium.array_is_distinct(text[]);
DROP FUNCTION IF EXISTS vetchium.current_country_shard_id();
DROP FUNCTION IF EXISTS vetchium.use_country_shard(integer);
DROP FUNCTION IF EXISTS vetchium.require_audit();
DROP FUNCTION IF EXISTS vetchium.require_country_shard();
DROP FUNCTION IF EXISTS vetchium.touch_hub_relationship();
DROP FUNCTION IF EXISTS vetchium.mark_transaction_audited();
-- +goose StatementBegin
DO $$
BEGIN
    EXECUTE format('ALTER ROLE vetchium_app IN DATABASE %I RESET idle_in_transaction_session_timeout',
        current_database());
    EXECUTE format('ALTER ROLE vetchium_app IN DATABASE %I RESET lock_timeout',
        current_database());
    EXECUTE format('ALTER ROLE vetchium_app IN DATABASE %I RESET statement_timeout',
        current_database());
END
$$;
-- +goose StatementEnd
