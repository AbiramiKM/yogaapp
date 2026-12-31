# Yoga video content review

Reviewed 30 December 2026. File: `video/yoga.mp4`.

**Status: reference only. Do not ship, upload or commit this file.** Ownership and permission are unconfirmed.

Pose names come from the on-screen captions. Nothing here has been checked by a yoga instructor, and it is not exercise guidance.

## 1. Technical inspection

| Property | Value |
|---|---|
| Container | MP4 (`mp42`) |
| Video codec | H.264, Constrained Baseline, `yuv420p` |
| Resolution | 1920 × 1080 |
| Frame rate | Variable, about 29.6 fps on average (2595 frames; the container declares 120) |
| Duration | 87.58 s |
| Size | 10,595,187 bytes (about 968 kb/s) |
| Audio | None |
| File creation time | 2026-12-30 05:41 UTC |
| SHA-256 | `90e07ca138c8fb0ed8884c85157a1ca0c3b2ddb98cdc0d1dbb68c59d833a3e0f` |

It is a screen recording, not a source file.

| Visible identifier or overlay | When |
|---|---|
| YouTube full-screen notice and player controls | about 0–5 s |
| Video title "Yoga Poses for beginners \| Animation" | start and about 79–87 s |
| "Creative Hart" subscribe animation | about 30–37 s |
| Small creator mark, bottom right | most of the video |
| Player controls, pause and play icons | about 79–87 s |
| Creator's intro or outro animation | about 85–87 s |
| **The recorder's own desktop and browser** | about 84 s and 87 s |

**Privacy:** the frames in the last row show your open windows and browser. Do not share this file as it is.

## 2. Pose sequence

Times are approximate (within about 1 s). "Demo" is the animation after the title card; each includes a short transition.

| # | Caption | Title card | Demo | Demo length | Points to verify |
|---|---|---|---|---|---|
| – | (blank intro) | 0–2 s | – | – | |
| 1 | Tadasana (Mountain) | 2–4 s | 4–9 s | 5 s | **Unverified:** ends with arms overhead, which may be a variation (similar to Urdhva Hastasana) |
| 2 | Vrikshasana (Tree) | 9–11 s | 11–15 s | 4 s | Raised foot appears level with the standing knee; one side only |
| 3 | Adho Mukha Svanasana (Downward Dog) | 15–17 s | 17–23 s | 6 s | Entry from hands and knees |
| 4 | Trikonasana (Triangle) | 23–25 s | 25–31 s | 6 s | One side only |
| 5 | Virabhadrasana I (Warrior I) | 31–32 s | 32–38 s | 6 s | **Unverified:** back heel is raised, which may be a high lunge; one side only |
| 6 | Balasana (Child's Pose) | 38–40 s | 40–46 s | 6 s | Arm movement on the way down |
| 7 | Savasana (caption: "lying down Pose") | 46–48 s | 48–54 s | 6 s | **Unverified:** finishes with knees bent |
| 8 | Bhujangasana (Cobra) | 54–56 s | 56–62 s | 6 s | **Unverified:** entry and arm extension may differ from a beginner cobra |
| 9 | Baddha Konasana (Cobbler's) | 62–64 s | 64–70 s | 6 s | Includes a deep forward fold |
| 10 | Utkatasana (Chair) | 70–72 s | 72–78 s | 6 s | Caption reads "Chair )" |
| – | Outro, player and desktop | 78–88 s | – | – | |

## 3. Proposed beginner groupings

A planning suggestion only. An instructor should choose the poses, order, warm-up, holds, repetitions and duration.

| Exercise entry (slug) | Proposed workout |
|---|---|
| `tadasana` | A. Standing foundations |
| `utkatasana` | A. Standing foundations |
| `virabhadrasana-i` | A. Standing foundations |
| `trikonasana` | A. Standing foundations |
| `vrikshasana` | A. Standing foundations |
| `adho-mukha-svanasana` | B. Floor stretch and unwind |
| `bhujangasana` | B. Floor stretch and unwind |
| `balasana` | B. Floor stretch and unwind |
| `baddha-konasana` | B. Floor stretch and unwind |
| `savasana` | B. Floor stretch and unwind |

Each row is a separate exercise. A workout refers to a specific version of each.

## 4. Copyright and licensing

- **Owner:** appears to be the "Creative Hart" channel. Not confirmed.
- **Licence or permission:** none on record.
- **Public on YouTube** does not mean licensed for reuse.
- Cropping out branding or controls would not change who owns it.
- **To use it:** written permission covering use in the app, plus the original files from the owner. That would be recorded as `licensed` with a rights reference.
- **Alternatives:** record your own (`self_created`), generate your own (`ai_generated`, with the "AI-generated video" label when playback is built), or license other footage.

This repository is public. `video/` is **not** in `.gitignore`, so `git add -A` or `git add .` would publish the file. Stage files by name until that is fixed.

## 5. Why this is not ten exercise videos

- One 88-second compilation; the database expects one video per exercise version, with its own checksum, duration and review.
- Cutting it up is still copying it.
- Each demo is only about 4–6 s, shows one side of asymmetric poses and does not show a full hold or a safe exit.
- No narration or audio.
- Title cards, promotions, player controls and desktop frames are baked in.
- One camera angle, and no easier variations.

## 6. Missing content and instructor review

Needed for **each** of the ten exercises before it can be published:

| Field | Available from the video? |
|---|---|
| Name | Caption only; confirm it |
| Purpose | No |
| Instructions (steps) | No |
| Common mistakes | No |
| Easier modification | No |
| Safety note | No |
| Equipment (`no_equipment`, `chair_or_wall`, `resistance_band`, `light_weights`) | No; a mat appears but is not an option in the list |
| Breathing guidance (optional) | No |
| Demonstration video with source type and rights | No usable one |
| Instructions review and video review, with reviewer IDs (`rev_…`) | No |

Each **workout** also needs a title, description, level, planned minutes and, per step, either a duration or repetitions, plus sets and rest.

The instructor should also decide who these workouts are unsuitable for, how to handle both sides, and resolve the "Unverified" items above. A qualified person should be identified by name in your own records, mapped to each reviewer ID. The app has no reviewer registry.

## 7. Compatibility with the current app

| Area | Current state |
|---|---|
| Schema (`migrations/002_workout_schema.sql`) | Supports ten exercises, versioned, grouped into workouts |
| Video reference | `video_uri` as `media://…`, plus source type, MIME type, duration, SHA-256; rights reference required if licensed |
| Publishing an exercise | Requires all written fields except breathing, **a video**, and both reviews. Text-only exercises cannot be published |
| Publishing a workout | Requires published exercises and positions with no gaps |
| Drafts | May be incomplete, so content can be loaded before videos exist |
| Seed system | **Not implemented.** `cmd/` has only the migration runner |
| Media storage | **No provider chosen.** The API returns no video URL |
| Playback | **Not implemented.** Detail shows "A demonstration video isn't available yet" |
| Sides (left and right) | No field; use separate steps or say so in the instructions |
| Databases | Migration 002 is **not applied** to `day2oga_dev`: the app's database role lacks permission on the existing tables |

Nothing in this review changed the schema, applied a migration or added the video to the app.

## 8. Recommended next task

**Build a seed command that loads exercise and workout content as drafts, with no video.**

- Read a reviewed, version-controlled content file; reject unknown fields.
- Create drafts only. It must not publish or record reviews.
- Be safe to run twice.
- Test against temporary databases only, using clearly fake test fixtures that are never loaded elsewhere.

In parallel, outside the code:

1. Find a qualified instructor to write and review the ten entries.
2. Decide where videos come from.
3. Finish applying Migration 002 locally.

**Decision for you:** publishing currently requires a video. If you want to release written guidance first, that needs a new migration (003); it is not part of the recommended task.
