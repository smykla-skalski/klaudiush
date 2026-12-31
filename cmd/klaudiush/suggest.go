package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/cockroachdb/errors"
	"github.com/spf13/cobra"

	internalconfig "github.com/smykla-skalski/klaudiush/internal/config"
	"github.com/smykla-skalski/klaudiush/internal/suggest"
)

var (
	suggestCheck  bool
	suggestDryRun bool
	suggestOutput string
)

var suggestCmd = &cobra.Command{
	Use:   "suggest",
	Short: "Generate KLAUDIUSH.md with active validation rules",
	Long: `Generate a KLAUDIUSH.md file documenting active validation rules for Claude Code.

This gives Claude Code upfront knowledge of conventions, avoiding trial-and-error
validation failures.

Without --output it also adds one line that loads the file to AGENTS.md,
creating it when missing, and to CLAUDE.md, CLAUDE.local.md,
.claude/CLAUDE.md and GEMINI.md when they exist.
Hooks refresh a KLAUDIUSH.md in the repository root when the configuration
changes, only if suggest wrote it on this machine.

Examples:
  klaudiush suggest                    # Write KLAUDIUSH.md and include it
  klaudiush suggest --dry-run          # Print to stdout without writing
  klaudiush suggest --check            # Check if KLAUDIUSH.md is up-to-date
  klaudiush suggest --output path.md   # Write to custom path`,
	RunE: runSuggest,
}

func init() {
	rootCmd.AddCommand(suggestCmd)

	suggestCmd.Flags().BoolVar(
		&suggestCheck,
		"check",
		false,
		"Check if KLAUDIUSH.md is up-to-date (exit 1 if stale)",
	)

	suggestCmd.Flags().BoolVar(
		&suggestDryRun,
		"dry-run",
		false,
		"Print generated content to stdout without writing a file",
	)

	suggestCmd.Flags().StringVar(
		&suggestOutput,
		"output",
		"",
		"Output file path (default: KLAUDIUSH.md in the repository root)",
	)
}

func runSuggest(cmd *cobra.Command, _ []string) error {
	cfg, err := setupDebugContext(loggerFromCmd(cmd), "suggest", "", "")
	if err != nil {
		return err
	}

	// Determine output path
	root, outputPath := "", suggestOutput
	if outputPath == "" {
		root, err = internalconfig.ResolveRulesRoot("")
		if err != nil {
			return errors.Wrap(err, "resolving project root")
		}

		outputPath = filepath.Join(root, suggest.DefaultFileName)

		cfg, err = loadRulesConfig(root)
		if err != nil {
			return err
		}
	}

	gen := suggest.NewGenerator(cfg, version)

	// Check mode: compare hash and exit
	if suggestCheck {
		return runSuggestCheck(gen, outputPath)
	}

	// Dry-run mode: print to stdout
	if suggestDryRun {
		content, genErr := gen.Generate()
		if genErr != nil {
			return errors.Wrap(genErr, "generating KLAUDIUSH.md")
		}

		fmt.Print(content)

		return nil
	}

	if err = gen.Apply(outputPath); err != nil {
		return errors.Wrapf(err, "writing %s", outputPath)
	}

	fmt.Printf("Generated %s\n", outputPath)

	// Only a KLAUDIUSH.md is ever refreshed, however it was asked for.
	if filepath.Base(outputPath) == suggest.DefaultFileName {
		if err = suggest.Register(outputPath); err != nil {
			return errors.Wrap(err, "recording the rules file for refresh")
		}
	}

	if suggestOutput != "" {
		return nil
	}

	changed, err := gen.Include(root)
	for _, name := range changed {
		fmt.Printf("Included %s from %s\n", suggest.DefaultFileName, name)
	}

	return errors.Wrap(err, "including the rules file")
}

func runSuggestCheck(gen *suggest.Generator, outputPath string) error {
	upToDate, err := gen.Check(outputPath)
	if err != nil {
		return errors.Wrap(err, "checking KLAUDIUSH.md")
	}

	if upToDate {
		fmt.Printf("%s is up-to-date\n", outputPath)

		return nil
	}

	fmt.Fprintf(os.Stderr, "%s is stale — re-run: klaudiush suggest\n", outputPath)

	// Return an error so cobra exits with code 1
	return errors.New("KLAUDIUSH.md is stale")
}
