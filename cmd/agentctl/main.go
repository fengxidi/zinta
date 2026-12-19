// Command agentctl is the single binary hosting all three roles: hub
// (registry center), runner (agent host) and CLI (design §2).
package main

import (
	// Adapter drivers are registered here: adding a new agent type is one
	// package plus one import line (design §6.2, §6.9).
	_ "agentregistry/internal/adapter/acp"
	_ "agentregistry/internal/adapter/claudecode"
	_ "agentregistry/internal/adapter/codex"
	_ "agentregistry/internal/adapter/http"
	_ "agentregistry/internal/adapter/mock"
	_ "agentregistry/internal/adapter/omp"
	_ "agentregistry/internal/adapter/opencode"
	_ "agentregistry/internal/adapter/pi"

	"agentregistry/internal/cli"
)

func main() {
	cli.Execute()
}
