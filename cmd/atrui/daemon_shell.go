package main

import (
	"runtime"

	"github.com/koryei/atrui/internal/blackboard"
)

// shellName and shellArgs wrap a command line for the platform's shell, the
// same way the acceptance gate does.
func shellName() string {
	if runtime.GOOS == "windows" {
		return "cmd"
	}
	return "sh"
}

func shellArgs(command string) []string {
	if runtime.GOOS == "windows" {
		return []string{"/C", command}
	}
	return []string{"-c", command}
}

// ticketList reads the board; a read error gives an empty list.
func (o *orchestrator) ticketList() []blackboard.Ticket {
	tickets, _ := o.board.ListTickets()
	return tickets
}
