-- Workout catalog, versioned exercise content and workout sessions.
--
-- Run this through `go run ./cmd/migrate`, which wraps the whole file in one
-- transaction. It deliberately has no transaction statements of its own, and it
-- fails if any of its objects already exist.

-- ---------------------------------------------------------------------------
-- Tables
-- ---------------------------------------------------------------------------

CREATE TABLE public.workouts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT workouts_slug_unique UNIQUE (slug),
    CONSTRAINT workouts_slug_format CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$')
);

CREATE TABLE public.exercises (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT exercises_slug_unique UNIQUE (slug),
    CONSTRAINT exercises_slug_format CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$')
);

CREATE TABLE public.workout_versions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workout_id UUID NOT NULL REFERENCES public.workouts(id) ON DELETE RESTRICT,
    version INTEGER NOT NULL,
    title TEXT NOT NULL,
    description TEXT NOT NULL,
    category TEXT NOT NULL,
    level TEXT NOT NULL,
    planned_minutes INTEGER NOT NULL,
    step_count INTEGER,
    status TEXT NOT NULL DEFAULT 'draft',
    published_at TIMESTAMPTZ,
    retired_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT workout_versions_version_unique UNIQUE (workout_id, version),
    -- Lets a session reference a version together with its step count.
    CONSTRAINT workout_versions_step_count_key UNIQUE (id, step_count),
    CONSTRAINT workout_versions_version_positive CHECK (version >= 1),
    CONSTRAINT workout_versions_title_present CHECK (title ~ '\S'),
    CONSTRAINT workout_versions_description_present CHECK (description ~ '\S'),
    CONSTRAINT workout_versions_category_valid CHECK (category IN ('yoga', 'strength')),
    CONSTRAINT workout_versions_level_valid CHECK (level IN ('beginner', 'some_experience', 'advanced')),
    CONSTRAINT workout_versions_planned_minutes_positive CHECK (planned_minutes > 0),
    CONSTRAINT workout_versions_step_count_valid CHECK (
        (step_count IS NULL AND status = 'draft') OR (step_count IS NOT NULL AND step_count >= 1)
    ),
    CONSTRAINT workout_versions_status_valid CHECK (status IN ('draft', 'published', 'retired')),
    CONSTRAINT workout_versions_dates_match_status CHECK (
        (status = 'draft' AND published_at IS NULL AND retired_at IS NULL)
        OR (status = 'published' AND published_at IS NOT NULL AND retired_at IS NULL)
        OR (status = 'retired' AND published_at IS NOT NULL AND retired_at IS NOT NULL AND retired_at >= published_at)
    )
);

CREATE TABLE public.exercise_versions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    exercise_id UUID NOT NULL REFERENCES public.exercises(id) ON DELETE RESTRICT,
    version INTEGER NOT NULL,

    -- Written content, covered by the instructions review.
    name TEXT NOT NULL,
    purpose TEXT,
    instructions TEXT[],
    breathing_guidance TEXT,
    common_mistakes TEXT,
    easier_modification TEXT,
    safety_note TEXT,
    equipment TEXT[],

    -- Demonstration video, covered by the video review.
    video_uri TEXT,
    video_source_type TEXT,
    video_rights_reference TEXT,
    video_mime_type TEXT,
    video_duration_ms INTEGER,
    video_checksum TEXT,

    instructions_reviewed_by TEXT,
    instructions_reviewed_at TIMESTAMPTZ,
    instructions_review_fingerprint TEXT,
    -- Set only when an identical version's review is reused.
    instructions_review_source_version_id UUID,
    video_reviewed_by TEXT,
    video_reviewed_at TIMESTAMPTZ,
    video_review_fingerprint TEXT,

    status TEXT NOT NULL DEFAULT 'draft',
    published_at TIMESTAMPTZ,

    -- The video may not be played; written guidance stays available.
    video_withdrawn_at TIMESTAMPTZ,
    video_withdrawal_reason TEXT,
    -- The exercise may not be used; neither guidance nor video is available.
    exercise_withdrawn_at TIMESTAMPTZ,
    exercise_withdrawal_reason TEXT,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT exercise_versions_version_unique UNIQUE (exercise_id, version),
    CONSTRAINT exercise_versions_exercise_key UNIQUE (exercise_id, id),
    -- A review can only be reused within the same exercise.
    CONSTRAINT exercise_versions_review_source_fkey
        FOREIGN KEY (exercise_id, instructions_review_source_version_id)
        REFERENCES public.exercise_versions (exercise_id, id) ON DELETE RESTRICT,
    CONSTRAINT exercise_versions_version_positive CHECK (version >= 1),

    -- Text is stored exactly as it is fingerprinted, so blank values, outer
    -- whitespace and carriage returns are rejected rather than cleaned up.
    CONSTRAINT exercise_versions_name_clean CHECK (name <> '' AND name !~ '^\s|\s$|\r'),
    CONSTRAINT exercise_versions_purpose_clean CHECK (purpose <> '' AND purpose !~ '^\s|\s$|\r'),
    CONSTRAINT exercise_versions_breathing_clean CHECK (breathing_guidance <> '' AND breathing_guidance !~ '^\s|\s$|\r'),
    CONSTRAINT exercise_versions_mistakes_clean CHECK (common_mistakes <> '' AND common_mistakes !~ '^\s|\s$|\r'),
    CONSTRAINT exercise_versions_modification_clean CHECK (easier_modification <> '' AND easier_modification !~ '^\s|\s$|\r'),
    CONSTRAINT exercise_versions_safety_note_clean CHECK (safety_note <> '' AND safety_note !~ '^\s|\s$|\r'),
    CONSTRAINT exercise_versions_rights_clean CHECK (video_rights_reference <> '' AND video_rights_reference !~ '^\s|\s$|\r'),
    -- Individual steps are checked by the review trigger.
    CONSTRAINT exercise_versions_instructions_valid CHECK (
        instructions IS NULL OR (cardinality(instructions) >= 1 AND array_ndims(instructions) = 1)
    ),
    CONSTRAINT exercise_versions_equipment_valid CHECK (
        equipment IS NULL OR (
            cardinality(equipment) BETWEEN 1 AND 4
            AND array_ndims(equipment) = 1
            AND equipment <@ ARRAY['no_equipment', 'chair_or_wall', 'resistance_band', 'light_weights']::TEXT[]
            -- Equal only when no value is repeated.
            AND cardinality(equipment) = ('no_equipment' = ANY(equipment))::INTEGER
                + ('chair_or_wall' = ANY(equipment))::INTEGER
                + ('resistance_band' = ANY(equipment))::INTEGER
                + ('light_weights' = ANY(equipment))::INTEGER
            AND (NOT ('no_equipment' = ANY(equipment)) OR cardinality(equipment) = 1)
        )
    ),

    CONSTRAINT exercise_versions_video_complete CHECK (
        num_nonnulls(video_uri, video_source_type, video_mime_type, video_duration_ms, video_checksum) IN (0, 5)
        AND (video_rights_reference IS NULL OR video_uri IS NOT NULL)
    ),
    CONSTRAINT exercise_versions_video_uri_format CHECK (video_uri ~ '^media://[^\s?#@]+$'),
    CONSTRAINT exercise_versions_video_source_valid CHECK (video_source_type IN ('self_created', 'ai_generated', 'licensed')),
    CONSTRAINT exercise_versions_video_licence_has_rights CHECK (
        video_source_type IS DISTINCT FROM 'licensed' OR video_rights_reference IS NOT NULL
    ),
    CONSTRAINT exercise_versions_video_mime_format CHECK (video_mime_type ~ '^video/[A-Za-z0-9.+-]+$'),
    CONSTRAINT exercise_versions_video_duration_positive CHECK (video_duration_ms > 0),
    CONSTRAINT exercise_versions_video_checksum_format CHECK (video_checksum ~ '^[0-9a-f]{64}$'),

    CONSTRAINT exercise_versions_instructions_review_complete CHECK (
        num_nonnulls(instructions_reviewed_by, instructions_reviewed_at, instructions_review_fingerprint) IN (0, 3)
    ),
    CONSTRAINT exercise_versions_video_review_complete CHECK (
        num_nonnulls(video_reviewed_by, video_reviewed_at, video_review_fingerprint) IN (0, 3)
        AND (video_reviewed_by IS NULL OR video_uri IS NOT NULL)
    ),
    CONSTRAINT exercise_versions_reviewer_format CHECK (
        (instructions_reviewed_by IS NULL OR instructions_reviewed_by ~ '^rev_[a-z0-9]{4,32}$')
        AND (video_reviewed_by IS NULL OR video_reviewed_by ~ '^rev_[a-z0-9]{4,32}$')
    ),
    CONSTRAINT exercise_versions_fingerprint_format CHECK (
        (instructions_review_fingerprint IS NULL OR instructions_review_fingerprint ~ '^v1:[0-9a-f]{64}$')
        AND (video_review_fingerprint IS NULL OR video_review_fingerprint ~ '^v1:[0-9a-f]{64}$')
    ),
    CONSTRAINT exercise_versions_review_source_valid CHECK (
        instructions_review_source_version_id IS NULL
        OR (instructions_reviewed_by IS NOT NULL AND instructions_review_source_version_id <> id)
    ),

    CONSTRAINT exercise_versions_status_valid CHECK (status IN ('draft', 'published')),
    CONSTRAINT exercise_versions_date_matches_status CHECK (
        (status = 'draft' AND published_at IS NULL) OR (status = 'published' AND published_at IS NOT NULL)
    ),
    -- Everything except breathing_guidance and, for unlicensed videos, the
    -- rights reference is needed to publish.
    CONSTRAINT exercise_versions_published_complete CHECK (
        status = 'draft' OR num_nulls(
            purpose, instructions, common_mistakes, easier_modification, safety_note, equipment,
            video_uri, instructions_reviewed_by, video_reviewed_by
        ) = 0
    ),
    CONSTRAINT exercise_versions_reviewed_before_published CHECK (
        published_at IS NULL OR (instructions_reviewed_at <= published_at AND video_reviewed_at <= published_at)
    ),

    CONSTRAINT exercise_versions_video_withdrawal_valid CHECK (
        (video_withdrawn_at IS NULL AND video_withdrawal_reason IS NULL)
        OR (video_withdrawn_at IS NOT NULL AND video_withdrawal_reason IS NOT NULL
            AND video_withdrawal_reason IN ('rights', 'inaccurate', 'technical', 'other')
            AND status = 'published' AND video_withdrawn_at >= published_at)
    ),
    CONSTRAINT exercise_versions_exercise_withdrawal_valid CHECK (
        (exercise_withdrawn_at IS NULL AND exercise_withdrawal_reason IS NULL)
        OR (exercise_withdrawn_at IS NOT NULL AND exercise_withdrawal_reason IS NOT NULL
            AND exercise_withdrawal_reason IN ('unsafe', 'incorrect', 'other')
            AND status = 'published' AND exercise_withdrawn_at >= published_at)
    )
);

CREATE TABLE public.workout_version_exercises (
    workout_version_id UUID NOT NULL REFERENCES public.workout_versions(id) ON DELETE RESTRICT,
    position INTEGER NOT NULL,
    exercise_version_id UUID NOT NULL REFERENCES public.exercise_versions(id) ON DELETE RESTRICT,
    duration_seconds INTEGER,
    repetitions INTEGER,
    sets INTEGER NOT NULL,
    rest_seconds INTEGER NOT NULL,
    PRIMARY KEY (workout_version_id, position),
    CONSTRAINT workout_version_exercises_position_positive CHECK (position >= 1),
    CONSTRAINT workout_version_exercises_one_target CHECK (num_nonnulls(duration_seconds, repetitions) = 1),
    CONSTRAINT workout_version_exercises_target_positive CHECK (coalesce(duration_seconds, repetitions) > 0),
    CONSTRAINT workout_version_exercises_sets_positive CHECK (sets >= 1),
    CONSTRAINT workout_version_exercises_rest_valid CHECK (rest_seconds >= 0)
);

CREATE TABLE public.workout_sessions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES public.app_users(id) ON DELETE CASCADE,
    workout_version_id UUID NOT NULL,
    step_count INTEGER NOT NULL,
    start_request_id UUID NOT NULL,
    status TEXT NOT NULL DEFAULT 'in_progress',
    current_position INTEGER NOT NULL DEFAULT 1,
    revision INTEGER NOT NULL DEFAULT 1,
    started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_activity_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    ended_at TIMESTAMPTZ,
    CONSTRAINT workout_sessions_version_fkey
        FOREIGN KEY (workout_version_id, step_count)
        REFERENCES public.workout_versions (id, step_count) ON DELETE RESTRICT,
    CONSTRAINT workout_sessions_start_request_unique UNIQUE (user_id, start_request_id),
    CONSTRAINT workout_sessions_status_valid CHECK (status IN ('in_progress', 'paused', 'completed', 'abandoned')),
    -- Completed sessions sit one past the last exercise.
    CONSTRAINT workout_sessions_position_valid CHECK (
        (status = 'completed' AND current_position = step_count + 1)
        OR (status <> 'completed' AND current_position BETWEEN 1 AND step_count)
    ),
    CONSTRAINT workout_sessions_revision_positive CHECK (revision >= 1),
    CONSTRAINT sessions_ended_at_matches_status CHECK (
        (status IN ('in_progress', 'paused') AND ended_at IS NULL)
        OR (status IN ('completed', 'abandoned') AND ended_at IS NOT NULL)
    ),
    CONSTRAINT sessions_activity_after_start CHECK (started_at <= last_activity_at),
    CONSTRAINT sessions_end_after_start CHECK (ended_at IS NULL OR ended_at >= started_at)
);

-- ---------------------------------------------------------------------------
-- Indexes
-- ---------------------------------------------------------------------------

CREATE UNIQUE INDEX workout_versions_one_published_idx
    ON public.workout_versions (workout_id) WHERE status = 'published';
CREATE INDEX workout_version_exercises_exercise_idx
    ON public.workout_version_exercises (exercise_version_id);
CREATE UNIQUE INDEX workout_sessions_one_active_idx
    ON public.workout_sessions (user_id) WHERE status IN ('in_progress', 'paused');
CREATE INDEX workout_sessions_history_idx
    ON public.workout_sessions (user_id, ended_at);

-- ---------------------------------------------------------------------------
-- Review fingerprints, format v1
--
-- Values are encoded as N (null), T<utf8 bytes>:<text>, A<items>:<items> or
-- I<integer>. Changing fields, order or encoding requires a new version prefix.
-- ---------------------------------------------------------------------------

CREATE FUNCTION public.fingerprint_encode_text(p_value text) RETURNS text
LANGUAGE sql STABLE CALLED ON NULL INPUT SECURITY INVOKER SET search_path = pg_catalog
AS $$
    SELECT CASE
        WHEN p_value IS NULL THEN 'N'
        ELSE 'T' || octet_length(convert_to(p_value, 'UTF8'))::text || ':' || p_value
    END
$$;

CREATE FUNCTION public.fingerprint_encode_text_array(p_values text[]) RETURNS text
LANGUAGE sql STABLE CALLED ON NULL INPUT SECURITY INVOKER SET search_path = pg_catalog
AS $$
    SELECT CASE
        WHEN p_values IS NULL THEN 'N'
        ELSE 'A' || cardinality(p_values)::text || ':' || coalesce((
            SELECT string_agg(public.fingerprint_encode_text(item), '' ORDER BY item_order)
            FROM unnest(p_values) WITH ORDINALITY AS items(item, item_order)
        ), '')
    END
$$;

CREATE FUNCTION public.fingerprint_encode_integer(p_value integer) RETURNS text
LANGUAGE sql STABLE CALLED ON NULL INPUT SECURITY INVOKER SET search_path = pg_catalog
AS $$
    SELECT CASE WHEN p_value IS NULL THEN 'N' ELSE 'I' || p_value::text END
$$;

CREATE FUNCTION public.fingerprint_digest(p_canonical text) RETURNS text
LANGUAGE sql STABLE CALLED ON NULL INPUT SECURITY INVOKER SET search_path = pg_catalog
AS $$
    SELECT 'v1:' || encode(sha256(convert_to(p_canonical, 'UTF8')), 'hex')
$$;

CREATE FUNCTION public.exercise_instructions_canonical(
    p_name text,
    p_purpose text,
    p_instructions text[],
    p_breathing_guidance text,
    p_common_mistakes text,
    p_easier_modification text,
    p_safety_note text,
    p_equipment text[]
) RETURNS text
LANGUAGE sql STABLE CALLED ON NULL INPUT SECURITY INVOKER SET search_path = pg_catalog
AS $$
    SELECT 'dayoga:exercise-instructions:v1' || chr(10)
        || 'name=' || public.fingerprint_encode_text(p_name) || chr(10)
        || 'purpose=' || public.fingerprint_encode_text(p_purpose) || chr(10)
        || 'instructions=' || public.fingerprint_encode_text_array(p_instructions) || chr(10)
        || 'breathing_guidance=' || public.fingerprint_encode_text(p_breathing_guidance) || chr(10)
        || 'common_mistakes=' || public.fingerprint_encode_text(p_common_mistakes) || chr(10)
        || 'easier_modification=' || public.fingerprint_encode_text(p_easier_modification) || chr(10)
        || 'safety_note=' || public.fingerprint_encode_text(p_safety_note) || chr(10)
        || 'equipment=' || public.fingerprint_encode_text_array(p_equipment) || chr(10)
$$;

CREATE FUNCTION public.exercise_video_canonical(
    p_instructions_fingerprint text,
    p_video_uri text,
    p_video_source_type text,
    p_video_rights_reference text,
    p_video_mime_type text,
    p_video_duration_ms integer,
    p_video_checksum text
) RETURNS text
LANGUAGE sql STABLE CALLED ON NULL INPUT SECURITY INVOKER SET search_path = pg_catalog
AS $$
    SELECT 'dayoga:exercise-video:v1' || chr(10)
        || 'instructions_fingerprint=' || public.fingerprint_encode_text(p_instructions_fingerprint) || chr(10)
        || 'video_uri=' || public.fingerprint_encode_text(p_video_uri) || chr(10)
        || 'video_source_type=' || public.fingerprint_encode_text(p_video_source_type) || chr(10)
        || 'video_rights_reference=' || public.fingerprint_encode_text(p_video_rights_reference) || chr(10)
        || 'video_mime_type=' || public.fingerprint_encode_text(p_video_mime_type) || chr(10)
        || 'video_duration_ms=' || public.fingerprint_encode_integer(p_video_duration_ms) || chr(10)
        || 'video_checksum=' || public.fingerprint_encode_text(p_video_checksum) || chr(10)
$$;

CREATE FUNCTION public.exercise_version_instructions_fingerprint(p_version public.exercise_versions) RETURNS text
LANGUAGE sql STABLE CALLED ON NULL INPUT SECURITY INVOKER SET search_path = pg_catalog
AS $$
    SELECT public.fingerprint_digest(public.exercise_instructions_canonical(
        p_version.name, p_version.purpose, p_version.instructions, p_version.breathing_guidance,
        p_version.common_mistakes, p_version.easier_modification, p_version.safety_note, p_version.equipment
    ))
$$;

-- NULL when the version has no video.
CREATE FUNCTION public.exercise_version_video_fingerprint(p_version public.exercise_versions) RETURNS text
LANGUAGE sql STABLE CALLED ON NULL INPUT SECURITY INVOKER SET search_path = pg_catalog
AS $$
    SELECT CASE WHEN p_version.video_uri IS NOT NULL THEN
        public.fingerprint_digest(public.exercise_video_canonical(
            public.exercise_version_instructions_fingerprint(p_version),
            p_version.video_uri, p_version.video_source_type, p_version.video_rights_reference,
            p_version.video_mime_type, p_version.video_duration_ms, p_version.video_checksum
        ))
    END
$$;

-- ---------------------------------------------------------------------------
-- Content lock
--
-- Content reads and session starts share this transaction lock; publishing,
-- retiring and withdrawing take it exclusively. Take it before reading content.
-- ---------------------------------------------------------------------------

CREATE FUNCTION public.lock_workout_content(p_exclusive boolean) RETURNS void
LANGUAGE plpgsql VOLATILE SET search_path = pg_catalog
AS $$
BEGIN
    -- Stricter levels keep a snapshot from before the lock was granted, so they
    -- could miss a withdrawal that committed while waiting.
    IF current_setting('transaction_isolation') NOT IN ('read committed', 'read uncommitted') THEN
        RAISE EXCEPTION 'workout content must be accessed at READ COMMITTED isolation'
            USING ERRCODE = 'invalid_transaction_state';
    END IF;
    IF p_exclusive THEN
        PERFORM pg_advisory_xact_lock(4206002);
    ELSE
        PERFORM pg_advisory_xact_lock_shared(4206002);
    END IF;
END
$$;

-- ---------------------------------------------------------------------------
-- Exercise versions
-- ---------------------------------------------------------------------------

CREATE FUNCTION public.assert_instructions_review(p_version public.exercise_versions) RETURNS void
LANGUAGE plpgsql STABLE SET search_path = pg_catalog
AS $$
DECLARE
    v_source public.exercise_versions;
BEGIN
    IF p_version.instructions_review_fingerprint
        IS DISTINCT FROM public.exercise_version_instructions_fingerprint(p_version) THEN
        RAISE EXCEPTION 'instructions review does not match the current content' USING ERRCODE = 'check_violation';
    END IF;
    IF p_version.instructions_reviewed_at > clock_timestamp() THEN
        RAISE EXCEPTION 'instructions review date is in the future' USING ERRCODE = 'check_violation';
    END IF;
    IF EXISTS (
        SELECT 1 FROM public.exercise_versions v
        WHERE v.exercise_id = p_version.exercise_id
            AND v.exercise_withdrawn_at >= p_version.instructions_reviewed_at
    ) THEN
        RAISE EXCEPTION 'instructions review predates an exercise withdrawal' USING ERRCODE = 'check_violation';
    END IF;

    IF p_version.instructions_review_source_version_id IS NULL THEN
        IF EXISTS (
            SELECT 1 FROM public.exercise_versions v
            WHERE v.exercise_id = p_version.exercise_id AND v.id <> p_version.id
                AND v.instructions_reviewed_by = p_version.instructions_reviewed_by
                AND v.instructions_reviewed_at = p_version.instructions_reviewed_at
                AND v.instructions_review_fingerprint = p_version.instructions_review_fingerprint
        ) THEN
            RAISE EXCEPTION 'reused instructions review must name its source version' USING ERRCODE = 'check_violation';
        END IF;
        RETURN;
    END IF;

    SELECT * INTO v_source FROM public.exercise_versions v
    WHERE v.id = p_version.instructions_review_source_version_id AND v.exercise_id = p_version.exercise_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'review source must be a version of the same exercise' USING ERRCODE = 'foreign_key_violation';
    END IF;
    IF v_source.status <> 'published' THEN
        RAISE EXCEPTION 'review source must be published' USING ERRCODE = 'check_violation';
    END IF;
    IF v_source.instructions_review_source_version_id IS NOT NULL THEN
        RAISE EXCEPTION 'review source must hold the original review' USING ERRCODE = 'check_violation';
    END IF;
    IF (v_source.instructions_reviewed_by, v_source.instructions_reviewed_at, v_source.instructions_review_fingerprint)
        IS DISTINCT FROM
        (p_version.instructions_reviewed_by, p_version.instructions_reviewed_at, p_version.instructions_review_fingerprint) THEN
        RAISE EXCEPTION 'reused review must keep the original reviewer, date and fingerprint' USING ERRCODE = 'check_violation';
    END IF;
END
$$;

CREATE FUNCTION public.assert_video_review(p_version public.exercise_versions) RETURNS void
LANGUAGE plpgsql STABLE SET search_path = pg_catalog
AS $$
BEGIN
    IF p_version.video_review_fingerprint
        IS DISTINCT FROM public.exercise_version_video_fingerprint(p_version) THEN
        RAISE EXCEPTION 'video review does not match the current content' USING ERRCODE = 'check_violation';
    END IF;
    IF p_version.video_reviewed_at > clock_timestamp() THEN
        RAISE EXCEPTION 'video review date is in the future' USING ERRCODE = 'check_violation';
    END IF;
    IF EXISTS (
        SELECT 1 FROM public.exercise_versions v
        WHERE v.exercise_id = p_version.exercise_id AND v.id <> p_version.id AND v.status = 'published'
            AND greatest(v.video_reviewed_at, v.video_withdrawn_at, v.exercise_withdrawn_at) >= p_version.video_reviewed_at
    ) THEN
        RAISE EXCEPTION 'video needs a fresh review for this version' USING ERRCODE = 'check_violation';
    END IF;
END
$$;

-- Keeps identities fixed and published rows frozen, apart from withdrawals.
CREATE FUNCTION public.protect_exercise_version() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog
AS $$
DECLARE
    v_allowed public.exercise_versions;
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.status <> 'draft' THEN
            RAISE EXCEPTION 'exercise versions must start as drafts' USING ERRCODE = 'check_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF TG_OP = 'DELETE' THEN
        IF OLD.status <> 'draft' THEN
            RAISE EXCEPTION 'published exercise versions cannot be deleted' USING ERRCODE = 'check_violation';
        END IF;
        RETURN OLD;
    END IF;

    IF (NEW.id, NEW.exercise_id, NEW.version) IS DISTINCT FROM (OLD.id, OLD.exercise_id, OLD.version) THEN
        RAISE EXCEPTION 'exercise version identity cannot change' USING ERRCODE = 'check_violation';
    END IF;
    IF OLD.status = 'draft' THEN
        RETURN NEW;
    END IF;

    v_allowed := OLD;
    v_allowed.video_withdrawn_at := NEW.video_withdrawn_at;
    v_allowed.video_withdrawal_reason := NEW.video_withdrawal_reason;
    v_allowed.exercise_withdrawn_at := NEW.exercise_withdrawn_at;
    v_allowed.exercise_withdrawal_reason := NEW.exercise_withdrawal_reason;
    IF NEW IS DISTINCT FROM v_allowed THEN
        RAISE EXCEPTION 'published exercise versions cannot be edited' USING ERRCODE = 'check_violation';
    END IF;
    IF (OLD.video_withdrawn_at IS NOT NULL
            AND (NEW.video_withdrawn_at, NEW.video_withdrawal_reason)
                IS DISTINCT FROM (OLD.video_withdrawn_at, OLD.video_withdrawal_reason))
        OR (OLD.exercise_withdrawn_at IS NOT NULL
            AND (NEW.exercise_withdrawn_at, NEW.exercise_withdrawal_reason)
                IS DISTINCT FROM (OLD.exercise_withdrawn_at, OLD.exercise_withdrawal_reason)) THEN
        RAISE EXCEPTION 'withdrawals cannot be changed or undone' USING ERRCODE = 'check_violation';
    END IF;
    -- withdraw_video names the one row it is updating for the length of its update.
    IF (NEW.video_withdrawn_at, NEW.video_withdrawal_reason)
            IS DISTINCT FROM (OLD.video_withdrawn_at, OLD.video_withdrawal_reason)
        AND current_setting('dayoga.video_withdrawal', true) IS DISTINCT FROM OLD.id::text THEN
        RAISE EXCEPTION 'videos can only be withdrawn through withdraw_video' USING ERRCODE = 'check_violation';
    END IF;
    IF NEW IS DISTINCT FROM OLD THEN
        PERFORM public.lock_workout_content(true);
        IF greatest(NEW.video_withdrawn_at, NEW.exercise_withdrawn_at) > clock_timestamp() THEN
            RAISE EXCEPTION 'withdrawal date is in the future' USING ERRCODE = 'check_violation';
        END IF;
    END IF;
    RETURN NEW;
END
$$;

-- Clears reviews when the content they cover changes, and validates new ones.
CREATE FUNCTION public.guard_exercise_reviews() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog
AS $$
DECLARE
    v_instructions_changed boolean;
    v_video_changed boolean;
    v_instructions_recorded boolean;
    v_video_recorded boolean;
BEGIN
    IF EXISTS (
        SELECT 1 FROM unnest(NEW.instructions) AS steps(step)
        WHERE step IS NULL OR step = '' OR step ~ '^\s|\s$|\r'
    ) THEN
        RAISE EXCEPTION 'instruction steps must be non-blank without outer whitespace' USING ERRCODE = 'check_violation';
    END IF;

    IF TG_OP = 'INSERT' THEN
        IF num_nonnulls(
            NEW.instructions_reviewed_by, NEW.instructions_reviewed_at, NEW.instructions_review_fingerprint,
            NEW.instructions_review_source_version_id,
            NEW.video_reviewed_by, NEW.video_reviewed_at, NEW.video_review_fingerprint
        ) > 0 THEN
            RAISE EXCEPTION 'reviews must be recorded after the draft is saved' USING ERRCODE = 'check_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.status <> 'draft' THEN
        RETURN NEW;
    END IF;

    v_instructions_changed := public.exercise_version_instructions_fingerprint(NEW)
        IS DISTINCT FROM public.exercise_version_instructions_fingerprint(OLD);
    v_video_changed := public.exercise_version_video_fingerprint(NEW)
        IS DISTINCT FROM public.exercise_version_video_fingerprint(OLD);
    v_instructions_recorded := num_nonnulls(
            NEW.instructions_reviewed_by, NEW.instructions_reviewed_at,
            NEW.instructions_review_fingerprint, NEW.instructions_review_source_version_id) > 0
        AND (NEW.instructions_reviewed_by, NEW.instructions_reviewed_at,
             NEW.instructions_review_fingerprint, NEW.instructions_review_source_version_id)
            IS DISTINCT FROM
            (OLD.instructions_reviewed_by, OLD.instructions_reviewed_at,
             OLD.instructions_review_fingerprint, OLD.instructions_review_source_version_id);
    v_video_recorded := num_nonnulls(NEW.video_reviewed_by, NEW.video_reviewed_at, NEW.video_review_fingerprint) > 0
        AND (NEW.video_reviewed_by, NEW.video_reviewed_at, NEW.video_review_fingerprint)
            IS DISTINCT FROM (OLD.video_reviewed_by, OLD.video_reviewed_at, OLD.video_review_fingerprint);

    IF (v_instructions_changed OR v_video_changed) AND (v_instructions_recorded OR v_video_recorded) THEN
        RAISE EXCEPTION 'content and reviews cannot change in the same update' USING ERRCODE = 'check_violation';
    END IF;

    IF v_instructions_changed THEN
        NEW.instructions_reviewed_by := NULL;
        NEW.instructions_reviewed_at := NULL;
        NEW.instructions_review_fingerprint := NULL;
        NEW.instructions_review_source_version_id := NULL;
    END IF;
    IF v_instructions_changed OR v_video_changed THEN
        NEW.video_reviewed_by := NULL;
        NEW.video_reviewed_at := NULL;
        NEW.video_review_fingerprint := NULL;
    END IF;

    IF v_instructions_recorded THEN
        PERFORM public.assert_instructions_review(NEW);
    END IF;
    IF v_video_recorded THEN
        PERFORM public.assert_video_review(NEW);
    END IF;
    RETURN NEW;
END
$$;

-- Repeats every review check at publication, independently of the guard above.
CREATE FUNCTION public.check_exercise_publication() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog
AS $$
DECLARE
    v_allowed public.exercise_versions;
BEGIN
    PERFORM public.lock_workout_content(true);
    v_allowed := OLD;
    v_allowed.status := NEW.status;
    v_allowed.published_at := NEW.published_at;
    IF NEW IS DISTINCT FROM v_allowed THEN
        RAISE EXCEPTION 'publishing cannot change exercise content or reviews' USING ERRCODE = 'check_violation';
    END IF;
    IF NEW.instructions_reviewed_by IS NULL OR NEW.video_reviewed_by IS NULL THEN
        RAISE EXCEPTION 'publishing requires instructions and video reviews' USING ERRCODE = 'check_violation';
    END IF;
    PERFORM public.assert_instructions_review(NEW);
    PERFORM public.assert_video_review(NEW);
    -- A withdrawal cannot predate publication, so a future date would block it.
    IF NEW.published_at > clock_timestamp() THEN
        RAISE EXCEPTION 'publication date is in the future' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END
$$;

-- An exercise is withdrawn as a whole: no published version may be left out.
CREATE FUNCTION public.check_exercise_withdrawal_complete() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog
AS $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM new_rows n
        JOIN old_rows o ON o.id = n.id
        JOIN public.exercise_versions v ON v.exercise_id = n.exercise_id
        WHERE o.exercise_withdrawn_at IS NULL AND n.exercise_withdrawn_at IS NOT NULL
            AND v.status = 'published' AND v.exercise_withdrawn_at IS NULL
    ) THEN
        RAISE EXCEPTION 'every published version of the exercise must be withdrawn together' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NULL;
END
$$;

-- Returns how many versions were withdrawn; 0 means they already all were.
CREATE FUNCTION public.withdraw_exercise(p_exercise_id uuid, p_reason text) RETURNS integer
LANGUAGE plpgsql VOLATILE SET search_path = pg_catalog
AS $$
DECLARE
    v_withdrawn_at timestamptz;
    v_count integer;
BEGIN
    PERFORM public.lock_workout_content(true);
    IF NOT EXISTS (
        SELECT 1 FROM public.exercise_versions v WHERE v.exercise_id = p_exercise_id AND v.status = 'published'
    ) THEN
        RAISE EXCEPTION 'exercise has no published versions to withdraw' USING ERRCODE = 'no_data_found';
    END IF;
    v_withdrawn_at := clock_timestamp();
    UPDATE public.exercise_versions v
    SET exercise_withdrawn_at = v_withdrawn_at, exercise_withdrawal_reason = p_reason
    WHERE v.exercise_id = p_exercise_id AND v.status = 'published' AND v.exercise_withdrawn_at IS NULL;
    GET DIAGNOSTICS v_count = ROW_COUNT;
    RETURN v_count;
END
$$;

-- The only way to withdraw a video. Returns 0 if it was already withdrawn.
CREATE FUNCTION public.withdraw_video(p_exercise_version_id uuid, p_reason text) RETURNS integer
LANGUAGE plpgsql VOLATILE SET search_path = pg_catalog
AS $$
DECLARE
    v_count integer;
BEGIN
    PERFORM public.lock_workout_content(true);
    IF NOT EXISTS (
        SELECT 1 FROM public.exercise_versions v WHERE v.id = p_exercise_version_id AND v.status = 'published'
    ) THEN
        RAISE EXCEPTION 'no published exercise version to withdraw the video from' USING ERRCODE = 'no_data_found';
    END IF;
    PERFORM set_config('dayoga.video_withdrawal', p_exercise_version_id::text, true);
    UPDATE public.exercise_versions v
    SET video_withdrawn_at = clock_timestamp(), video_withdrawal_reason = p_reason
    WHERE v.id = p_exercise_version_id AND v.video_withdrawn_at IS NULL;
    GET DIAGNOSTICS v_count = ROW_COUNT;
    PERFORM set_config('dayoga.video_withdrawal', '', true);
    RETURN v_count;
END
$$;

-- Takes the content lock before an update locks any row. Locking a row first and
-- then waiting for the content lock could deadlock with a withdrawal function.
CREATE FUNCTION public.lock_content_before_withdrawal() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog
AS $$
BEGIN
    PERFORM public.lock_workout_content(true);
    RETURN NULL;
END
$$;

CREATE TRIGGER exercise_versions_withdrawal_lock
    BEFORE UPDATE OF video_withdrawn_at, video_withdrawal_reason, exercise_withdrawn_at, exercise_withdrawal_reason
    ON public.exercise_versions
    FOR EACH STATEMENT EXECUTE FUNCTION public.lock_content_before_withdrawal();

-- Same-event triggers fire in name order, so the letters matter.
CREATE TRIGGER exercise_versions_a_protect
    BEFORE INSERT OR UPDATE OR DELETE ON public.exercise_versions
    FOR EACH ROW EXECUTE FUNCTION public.protect_exercise_version();
CREATE TRIGGER exercise_versions_b_reviews
    BEFORE INSERT OR UPDATE ON public.exercise_versions
    FOR EACH ROW EXECUTE FUNCTION public.guard_exercise_reviews();
CREATE TRIGGER exercise_versions_c_publish
    BEFORE UPDATE ON public.exercise_versions
    FOR EACH ROW WHEN (OLD.status = 'draft' AND NEW.status = 'published')
    EXECUTE FUNCTION public.check_exercise_publication();
CREATE TRIGGER exercise_versions_d_withdrawal
    AFTER UPDATE ON public.exercise_versions
    REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows
    FOR EACH STATEMENT EXECUTE FUNCTION public.check_exercise_withdrawal_complete();

-- ---------------------------------------------------------------------------
-- Workout versions
-- ---------------------------------------------------------------------------

CREATE FUNCTION public.guard_workout_version() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog
AS $$
DECLARE
    v_allowed public.workout_versions;
    v_count integer;
    v_first integer;
    v_last integer;
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.status <> 'draft' THEN
            RAISE EXCEPTION 'workout versions must start as drafts' USING ERRCODE = 'check_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF TG_OP = 'DELETE' THEN
        IF OLD.status <> 'draft' THEN
            RAISE EXCEPTION 'published workout versions cannot be deleted' USING ERRCODE = 'check_violation';
        END IF;
        RETURN OLD;
    END IF;

    IF (NEW.id, NEW.workout_id, NEW.version) IS DISTINCT FROM (OLD.id, OLD.workout_id, OLD.version) THEN
        RAISE EXCEPTION 'workout version identity cannot change' USING ERRCODE = 'check_violation';
    END IF;

    IF OLD.status = 'draft' THEN
        IF NEW.status = 'draft' THEN
            RETURN NEW;
        END IF;
        IF NEW.status <> 'published' THEN
            RAISE EXCEPTION 'draft workout versions can only be published' USING ERRCODE = 'check_violation';
        END IF;
        PERFORM public.lock_workout_content(true);
        SELECT count(*), min(e.position), max(e.position) INTO v_count, v_first, v_last
        FROM public.workout_version_exercises e WHERE e.workout_version_id = NEW.id;
        -- Positions are unique, so these three together rule out gaps.
        IF v_count = 0 OR v_first <> 1 OR v_last <> v_count OR NEW.step_count IS DISTINCT FROM v_count THEN
            RAISE EXCEPTION 'workout positions must run from 1 to step_count without gaps' USING ERRCODE = 'check_violation';
        END IF;
        IF EXISTS (
            SELECT 1 FROM public.workout_version_exercises e
            JOIN public.exercise_versions v ON v.id = e.exercise_version_id
            WHERE e.workout_version_id = NEW.id
                AND (v.status <> 'published' OR v.video_withdrawn_at IS NOT NULL OR v.exercise_withdrawn_at IS NOT NULL)
        ) THEN
            RAISE EXCEPTION 'workout contains an unpublished or withdrawn exercise' USING ERRCODE = 'check_violation';
        END IF;
        IF NEW.published_at > clock_timestamp() THEN
            RAISE EXCEPTION 'publication date is in the future' USING ERRCODE = 'check_violation';
        END IF;
        RETURN NEW;
    END IF;

    v_allowed := OLD;
    IF OLD.status = 'published' AND NEW.status = 'retired' THEN
        PERFORM public.lock_workout_content(true);
        v_allowed.status := NEW.status;
        v_allowed.retired_at := NEW.retired_at;
    END IF;
    IF NEW IS DISTINCT FROM v_allowed THEN
        RAISE EXCEPTION 'published workout versions can only be retired' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER workout_versions_guard
    BEFORE INSERT OR UPDATE OR DELETE ON public.workout_versions
    FOR EACH ROW EXECUTE FUNCTION public.guard_workout_version();

CREATE FUNCTION public.guard_workout_exercise_list() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog
AS $$
DECLARE
    v_status text;
BEGIN
    -- The row locks make a concurrent publish wait for this change, or this
    -- change wait for the publish and then be rejected.
    IF TG_OP <> 'INSERT' THEN
        SELECT w.status INTO v_status FROM public.workout_versions w WHERE w.id = OLD.workout_version_id FOR SHARE;
        IF v_status <> 'draft' THEN
            RAISE EXCEPTION 'exercise list can only change while the workout is a draft' USING ERRCODE = 'check_violation';
        END IF;
    END IF;
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    SELECT w.status INTO v_status FROM public.workout_versions w WHERE w.id = NEW.workout_version_id FOR SHARE;
    IF v_status <> 'draft' THEN
        RAISE EXCEPTION 'exercise list can only change while the workout is a draft' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER workout_version_exercises_guard
    BEFORE INSERT OR UPDATE OR DELETE ON public.workout_version_exercises
    FOR EACH ROW EXECUTE FUNCTION public.guard_workout_exercise_list();

-- ---------------------------------------------------------------------------
-- Workout sessions
-- ---------------------------------------------------------------------------

CREATE FUNCTION public.guard_workout_session_start() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog
AS $$
DECLARE
    v_status text;
BEGIN
    IF NEW.status <> 'in_progress' OR NEW.current_position <> 1 OR NEW.revision <> 1 THEN
        RAISE EXCEPTION 'sessions must start in progress at the first exercise' USING ERRCODE = 'check_violation';
    END IF;
    PERFORM public.lock_workout_content(false);
    SELECT w.status INTO v_status FROM public.workout_versions w WHERE w.id = NEW.workout_version_id;
    -- An unknown version is left to the foreign key.
    IF v_status <> 'published' THEN
        RAISE EXCEPTION 'sessions can only start from a published workout version' USING ERRCODE = 'check_violation';
    END IF;
    IF EXISTS (
        SELECT 1 FROM public.workout_version_exercises e
        JOIN public.exercise_versions v ON v.id = e.exercise_version_id
        WHERE e.workout_version_id = NEW.workout_version_id
            AND (v.video_withdrawn_at IS NOT NULL OR v.exercise_withdrawn_at IS NOT NULL)
    ) THEN
        RAISE EXCEPTION 'workout contains withdrawn content' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END
$$;

CREATE FUNCTION public.guard_workout_session_update() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog
AS $$
BEGIN
    IF OLD.status IN ('completed', 'abandoned') THEN
        RAISE EXCEPTION 'finished sessions cannot change' USING ERRCODE = 'check_violation';
    END IF;
    IF (NEW.id, NEW.user_id, NEW.workout_version_id, NEW.step_count, NEW.start_request_id, NEW.started_at)
        IS DISTINCT FROM
        (OLD.id, OLD.user_id, OLD.workout_version_id, OLD.step_count, OLD.start_request_id, OLD.started_at) THEN
        RAISE EXCEPTION 'session identity cannot change' USING ERRCODE = 'check_violation';
    END IF;
    IF NEW.revision <> OLD.revision + 1 THEN
        RAISE EXCEPTION 'session revision must increase by one' USING ERRCODE = 'check_violation';
    END IF;
    IF NEW.last_activity_at < OLD.last_activity_at THEN
        RAISE EXCEPTION 'session activity cannot move backward' USING ERRCODE = 'check_violation';
    END IF;

    IF NEW.status = 'completed' THEN
        IF OLD.status <> 'in_progress' THEN
            RAISE EXCEPTION 'sessions can only be completed while in progress' USING ERRCODE = 'check_violation';
        END IF;
        IF OLD.current_position <> OLD.step_count THEN
            RAISE EXCEPTION 'sessions can only be completed from the last exercise' USING ERRCODE = 'check_violation';
        END IF;
    ELSIF NEW.current_position = OLD.current_position + 1 THEN
        IF OLD.status <> 'in_progress' OR NEW.status <> 'in_progress' THEN
            RAISE EXCEPTION 'sessions can only advance while in progress' USING ERRCODE = 'check_violation';
        END IF;
    ELSIF NEW.current_position <> OLD.current_position THEN
        RAISE EXCEPTION 'sessions can only advance one exercise at a time' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER workout_sessions_start_guard
    BEFORE INSERT ON public.workout_sessions
    FOR EACH ROW EXECUTE FUNCTION public.guard_workout_session_start();
CREATE TRIGGER workout_sessions_update_guard
    BEFORE UPDATE ON public.workout_sessions
    FOR EACH ROW EXECUTE FUNCTION public.guard_workout_session_update();

-- ---------------------------------------------------------------------------
-- Adult self-attestation, kept last so a direct rerun fails on the tables above
-- ---------------------------------------------------------------------------

ALTER TABLE public.onboarding_profiles
    ADD COLUMN adult_confirmed_at TIMESTAMPTZ,
    ADD CONSTRAINT onboarding_adult_confirmation_valid CHECK (adult_confirmed_at IS NULL OR age_group = 'adult');
