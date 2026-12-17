package cli

import (
	"context"
	"io"
	"log/slog"
	"os"

	"github.com/spf13/cobra"

	"agentregistry/internal/desktop"
)

// desktopServiceCmd is the internal sidecar entrypoint launched by the Tauri
// shell. It is hidden from the normal user-facing CLI surface.
func (a *app) desktopServiceCmd() *cobra.Command {
	var (
		configPath  string
		parentStdin bool
	)
	cmd := &cobra.Command{
		Use:    "desktop-service",
		Short:  "Run the desktop sidecar service (internal)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := desktop.LoadConfig(configPath)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if parentStdin {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
				go func() {
					_, _ = io.Copy(io.Discard, os.Stdin)
					cancel()
				}()
			}
			var log *slog.Logger
			if a.debug {
				log = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
			} else {
				log = slog.New(slog.NewTextHandler(os.Stderr, nil))
			}
			return desktop.Run(ctx, cfg, os.Stdout, log)
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "", "sidecar JSON configuration path (required)")
	cmd.Flags().BoolVar(&parentStdin, "parent-stdin", false, "exit when stdin closes (used by the desktop supervisor)")
	return cmd
}
