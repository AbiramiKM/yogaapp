CREATE TABLE IF NOT EXISTS app_users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email TEXT NOT NULL UNIQUE CHECK (length(email) BETWEEN 3 AND 320),
    display_name TEXT NOT NULL DEFAULT '' CHECK (length(display_name) <= 160),
    avatar_url TEXT CHECK (avatar_url IS NULL OR length(avatar_url) <= 2048),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS oauth_accounts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES app_users(id) ON DELETE CASCADE,
    provider TEXT NOT NULL CHECK (provider IN ('google')),
    provider_subject TEXT NOT NULL CHECK (length(provider_subject) BETWEEN 1 AND 255),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (provider, provider_subject)
);

CREATE INDEX IF NOT EXISTS oauth_accounts_user_id_idx ON oauth_accounts(user_id);

CREATE TABLE IF NOT EXISTS onboarding_profiles (
    user_id UUID PRIMARY KEY REFERENCES app_users(id) ON DELETE CASCADE,
    age_group TEXT NOT NULL CHECK (age_group IN ('minor', 'adult')),
    age_range TEXT,
    height_cm NUMERIC(5, 2),
    weight_kg NUMERIC(5, 2),
    bmi NUMERIC(5, 1),
    primary_goal TEXT NOT NULL CHECK (primary_goal IN (
        'weight_management', 'build_strength', 'flexibility_mobility',
        'balance_coordination', 'general_fitness', 'relaxation_stress_management'
    )),
    additional_goals TEXT[] NOT NULL DEFAULT '{}',
    experience TEXT NOT NULL CHECK (experience IN ('beginner', 'some_experience', 'advanced')),
    preference TEXT NOT NULL CHECK (preference IN ('yoga', 'strength', 'both', 'not_sure')),
    workout_duration TEXT NOT NULL CHECK (workout_duration IN ('10', '15', '20', '30')),
    weekly_availability TEXT CHECK (weekly_availability IS NULL OR weekly_availability IN ('1_2_days', '3_4_days', '5_6_days', 'every_day')),
    equipment TEXT[] NOT NULL CHECK (cardinality(equipment) BETWEEN 1 AND 4),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT onboarding_age_range_valid CHECK (
        (age_group = 'minor' AND age_range IS NULL AND height_cm IS NULL AND weight_kg IS NULL AND bmi IS NULL)
        OR
        (age_group = 'adult' AND age_range IS NOT NULL
            AND age_range IN ('18–24', '25–34', '35–44', '45–54', '55–64', '65+')
            AND height_cm IS NOT NULL AND height_cm BETWEEN 80 AND 250
            AND weight_kg IS NOT NULL AND weight_kg BETWEEN 20 AND 300
            AND bmi IS NOT NULL AND bmi > 0)
    ),
    CONSTRAINT onboarding_measurement_precision CHECK (
        (height_cm IS NULL OR height_cm = round(height_cm, 2))
        AND (weight_kg IS NULL OR weight_kg = round(weight_kg, 2))
    ),
    CONSTRAINT onboarding_equipment_valid CHECK (
        equipment <@ ARRAY['no_equipment', 'chair_or_wall', 'resistance_band', 'light_weights']::TEXT[]
        AND (NOT ('no_equipment' = ANY(equipment)) OR cardinality(equipment) = 1)
    ),
    CONSTRAINT onboarding_additional_goals_valid CHECK (
        additional_goals <@ ARRAY['weight_management', 'build_strength', 'flexibility_mobility',
          'balance_coordination', 'general_fitness', 'relaxation_stress_management']::TEXT[]
        AND NOT (primary_goal = ANY(additional_goals))
    )
);
