package main

import (
	"os"
	"strings"
	"time"

	"github.com/cockroachdb/errors"

	internalconfig "github.com/smykla-skalski/klaudiush/internal/config"
	"github.com/smykla-skalski/klaudiush/internal/suggest"
	"github.com/smykla-skalski/klaudiush/pkg/config"
	"github.com/smykla-skalski/klaudiush/pkg/logger"
)

// rulesRefreshTimeout bounds how long a hook waits for the refresh, so a
// slow disk never turns it into a validation timeout.
const rulesRefreshTimeout = 500 * time.Millisecond

// refreshRules updates the generated rules file of the project after the
// configuration changed. It returns a notice for the user, or "". A failure
// is only reported: it never blocks the hook.
func refreshRules(workDir string, log logger.Logger) string {
	done := make(chan string, 1)

	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Error("rules refresh panicked", "panic", r)

				done <- ""
			}
		}()

		done <- runRulesRefresh(workDir, log)
	}()

	select {
	case notice := <-done:
		return notice
	case <-time.After(rulesRefreshTimeout):
		log.Info("rules refresh timed out")

		return ""
	}
}

// loadRulesConfig loads the configuration the rules file describes. It takes
// no hook flags, so `suggest` and every registered hook agree on the content.
func loadRulesConfig(root string) (*config.Config, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, errors.Wrap(err, "getting home directory")
	}

	loader, err := internalconfig.NewKoanfLoaderWithDirs(homeDir, root)
	if err != nil {
		return nil, errors.Wrap(err, "creating config loader")
	}

	cfg, err := loader.Load(nil)

	return cfg, errors.Wrap(err, "loading configuration")
}

func runRulesRefresh(workDir string, log logger.Logger) string {
	root, err := internalconfig.ResolveRulesRoot(workDir)
	if err != nil {
		log.Info("failed to resolve project root for rules refresh", "error", err)

		return ""
	}

	changed, err := suggest.Refresh(root, version, func() (*config.Config, error) {
		return loadRulesConfig(root)
	})

	var notices []string

	if changed {
		log.Info("refreshed rules file")

		notices = append(notices, "klaudiush: rules changed, updated "+suggest.DefaultFileName)
	}

	if err != nil {
		log.Info("failed to refresh rules file", "error", err)

		notices = append(notices, "klaudiush: could not refresh the rules file: "+
			strings.ReplaceAll(err.Error(), "\n", "; "))
	}

	return strings.Join(notices, "\n")
}

// appendRunNotices adds the non-empty notices of this run unless user
// messages are off.
func appendRunNotices(
	notices []string,
	output *config.OutputConfig,
	messages ...string,
) []string {
	if !output.IsUserMessagesEnabled() {
		return notices
	}

	for _, message := range messages {
		if message != "" {
			notices = append(notices, message)
		}
	}

	return notices
}
