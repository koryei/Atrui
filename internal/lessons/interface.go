// Package lessons is a project's memory of what went wrong before.
//
// When a task fails, Atrui writes down what happened, in plain words, in the
// project's own folder (.atrui/lessons.jsonl). When the same kind of trouble
// has been solved (a rescue found the obstacle, or a later try passed), the
// answer is written next to it. The most relevant few are then shown to the
// planner and to every agent working on a related task, so the same mistake
// is not paid for twice.
//
// Nothing here calls a model: lessons are plain text, matched by shared words.
package lessons

import "time"

const (
	// FileName is where a project's lessons live, inside the project folder.
	FileName = ".atrui/lessons.jsonl"
	// MaxLessons is how many a project keeps; the least useful are dropped.
	MaxLessons = 100
	// MaxSectionBytes is the most text shown to an agent, so lessons never
	// crowd out the task itself.
	MaxSectionBytes = 1024
)

// Lesson is one thing learned about a project.
type Lesson struct {
	// ID is short and stable, for `atrui lessons forget <id>`.
	ID string `json:"id"`
	// Kind is the failure kind (for example "test_repeat" or "env_error").
	Kind string `json:"kind"`
	// Signature is what makes two failures the same failure. Lessons with the
	// same signature are merged and counted.
	Signature string `json:"signature"`
	// Task is the title of the task that met the trouble.
	Task string `json:"task"`
	// What happened, in a sentence a non-developer can follow.
	What string `json:"what"`
	// Fix is what helped, or empty while nothing has.
	Fix string `json:"fix,omitempty"`
	// CostUSD is the money the trouble has cost so far.
	CostUSD float64 `json:"cost_usd"`
	// Seen counts how many times this failure happened.
	Seen  int       `json:"seen"`
	First time.Time `json:"first"`
	Last  time.Time `json:"last"`
}

// Store reads and writes one project's lessons. It is safe for use from
// several goroutines.
type Store interface {
	// Record adds a lesson, or, when one with the same Signature exists, counts
	// another sighting, adds its cost and keeps any Fix already known.
	Record(Lesson) error
	// Resolve writes what helped next to the lesson with this signature. It
	// does nothing when there is no such lesson.
	Resolve(signature, fix string) error
	// List returns every lesson, most recently seen first.
	List() ([]Lesson, error)
	// Relevant returns the lessons that share words with text, best first,
	// that fit in maxBytes once written out by Section.
	Relevant(text string, maxBytes int) ([]Lesson, error)
	// Forget removes one lesson by id. It reports whether one was removed.
	Forget(id string) (bool, error)
}

// Open returns the store for the project in dir. Nothing is created until the
// first lesson is recorded.
func Open(dir string) Store { return open(dir) }

// Section writes lessons as text for an agent's instructions. It is empty when
// there are none, and the same lessons always give the same text.
func Section(list []Lesson) string { return section(list) }
