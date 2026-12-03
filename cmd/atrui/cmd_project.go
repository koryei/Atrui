package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/koryei/atrui/internal/projects"
)

// runProject handles "atrui project add|list|remove".
func runProject(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return usageError{errors.New("usage: atrui project add <path> | list | remove <name>")}
	}
	reg, err := projects.Open("")
	if err != nil {
		return err
	}
	switch args[0] {
	case "add":
		return projectAdd(reg, args[1:], stdout, stderr)
	case "list":
		return projectList(reg, stdout)
	case "remove":
		if len(args) != 2 {
			return usageError{errors.New("usage: atrui project remove <name>")}
		}
		if err := reg.Remove(args[1]); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Removed %s (its folder was not touched).\n", args[1])
		return nil
	}
	return usageError{fmt.Errorf("unknown project command %q", args[0])}
}

func projectAdd(reg projects.Registry, args []string, stdout, stderr io.Writer) error {
	flags, _ := newFlagSet("project add", stderr)
	budget := flags.Float64("daily-budget", 0, "most this project may spend per UTC day, in dollars (0 = no project limit)")
	mode := flags.String("mode", "standard", "standard or moonshot")
	name := flags.String("name", "", "short name (default: the folder's name)")
	promote := flags.String("promote", "pr", "how stage reaches main: pr (open a pull request) or merge")
	rules := flags.String("rules", "", "local rules file put at the front of every prompt")
	// The path comes first ("project add <path> --daily-budget 20"), so take it before the flags.
	if len(args) == 0 {
		return usageError{errors.New("usage: atrui project add <path> [--daily-budget N] [--mode standard|moonshot]")}
	}
	path := args[0]
	if err := parseFlags(flags, args[1:]); err != nil {
		return err
	}
	p, err := reg.Add(projects.Project{
		Name: *name, Path: path, DailyBudgetUSD: *budget, Mode: projects.Mode(*mode),
		Promote: *promote, RulesPath: *rules,
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Added %s (%s), mode %s, daily budget $%.2f.\n", p.Name, p.Path, p.Mode, p.DailyBudgetUSD)
	return nil
}

func projectList(reg projects.Registry, stdout io.Writer) error {
	list, err := reg.List()
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, "No projects registered. Add one with: atrui project add <path> --daily-budget 20")
		return nil
	}
	for _, p := range list {
		fmt.Fprintf(stdout, "%-20s %-9s $%-7.2f %s\n", p.Name, p.Mode, p.DailyBudgetUSD, p.Path)
	}
	return nil
}
