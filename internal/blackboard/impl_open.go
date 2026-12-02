package blackboard

// Open reads a TASKS.jsonl file and returns the Board for it. The file is
// checked up front: malformed lines, duplicate IDs and dependencies on
// missing tickets are reported instead of being discovered mid-run.
func Open(path string) (Board, error) {
	tickets, err := readTickets(path)
	if err != nil {
		return nil, err
	}
	return &store{path: path, tickets: tickets}, nil
}
