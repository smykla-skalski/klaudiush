package suggest_test

import (
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/smykla-skalski/klaudiush/internal/suggest"
	"github.com/smykla-skalski/klaudiush/pkg/config"
)

const include = "Follow the rules in @KLAUDIUSH.md before running commands or writing files.\n"

var _ = Describe("Sync", func() {
	var (
		root  string
		loads int
	)

	write := func(name, content string) {
		Expect(os.WriteFile(filepath.Join(root, name), []byte(content), 0o600)).To(Succeed())
	}

	read := func(name string) string {
		content, err := os.ReadFile(filepath.Join(root, name))
		Expect(err).NotTo(HaveOccurred())

		return string(content)
	}

	withTitle := func(limit int) *config.Config {
		return &config.Config{Validators: &config.ValidatorsConfig{Git: &config.GitConfig{
			Commit: &config.CommitValidatorConfig{
				Message: &config.CommitMessageConfig{TitleMaxLength: &limit},
			},
		}}}
	}

	refresh := func(cfg *config.Config) (bool, error) {
		return suggest.Refresh(root, "test", func() (*config.Config, error) {
			loads++

			return cfg, nil
		})
	}

	apply := func(name string) error {
		path := filepath.Join(root, name)
		if err := suggest.NewGenerator(withTitle(50), "test").Apply(path); err != nil {
			return err
		}

		return suggest.Register(path)
	}

	addInclude := func() ([]string, error) {
		return suggest.NewGenerator(withTitle(50), "test").Include(root)
	}

	BeforeEach(func() {
		root = GinkgoT().TempDir()
		GinkgoT().Setenv("XDG_STATE_HOME", GinkgoT().TempDir())

		loads = 0
	})

	It("creates a missing AGENTS.md next to other instruction files", func() {
		write("CLAUDE.md", "mine\n")

		Expect(addInclude()).To(Equal([]string{"AGENTS.md", "CLAUDE.md"}))
		Expect(read("AGENTS.md")).To(Equal(include))
	})

	It("adds the line once, keeping the text and a symlink", func() {
		write("CLAUDE.md", "# Mine")
		Expect(os.Symlink("CLAUDE.md", filepath.Join(root, "AGENTS.md"))).To(Succeed())
		write("GEMINI.md", "see @KLAUDIUSH.md\n")

		Expect(addInclude()).To(Equal([]string{"AGENTS.md"}))
		Expect(addInclude()).To(BeEmpty())
		Expect(read("CLAUDE.md")).To(Equal("# Mine\n\n" + include))
		Expect(read("GEMINI.md")).To(Equal("see @KLAUDIUSH.md\n"))

		info, err := os.Lstat(filepath.Join(root, "AGENTS.md"))
		Expect(err).NotTo(HaveOccurred())
		Expect(info.Mode() & os.ModeSymlink).NotTo(BeZero())
	})

	It("includes from Claude's own files with a path relative to each", func() {
		Expect(os.Mkdir(filepath.Join(root, ".claude"), 0o700)).To(Succeed())
		write(".claude/CLAUDE.md", "mine\n")
		write("CLAUDE.local.md", "local\n")

		Expect(
			addInclude(),
		).To(Equal([]string{"AGENTS.md", "CLAUDE.local.md", ".claude/CLAUDE.md"}))
		Expect(read(".claude/CLAUDE.md")).To(ContainSubstring("rules in @../KLAUDIUSH.md before"))
		Expect(addInclude()).To(BeEmpty())
	})

	It("follows links that stay inside a relative directory", func() {
		write("AGENTS.md", "# Mine\n")
		Expect(os.Symlink(filepath.Join(root, "AGENTS.md"), filepath.Join(root, "CLAUDE.md"))).
			To(Succeed())
		GinkgoT().Chdir(root)

		Expect(suggest.NewGenerator(withTitle(50), "test").Include(".")).
			To(Equal([]string{"AGENTS.md"}))
	})

	It("does not write through a link out of the directory", func() {
		outside := filepath.Join(GinkgoT().TempDir(), "AGENTS.md")
		Expect(os.WriteFile(outside, []byte("global\n"), 0o600)).To(Succeed())
		Expect(os.Symlink(outside, filepath.Join(root, "AGENTS.md"))).To(Succeed())

		changed, err := addInclude()
		Expect(err).To(MatchError(ContainSubstring("does not resolve")))
		Expect(changed).To(BeEmpty())
		Expect(os.ReadFile(outside)).To(Equal([]byte("global\n")))
	})

	It("refreshes the generated file after a config change", func() {
		Expect(apply(suggest.DefaultFileName)).To(Succeed())

		Expect(refresh(withTitle(50))).To(BeFalse())
		Expect(refresh(withTitle(60))).To(BeTrue())
		Expect(read(suggest.DefaultFileName)).To(ContainSubstring("Title ≤60 chars"))
	})

	It("leaves a missing or hand-written file alone without loading config", func() {
		Expect(refresh(withTitle(60))).To(BeFalse())

		write(suggest.DefaultFileName, "mine\n")
		Expect(refresh(withTitle(60))).To(BeFalse())
		Expect(apply(suggest.DefaultFileName)).To(MatchError(ContainSubstring("not overwriting")))
		Expect(read(suggest.DefaultFileName)).To(Equal("mine\n"))
		Expect(loads).To(BeZero())
	})

	It("keeps refreshing after an earlier version is restored", func() {
		Expect(apply(suggest.DefaultFileName)).To(Succeed())
		first := read(suggest.DefaultFileName)

		Expect(refresh(withTitle(60))).To(BeTrue())

		write(suggest.DefaultFileName, first)
		Expect(refresh(withTitle(60))).To(BeTrue())
	})

	It("leaves a generated file this machine did not write", func() {
		Expect(suggest.NewGenerator(withTitle(50), "test").
			Apply(filepath.Join(root, suggest.DefaultFileName))).To(Succeed())

		Expect(refresh(withTitle(60))).To(BeFalse())
		Expect(loads).To(BeZero())
	})

	It("forgets a recorded path once another file takes it", func() {
		Expect(apply(suggest.DefaultFileName)).To(Succeed())
		write(suggest.DefaultFileName, "<!-- klaudiush:hash:abcdef -->\ntheirs\n")

		Expect(refresh(withTitle(60))).To(BeFalse())
		Expect(loads).To(BeZero())
	})

	It("relates the include to the file behind a symlink", func() {
		Expect(os.Mkdir(filepath.Join(root, ".claude"), 0o700)).To(Succeed())
		write(".claude/CLAUDE.md", "mine\n")
		Expect(os.Symlink(".claude/CLAUDE.md", filepath.Join(root, "AGENTS.md"))).To(Succeed())

		Expect(addInclude()).To(Equal([]string{"AGENTS.md"}))
		Expect(read(".claude/CLAUDE.md")).To(ContainSubstring("rules in @../KLAUDIUSH.md before"))
		Expect(addInclude()).To(BeEmpty())
	})

	It("uses a root include for a link pointing at a root file", func() {
		Expect(os.Mkdir(filepath.Join(root, ".claude"), 0o700)).To(Succeed())
		write("AGENTS.md", "mine\n")
		Expect(os.Symlink("../AGENTS.md", filepath.Join(root, ".claude", "CLAUDE.md"))).
			To(Succeed())

		Expect(addInclude()).To(Equal([]string{"AGENTS.md"}))
		Expect(read("AGENTS.md")).To(ContainSubstring("rules in @KLAUDIUSH.md before"))
	})

	It("drops line breaks at the ends of configured values", func() {
		cfg := &config.Config{Rules: &config.RulesConfig{Rules: []config.RuleConfig{
			{Name: "a", Action: &config.RuleActionConfig{Message: "no force\n"}},
			{Name: "b", Action: &config.RuleActionConfig{Message: "\n"}},
		}}}

		content, err := suggest.NewGenerator(cfg, "test").Generate()
		Expect(err).NotTo(HaveOccurred())
		Expect(
			strings.Split(content, "\n"),
		).To(ContainElements("- a: block - no force", "- b: block"))
	})

	It("reports a read-only file without writing", func() {
		Expect(apply(suggest.DefaultFileName)).To(Succeed())
		Expect(os.Chmod(filepath.Join(root, suggest.DefaultFileName), 0o400)).To(Succeed())

		_, err := refresh(withTitle(60))
		Expect(err).To(MatchError(ContainSubstring("read-only")))
	})

	It("lists only enabled rules and describes guards and custom rules", func() {
		off, on := false, true
		cfg := &config.Config{
			Validators: &config.ValidatorsConfig{Git: &config.GitConfig{
				Commit: &config.CommitValidatorConfig{
					Enabled: &off,
				},
			}},
			Protection: &config.ProtectionConfig{Enabled: &on, Paths: []string{"infra/**"}},
			Rules: &config.RulesConfig{Rules: []config.RuleConfig{{
				Name:   "no-prod",
				Match:  &config.RuleMatchConfig{Remote: "prod"},
				Action: &config.RuleActionConfig{Message: "use\n<!-- origin"},
			}}},
		}

		content, err := suggest.NewGenerator(cfg, "test").Generate()
		Expect(err).NotTo(HaveOccurred())
		Expect(content).NotTo(ContainSubstring("## Commits"))
		Expect(strings.Split(content, "\n")).To(ContainElements(
			"Do not change `infra/**`.",
			"- no-prod: block when `remote prod` - use <! -- origin",
		))
		Expect(content).NotTo(ContainSubstring("## MCP servers"))
	})
})
