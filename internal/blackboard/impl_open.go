package blackboard

import "fmt"

// Open reads a TASKS.jsonl file and returns the Board for it. The file is
// checked up front: malformed lines, duplicate IDs and dependencies on
// missing tickets are reported instead of being discovered mid-run.
//
// A board opened this way can queue and track tickets but cannot merge work;
// use OpenRepo for that.
func Open(path string) (Board, error) {
	return openStore(path, "", "")
}

// OpenRepo is Open plus a git repository to merge finished tickets into.
// repoDir is the main checkout (it must be on mainBranch, "main" if empty);
// CommitAndMerge fast-forwards mainBranch there.
func OpenRepo(path, repoDir, mainBranch string) (Board, error) {
	if repoDir == "" {
		return nil, fmt.Errorf("open board: a repository folder is required")
	}
	if mainBranch == "" {
		mainBranch = "main"
	}
	return openStore(path, repoDir, mainBranch)
}

func openStore(path, repoDir, mainBranch string) (Board, error) {
	if _, err := readTickets(path); err != nil {
		return nil, err
	}
	return &store{path: path, repo: repoDir, mainBranch: mainBranch}, nil
}
