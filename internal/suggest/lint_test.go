package suggest_test

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	execpkg "github.com/smykla-skalski/klaudiush/internal/exec"
	"github.com/smykla-skalski/klaudiush/internal/linters"
	"github.com/smykla-skalski/klaudiush/internal/suggest"
	"github.com/smykla-skalski/klaudiush/pkg/config"
)

var _ = Describe("Generated markdown", func() {
	It("passes the markdown linter with every section", func() {
		on := true
		cfg := &config.Config{
			Protection: &config.ProtectionConfig{Enabled: &on, Paths: []string{"infra/**"}},
			MCPTrust: &config.MCPTrustConfig{
				Enabled:        &on,
				TrustedSources: []string{"plugin"},
				Servers:        []*config.MCPTrustedServer{{Name: "docs"}},
			},
			Evidence: &config.EvidenceConfig{
				Enabled: &on,
				Checks: []*config.EvidenceCheckConfig{
					{Name: "unit", Commands: []string{"go test ./..."}},
				},
				ToolPhase: &config.EvidenceToolPhaseConfig{
					Enabled:  &on,
					Requires: []string{"unit"},
				},
			},
			Rules: &config.RulesConfig{Rules: []config.RuleConfig{{Name: "no-prod"}}},
		}

		content, err := suggest.NewGenerator(cfg, "test").Generate()
		Expect(err).NotTo(HaveOccurred())
		Expect(content).To(And(
			ContainSubstring("## Protected files"),
			ContainSubstring("Trusted servers: docs."),
			ContainSubstring("- unit: `go test ./...`"),
			ContainSubstring("Until unit pass"),
		))

		linter := linters.NewMarkdownLinter(execpkg.NewCommandRunner(30 * time.Second))
		result := linter.Lint(context.Background(), content, nil)

		Expect(result.RawOut).To(BeEmpty())
		Expect(result.Success).To(BeTrue())
	})
})
