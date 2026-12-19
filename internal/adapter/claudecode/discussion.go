package claudecode

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"agentregistry/internal/adapter"
)

// The provider's CLI/headless docs specify that --tools does not disable MCP.
// Combine bare mode (hooks/discovery), strict empty MCP and explicit tool
// removal with discussionEnv (background tasks/startup context). No on-disk
// settings are changed.
// https://code.claude.com/docs/en/cli-reference
// https://code.claude.com/docs/en/headless#start-faster-with-bare-mode
func discussionArgs() []string {
	return []string{
		"--bare", "--tools=", "--disallowedTools=*",
		"--strict-mcp-config", `--mcp-config={"mcpServers":{}}`,
		"--setting-sources=user", "--disable-slash-commands", "--no-chrome",
		"--settings", `{"disableAllHooks":true}`,
	}
}

var claudeVersion = regexp.MustCompile(`^\s*(\d+)\.(\d+)\.(\d+)(?:\s|$)`)

func discussionVersionSupported(version string) bool {
	parts := claudeVersion.FindStringSubmatch(version)
	if len(parts) != 4 {
		return false
	}
	major, _ := strconv.Atoi(parts[1])
	minor, _ := strconv.Atoi(parts[2])
	patch, _ := strconv.Atoi(parts[3])
	// 2.1.92 is the oldest runtime verified with the complete combination of
	// print mode, bare, tools disabled, strict empty MCP and discussionEnv.
	// The later 2.1.286 bare-mode change is not required: interactive MCP
	// behavior is irrelevant here, and background tasks are disabled explicitly.
	// Unknown future major versions need a fresh safety review.
	return major == 2 && (minor > 1 || minor == 1 && patch >= 92)
}

func checkDiscussionRuntime(ctx context.Context, binary string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binary, "--version").Output()
	if err != nil {
		return fmt.Errorf("claudecode: discussion runtime version check failed: %w", err)
	}
	if !discussionVersionSupported(string(out)) {
		version := strings.TrimSpace(string(out))
		if len(version) > 100 {
			version = version[:100]
		}
		return fmt.Errorf("claudecode: discussion requires bare-mode CLI >= 2.1.92 (major 2); detected %q", version)
	}
	return nil
}

// discussionEnv changes only task safety switches. In particular it neither
// filters credentials nor changes HOME/CLAUDE_CONFIG_DIR. Git context collection
// otherwise runs git status at startup, which can invoke a repository fsmonitor.
func discussionEnv(base []string) []string {
	env := adapter.EnvWithValue(base, "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS", "1")
	env = adapter.EnvWithValue(env, "CLAUDE_CODE_DISABLE_GIT_INSTRUCTIONS", "1")
	return adapter.EnvWithValue(env, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "1")
}
