package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// A seed file holds one category of development content. It deliberately has no
// fields for video, reviews, status or publication, and unknown fields are
// rejected, so seeding can only ever create unreviewed drafts.
type seedFile struct {
	Dataset              string        `json:"dataset"`
	NeedsQualifiedReview bool          `json:"needsQualifiedReview"`
	Category             string        `json:"category"`
	Exercises            []seedExer    `json:"exercises"`
	Workouts             []seedWorkout `json:"workouts"`
}

// seedExer's optional fields stay NULL when left out, for a qualified person to
// write later.
type seedExer struct {
	Slug               string   `json:"slug"`
	Name               string   `json:"name"`
	Purpose            *string  `json:"purpose"`
	Instructions       []string `json:"instructions"`
	BreathingGuidance  *string  `json:"breathingGuidance"`
	CommonMistakes     *string  `json:"commonMistakes"`
	EasierModification *string  `json:"easierModification"`
	SafetyNote         *string  `json:"safetyNote"`
	Equipment          []string `json:"equipment"`
}

type seedWorkout struct {
	Slug           string     `json:"slug"`
	Title          string     `json:"title"`
	Description    string     `json:"description"`
	Level          string     `json:"level"`
	PlannedMinutes int        `json:"plannedMinutes"`
	Steps          []seedStep `json:"steps"`
}

type seedStep struct {
	Exercise        string `json:"exercise"`
	DurationSeconds *int   `json:"durationSeconds"`
	Repetitions     *int   `json:"repetitions"`
	Sets            int    `json:"sets"`
	RestSeconds     *int   `json:"restSeconds"`
}

var (
	// The dev- prefix keeps this dataset from colliding with real content.
	slugPattern = regexp.MustCompile(`^dev(-[a-z0-9]+)+$`)
	categories  = []string{"yoga", "strength"}
	levels      = []string{"beginner", "some_experience", "advanced"}
	equipment   = []string{"no_equipment", "chair_or_wall", "resistance_band", "light_weights"}
)

// loadSeed reads every *.json file in dir and reports all problems at once.
func loadSeed(dir string) ([]seedFile, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no seed files (*.json) in %q", dir)
	}
	var files []seedFile
	var problems []error
	exerciseSlugs, workoutSlugs := map[string]bool{}, map[string]bool{}
	for _, path := range paths {
		report := func(format string, args ...any) {
			problems = append(problems, fmt.Errorf("%s: %s", filepath.Base(path), fmt.Sprintf(format, args...)))
		}
		file, err := decode(path)
		if err != nil {
			report("%v", err)
			continue
		}
		validate(file, exerciseSlugs, workoutSlugs, report)
		files = append(files, file)
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	return files, nil
}

func decode(path string) (seedFile, error) {
	var file seedFile
	data, err := os.ReadFile(path)
	if err != nil {
		return file, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return file, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return file, errors.New("unexpected content after the first JSON value")
	}
	return file, nil
}

// clean matches the schema's rule for stored text.
func clean(text string) bool {
	return text != "" && text == strings.TrimSpace(text) && !strings.Contains(text, "\r")
}

func validate(file seedFile, exerciseSlugs, workoutSlugs map[string]bool, report func(string, ...any)) {
	if file.Dataset != "development" {
		report(`dataset must be "development"`)
	}
	if !file.NeedsQualifiedReview {
		report("needsQualifiedReview must be true")
	}
	if !slices.Contains(categories, file.Category) {
		report("category %q must be one of %v", file.Category, categories)
	}
	if len(file.Exercises) == 0 && len(file.Workouts) == 0 {
		report("has no exercises or workouts")
	}
	checkSlug := func(what, slug string, seen map[string]bool) {
		if !slugPattern.MatchString(slug) {
			report("%s: slug must look like dev-some-name", what)
		} else if seen[slug] {
			report("%s: slug %q is used twice", what, slug)
		}
		seen[slug] = true
	}
	local := map[string]bool{}
	for i, exercise := range file.Exercises {
		what := fmt.Sprintf("exercise %d (%s)", i+1, exercise.Slug)
		checkSlug(what, exercise.Slug, exerciseSlugs)
		local[exercise.Slug] = true
		if !clean(exercise.Name) {
			report("%s: name is required, without outer spaces", what)
		}
		for field, value := range map[string]*string{
			"purpose": exercise.Purpose, "breathingGuidance": exercise.BreathingGuidance,
			"commonMistakes": exercise.CommonMistakes, "easierModification": exercise.EasierModification,
			"safetyNote": exercise.SafetyNote,
		} {
			if value != nil && !clean(*value) {
				report("%s: %s must be left out or be non-blank without outer spaces", what, field)
			}
		}
		if exercise.Instructions != nil && (len(exercise.Instructions) == 0 ||
			slices.ContainsFunc(exercise.Instructions, func(step string) bool { return !clean(step) })) {
			report("%s: instructions must be left out or be non-blank steps", what)
		}
		if exercise.Equipment != nil && !validEquipment(exercise.Equipment) {
			report("%s: equipment must be distinct values from %v, with no_equipment alone", what, equipment)
		}
	}
	for i, workout := range file.Workouts {
		what := fmt.Sprintf("workout %d (%s)", i+1, workout.Slug)
		checkSlug(what, workout.Slug, workoutSlugs)
		if !clean(workout.Title) {
			report("%s: title is required", what)
		}
		if !clean(workout.Description) {
			report("%s: description is required", what)
		}
		if !slices.Contains(levels, workout.Level) {
			report("%s: level must be one of %v", what, levels)
		}
		if workout.PlannedMinutes <= 0 {
			report("%s: plannedMinutes must be above 0", what)
		}
		if len(workout.Steps) == 0 {
			report("%s: at least one step is required", what)
		}
		for j, step := range workout.Steps {
			at := fmt.Sprintf("%s step %d", what, j+1)
			if !local[step.Exercise] {
				report("%s: exercise %q is not defined in this file", at, step.Exercise)
			}
			target := step.DurationSeconds
			if target == nil {
				target = step.Repetitions
			}
			if (step.DurationSeconds == nil) == (step.Repetitions == nil) || *target <= 0 {
				report("%s: give exactly one of durationSeconds or repetitions, above 0", at)
			}
			if step.Sets < 1 {
				report("%s: sets must be at least 1", at)
			}
			if step.RestSeconds == nil || *step.RestSeconds < 0 {
				report("%s: restSeconds is required and cannot be negative", at)
			}
		}
	}
}

func validEquipment(values []string) bool {
	seen := map[string]bool{}
	for _, value := range values {
		if seen[value] || !slices.Contains(equipment, value) {
			return false
		}
		seen[value] = true
	}
	return len(values) > 0 && (!seen["no_equipment"] || len(values) == 1)
}
