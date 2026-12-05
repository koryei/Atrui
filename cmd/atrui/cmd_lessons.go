package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/koryei/atrui/internal/lessons"
)

// runLessons shows or edits what a project has learned from past failures.
//
//	atrui lessons                list them
//	atrui lessons forget <id>    delete one that is wrong or out of date
//
// Both work on the project in --dir (the current folder by default).
func runLessons(args []string, stdout, stderr io.Writer) error {
	flags, dir := newFlagSet("lessons", stderr)
	// A subcommand may come first ("lessons forget abc --dir x"), so take it
	// before the flags.
	action := "list"
	if len(args) > 0 && (args[0] == "list" || args[0] == "forget") {
		action, args = args[0], args[1:]
	}
	// The id also comes first, for the same reason.
	var id string
	if action == "forget" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		id, args = args[0], args[1:]
	}
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	root, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	store := lessons.Open(root)
	if action == "forget" {
		if id == "" && flags.NArg() == 1 {
			id = flags.Arg(0)
		}
		if id == "" {
			return usageError{errors.New("usage: atrui lessons forget <id>")}
		}
		return forgetLesson(store, id, stdout)
	}
	list, err := store.List()
	if err != nil {
		return err
	}
	writeLessons(stdout, list)
	return nil
}

func forgetLesson(store lessons.Store, id string, stdout io.Writer) error {
	removed, err := store.Forget(id)
	if err != nil {
		return err
	}
	if !removed {
		return fmt.Errorf("there is no lesson with the id %q (see atrui lessons)", id)
	}
	fmt.Fprintf(stdout, "Forgot lesson %s.\n", id)
	return nil
}

// writeLessons prints each lesson in plain words, newest first.
func writeLessons(w io.Writer, list []lessons.Lesson) {
	if len(list) == 0 {
		fmt.Fprintln(w, "No lessons yet. When a task fails, Atrui writes down what happened here so the next one can avoid it.")
		return
	}
	fmt.Fprintf(w, "%d lesson(s) learned in this project\n", len(list))
	for _, l := range list {
		fmt.Fprintf(w, "\n%s  %s\n", l.ID, l.What)
		if l.Fix != "" {
			fmt.Fprintf(w, "    What helped: %s\n", l.Fix)
		}
		fmt.Fprintf(w, "    Seen %d time(s), cost $%.2f, last on %s\n", l.Seen, l.CostUSD, l.Last.Local().Format("2 Jan 15:04"))
	}
	fmt.Fprintln(w, "\nRemove one that is wrong with: atrui lessons forget <id>")
}
