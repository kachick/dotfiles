package main

import "fmt"

func runSyncFlakeLock(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("sync-flake-lock does not accept arguments")
	}
	return syncFlakeLock(defaultBotPRSyncEnv())
}

func syncFlakeLock(e botPRSyncEnv) error {
	return syncBotPRs(e, botPRSyncSpec{
		label:      "flake.nix",
		targetPath: "flake.nix",
		commitMsg:  "Sync flake.lock",
		stagePaths: []string{"flake.nix", "flake.lock"},
		syncBranch: func() (bool, error) {
			// Lock first so new transitive inputs appear in the lockfile,
			// then let dedup-flake-inputs follow, format, and relock.
			if err := e.runCmd("nix", "flake", "lock"); err != nil {
				return false, err
			}
			if err := e.runCmd("nix", "run", ".#dedup-flake-inputs"); err != nil {
				return false, err
			}
			return true, nil
		},
	})
}
