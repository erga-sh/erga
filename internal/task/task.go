// Package task models the JSON and Markdown files that describe a task.
package task

import (
	"crypto/rand"
	"fmt"
	"regexp"
	"time"
	"unicode/utf8"
)

// Version is the supported on-disk version of both task JSON formats.
const Version = 1

// Status is the current state of a task.
type Status string

// Supported task statuses.
const (
	Open       Status = "open"
	InProgress Status = "in_progress"
	Blocked    Status = "blocked"
	Done       Status = "done"
	Abandoned  Status = "abandoned"
)

// Task is the metadata in task.json. Timestamps retain their original spelling.
type Task struct {
	Version   int64  `json:"version"`
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    Status `json:"status"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// MarkdownTemplate is the initial content of task.md.
const MarkdownTemplate = "## objective\n\n## acceptance criteria\n\n## constraints\n"

// New creates the initial task.json metadata for a task.
func New(title string) (Task, error) {
	return newTask(title, time.Now(), &taskIDs)
}

func newTask(title string, now time.Time, ids *idGenerator) (Task, error) {
	if title == "" || !utf8.ValidString(title) {
		return Task{}, fmt.Errorf("title: must be non-empty UTF-8")
	}
	id, err := ids.next(now, rand.Reader)
	if err != nil {
		return Task{}, fmt.Errorf("id: %w", err)
	}
	stamp := now.UTC().Format(time.RFC3339Nano)
	return Task{Version: Version, ID: id, Title: title, Status: Open, CreatedAt: stamp, UpdatedAt: stamp}, nil
}

// Parse reads and validates task.json contents.
func Parse(data []byte) (Task, error) {
	var task Task
	if err := decodeObject(data, "", []jsonField{
		{"version", (*jsonInteger)(&task.Version)},
		{"id", &task.ID},
		{"title", &task.Title},
		{"status", &task.Status},
		{"created_at", &task.CreatedAt},
		{"updated_at", &task.UpdatedAt},
	}); err != nil {
		return Task{}, err
	}
	if err := task.Validate(); err != nil {
		return Task{}, err
	}
	task.ID = CanonicalID(task.ID)
	return task, nil
}

// Validate checks the task.json version and fields.
func (t Task) Validate() error {
	if t.Version != Version {
		return fmt.Errorf("version: must be %d", Version)
	}
	if !validID(t.ID) {
		return fmt.Errorf("id: must be t_ followed by a ULID")
	}
	if t.Title == "" || !utf8.ValidString(t.Title) {
		return fmt.Errorf("title: must be non-empty UTF-8")
	}
	switch t.Status {
	case Open, InProgress, Blocked, Done, Abandoned:
	default:
		return fmt.Errorf("status: must be open, in_progress, blocked, done, or abandoned")
	}
	if !validTimestamp(t.CreatedAt) {
		return fmt.Errorf("created_at: must be an RFC 3339 timestamp in UTC")
	}
	if !validTimestamp(t.UpdatedAt) {
		return fmt.Errorf("updated_at: must be an RFC 3339 timestamp in UTC")
	}
	return nil
}

// Marshal validates and returns stable, indented task.json contents.
func (t Task) Marshal() ([]byte, error) {
	if err := t.Validate(); err != nil {
		return nil, err
	}
	t.ID = CanonicalID(t.ID)
	return marshalDocument(t)
}

var timestampPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}[Tt]([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9](\.[0-9]+)?([Zz]|\+00:00)$`)

func validTimestamp(value string) bool {
	if !timestampPattern.MatchString(value) {
		return false
	}
	_, err := time.Parse(time.DateOnly, value[:10])
	return err == nil
}
