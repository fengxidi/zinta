// Command zinta is the single binary hosting all three roles: hub
// (registry center), runner (agent host) and CLI (design §2).
package main

import (
	// Adapter drivers are registered here: adding a new agent type is one
	// package plus one import line (design §6.2, §6.9).
	_ "zinta/internal/adapter/acp"
	_ "zinta/internal/adapter/claudecode"
	_ "zinta/internal/adapter/codex"
	_ "zinta/internal/adapter/http"
	_ "zinta/internal/adapter/mock"
	_ "zinta/internal/adapter/omp"
	_ "zinta/internal/adapter/opencode"
	_ "zinta/internal/adapter/pi"

	"zinta/internal/cli"
)

func main() {
	cli.Execute()
}
